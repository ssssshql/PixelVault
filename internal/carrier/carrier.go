// Package carrier turns arbitrary bytes into upload-eligible media carriers.
//
// The Photos upload path decides an item's kind from its bytes, so the only way
// to place a file that is neither a photo nor a video is to wrap it in something
// that validates as one. Two framings are provided:
//
//	BMP  - a real, decodable 24-bit bottom-up bitmap whose pixel array begins
//	       with a 32-byte metadata block followed by the payload.
//	MP4  - a short real H.264 clip followed by a private uuid box holding the
//	       payload.
//
// Both are valid enough for any decoder to accept the header, which is all the
// upload path inspects before the media kind is fixed.
package carrier

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

const (
	bmpHeaderSize = 54
	bmpWidth      = 1024
	bmpRowStride  = bmpWidth * 3 // already four-byte aligned for 24bpp

	// MetaBlockSize is the versioned preamble written at the start of the pixel
	// array: magic(8) + version(4) + reserved(4) + logical size(8) + reserved(8).
	MetaBlockSize = 32
	// BMPPayloadOffset is where the first payload byte lands in a BMP carrier.
	BMPPayloadOffset = bmpHeaderSize + MetaBlockSize

	MagicBMP = "GPXBMP01"
	MagicMP4 = "GPXMP400"
	Version  = 1
)

// BMPCapacity is the largest payload a single BMP carrier can hold once its
// dimensions are rounded to whole rows. It is a hard ceiling: a bigger payload
// needs another carrier, because the DIB header stores height as a 32-bit value.
func BMPCapacity() int64 {
	const maxPixels = 150_000_000
	return (maxPixels-bmpHeaderSize)/bmpRowStride*bmpRowStride - MetaBlockSize
}

// WriteBMP wraps payload of length n into a bitmap at path and returns the
// carrier size. The payload is read from r, which must yield exactly n bytes.
func WriteBMP(ctx context.Context, r io.Reader, n int64, path string) (int64, error) {
	if n < 0 || n > BMPCapacity() {
		return 0, fmt.Errorf("carrier: payload of %d bytes exceeds the %d-byte BMP capacity", n, BMPCapacity())
	}
	height := (MetaBlockSize + n + bmpRowStride - 1) / bmpRowStride
	pixelSize := height * bmpRowStride
	total := bmpHeaderSize + pixelSize
	padding := pixelSize - MetaBlockSize - n
	if total > 1<<32-1 {
		return 0, fmt.Errorf("carrier: BMP would exceed the 4 GiB DIB limit")
	}

	header := make([]byte, BMPPayloadOffset)
	copy(header, "BM")
	binary.LittleEndian.PutUint32(header[2:6], uint32(total))
	binary.LittleEndian.PutUint32(header[10:14], bmpHeaderSize)
	binary.LittleEndian.PutUint32(header[14:18], 40) // BITMAPINFOHEADER
	binary.LittleEndian.PutUint32(header[18:22], bmpWidth)
	binary.LittleEndian.PutUint32(header[22:26], uint32(height))
	binary.LittleEndian.PutUint16(header[26:28], 1)  // planes
	binary.LittleEndian.PutUint16(header[28:30], 24) // bits per pixel
	binary.LittleEndian.PutUint32(header[34:38], uint32(pixelSize))
	copy(header[bmpHeaderSize:bmpHeaderSize+8], MagicBMP)
	binary.LittleEndian.PutUint32(header[bmpHeaderSize+8:bmpHeaderSize+12], Version)
	binary.LittleEndian.PutUint64(header[bmpHeaderSize+16:bmpHeaderSize+24], uint64(n))

	return writeCarrier(ctx, path, header, r, n, padding)
}

// ReadBMP extracts a payload previously written by WriteBMP. It validates the
// header and exact framing but does not hash the payload.
func ReadBMP(path string) (from, length int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	head := make([]byte, BMPPayloadOffset)
	if _, err := io.ReadFull(f, head); err != nil {
		return 0, 0, fmt.Errorf("carrier: %s is not a BMP carrier", path)
	}
	if string(head[:2]) != "BM" || string(head[bmpHeaderSize:bmpHeaderSize+8]) != MagicBMP {
		return 0, 0, fmt.Errorf("carrier: %s has no gpix metadata block", path)
	}
	if v := binary.LittleEndian.Uint32(head[bmpHeaderSize+8 : bmpHeaderSize+12]); v != Version {
		return 0, 0, fmt.Errorf("carrier: %s uses framing version %d, expected %d", path, v, Version)
	}
	n := int64(binary.LittleEndian.Uint64(head[bmpHeaderSize+16 : bmpHeaderSize+24]))
	height := int64(binary.LittleEndian.Uint32(head[22:26]))
	pixelSize := height * bmpRowStride
	if int64(st.Size()) != bmpHeaderSize+pixelSize || n > pixelSize-MetaBlockSize {
		return 0, 0, fmt.Errorf("carrier: %s framing does not match its file size", path)
	}
	return BMPPayloadOffset, n, nil
}

// Extract writes the payload of a carrier file to w.
func Extract(ctx context.Context, path string, w io.Writer) (int64, error) {
	from, length, err := ReadBMP(path)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.CopyN(w, &ctxReader{ctx: ctx, r: f}, length)
	if err != nil {
		return n, fmt.Errorf("carrier: extract: %w", err)
	}
	return n, nil
}

// writeCarrier streams header + payload + zero padding into path atomically.
func writeCarrier(ctx context.Context, path string, header []byte, r io.Reader, n, padding int64) (int64, error) {
	tmp, f, err := tempFor(path)
	if err != nil {
		return 0, err
	}
	cleanup := func() { f.Close(); os.Remove(tmp) }

	if _, err := f.Write(header); err != nil {
		cleanup()
		return 0, fmt.Errorf("carrier: write header: %w", err)
	}
	copied, err := io.CopyN(f, &ctxReader{ctx: ctx, r: r}, n)
	if err != nil {
		cleanup()
		return 0, fmt.Errorf("carrier: copy payload: %w", err)
	}
	if copied != n {
		cleanup()
		return 0, fmt.Errorf("carrier: source yielded %d of %d bytes", copied, n)
	}
	zeros := make([]byte, 64<<10)
	paddingWritten := padding
	for padding > 0 {
		chunk := int64(len(zeros))
		if padding < chunk {
			chunk = padding
		}
		if _, err := f.Write(zeros[:chunk]); err != nil {
			cleanup()
			return 0, fmt.Errorf("carrier: write padding: %w", err)
		}
		padding -= chunk
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return 0, fmt.Errorf("carrier: sync: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return 0, fmt.Errorf("carrier: close: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return 0, fmt.Errorf("carrier: publish: %w", err)
	}
	total := int64(len(header)) + n + paddingWritten
	return total, nil
}

// tempFor creates a sibling temp file that the carrier is built in before being
// renamed over path. It chmods explicitly because on Windows the mode passed to
// OpenFile only toggles the read-only bit; the resulting handle is still
// writable, so the perms are applied separately for portability.
func tempFor(path string) (string, *os.File, error) {
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", nil, fmt.Errorf("carrier: create %s: %w", path, err)
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", nil, fmt.Errorf("carrier: restrict %s: %w", path, err)
	}
	return tmp, f, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// IsBMPCarrier reports whether head looks like a gpix BMP carrier.
func IsBMPCarrier(head []byte) bool {
	return len(head) >= BMPPayloadOffset &&
		bytes.Equal(head[:2], []byte("BM")) &&
		bytes.Equal(head[bmpHeaderSize:bmpHeaderSize+8], []byte(MagicBMP))
}
