package photos

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gpix/internal/device"
	"gpix/internal/wire"

	"google.golang.org/protobuf/encoding/protowire"
)

// UploadResult is the confirmed outcome of a carrier upload.
type UploadResult struct {
	MediaKey string // opaque, stable, used by commit/album/trash/download
	DedupKey string // opaque dedup token, else the SHA-1 of the carrier
	SHA1     string // hex digest of the exact bytes sent
	Size     int64
	Filename string // name as accepted by Google, including any forced suffix
}

// carrierMime decides the upload MIME from the file's own header rather than its
// extension, and returns the suffix Google needs to treat the carrier as that
// media kind. A .bmp carrier is presented as image/bmp for anything the Pixel
// camera could plausibly have written; everything else rides as video/mp4.
func carrierMime(path string, size int64) (mime, suffix string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", fmt.Errorf("photos: open carrier: %w", err)
	}
	defer f.Close()
	var head [32]byte
	n, _ := io.ReadFull(f, head[:])
	if n < 8 {
		return "", "", fmt.Errorf("photos: carrier %q is too small to identify", filepath.Base(path))
	}
	if head[0] == 'B' && head[1] == 'M' {
		return "image/bmp", ".bmp", nil
	}
	if string(head[4:8]) == "ftyp" {
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".heic", ".heif", ".avif":
			return "image/" + strings.TrimPrefix(ext, "."), ext, nil
		}
		return "video/mp4", ".mp4", nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg", ext, nil
	case ".png":
		return "image/png", ".png", nil
	case ".webp":
		return "image/webp", ".webp", nil
	case ".gif":
		return "image/gif", ".gif", nil
	case ".tif", ".tiff":
		return "image/tiff", ext, nil
	case ".dng":
		return "image/x-adobe-dng", ".dng", nil
	case ".bmp", ".mp4":
		return "", "", fmt.Errorf("photos: %q does not look like a %s carrier", filepath.Base(path), strings.TrimPrefix(ext, "."))
	}
	return "image/bmp", ".bmp", nil
}

// Upload pushes one already-prepared carrier file and commits it to the media
// library. It is the primitive the album engine drives per segment; it performs
// no retry, because a commit whose answer is lost may already have created media.
func (c *Client) Upload(ctx context.Context, sess *Session, carrierPath, filename string) (UploadResult, error) {
	var zero UploadResult
	f, err := os.Open(carrierPath)
	if err != nil {
		return zero, fmt.Errorf("photos: open carrier: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return zero, fmt.Errorf("photos: stat carrier: %w", err)
	}
	if !st.Mode().IsRegular() || st.Size() < 16 || st.Size() > maxCarrierBytes {
		return zero, fmt.Errorf("photos: carrier size %d out of range", st.Size())
	}
	mime, suffix, err := carrierMime(carrierPath, st.Size())
	if err != nil {
		return zero, err
	}
	if !strings.HasSuffix(strings.ToLower(filename), suffix) {
		filename += suffix
	}

	token, err := sess.Token(ctx, c)
	if err != nil {
		return zero, err
	}

	// The protocol requires a whole-carrier SHA-1 both as a header and inside the
	// commit blueprint, so the file is hashed once before the streaming PUT.
	hash := sha1.New()
	if _, err = io.Copy(hash, f); err != nil {
		return zero, fmt.Errorf("photos: hash carrier: %w", err)
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return zero, fmt.Errorf("photos: rewind carrier: %w", err)
	}
	var sum [sha1.Size]byte
	copy(sum[:], hash.Sum(nil))

	// 1) Resumable-upload handshake: 4 varints describe the payload (source,
	//    image kind, quality and total size) and yield an upload session id.
	initReq := wire.Join(
		wire.Varint(1, 2),
		wire.Varint(2, 2),
		wire.Varint(3, 1),
		wire.Varint(4, 3),
		wire.Varint(7, uint64(st.Size())),
	)
	initHeaders := map[string]string{
		"X-Upload-Content-Type":   mime,
		"X-Upload-Content-Length": strconv.FormatInt(st.Size(), 10),
		"X-Goog-Hash":             "sha1=" + base64.StdEncoding.EncodeToString(sum[:]),
	}
	uploadID, err := c.startUpload(ctx, token, initReq, initHeaders)
	if err != nil {
		return zero, err
	}

	// 2) Stream the bytes. Content-Length is intentionally unset: the Android
	//    client uses chunked transfer here and Google accepts nothing else for
	//    large carriers.
	target, err := url.Parse(c.ep.Upload)
	if err != nil {
		return zero, fmt.Errorf("photos: upload endpoint: %w", err)
	}
	q := target.Query()
	q.Set("upload_id", uploadID)
	target.RawQuery = q.Encode()

	finalize, sent, err := c.putCarrier(ctx, token, target.String(), mime, f, st.Size())
	_ = sent
	if err != nil {
		return zero, err
	}

	// 3) Commit turns the uploaded blob into a library item and returns the
	//    media key. Quality 3 means "original", which is what unlimited Pixel
	//    storage stores without re-encoding.
	key, dedup, err := c.commit(ctx, sess, finalize, filename, sum)
	if err != nil {
		return zero, err
	}
	return UploadResult{MediaKey: key, DedupKey: dedup, SHA1: hex.EncodeToString(sum[:]), Size: st.Size(), Filename: filename}, nil
}

func (c *Client) startUpload(ctx context.Context, token string, body []byte, headers map[string]string) (string, error) {
	req, err := httpNewRequest(ctx, c.ep.Upload, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept-Language", device.Locale)
	req.Header.Set("User-Agent", device.UserAgent())
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", classifyTransport(ctx, "upload-init", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &Error{Op: "upload-init", Status: resp.StatusCode}
	}
	id := resp.Header.Get("X-GUploader-UploadID")
	if id == "" {
		return "", fmt.Errorf("photos: upload-init did not return an upload id")
	}
	return id, nil
}

// putCarrier streams the carrier with chunked encoding and returns the opaque
// finalize envelope Google hands back with the stored blob description.
func (c *Client) putCarrier(ctx context.Context, token, target, mime string, r io.Reader, size int64) ([]byte, int64, error) {
	body := &countingReader{r: io.LimitReader(r, size+1)}
	req, err := httpNewRequestStream(ctx, target, body)
	if err != nil {
		return nil, 0, err
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", mime)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept-Language", device.Locale)
	req.Header.Set("User-Agent", device.UserAgent())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, classifyTransport(ctx, "upload-put", err)
	}
	defer resp.Body.Close()
	finalize, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, 0, fmt.Errorf("photos: upload-put: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, 0, &Error{Op: "upload-put", Status: resp.StatusCode}
	}
	if body.n != size {
		return nil, 0, fmt.Errorf("photos: upload-put sent %d of %d bytes", body.n, size)
	}
	if err := validateFinalize(finalize); err != nil {
		return nil, 0, err
	}
	return finalize, body.n, nil
}

// validateFinalize asserts the stored-blob description has exactly one status
// varint set to 2 and one non-empty opaque token.
func validateFinalize(b []byte) error {
	fs, err := wire.Fields(b)
	if err != nil {
		return err
	}
	status, token := 0, 0
	for _, f := range fs {
		switch f.Num {
		case 1:
			if f.Type != protowire.VarintType || f.Value != 2 {
				return fmt.Errorf("photos: finalize status is not 2")
			}
			status++
		case 2:
			if len(f.Bytes) == 0 {
				return fmt.Errorf("photos: finalize token is empty")
			}
			token++
		}
	}
	if status != 1 || token != 1 {
		return fmt.Errorf("photos: finalize envelope has %d status and %d token fields", status, token)
	}
	return nil
}

// commit creates the library item. Field 7=3 is the original-quality flag and
// the device block makes the item look like it came from the Pixel.
func (c *Client) commit(ctx context.Context, sess *Session, finalize []byte, filename string, sum [sha1.Size]byte) (string, string, error) {
	blueprint := wire.Join(
		wire.Bytes(1, finalize),
		wire.String(2, filename),
		wire.Bytes(3, sum[:]),
		wire.Bytes(4, wire.Join(wire.Varint(1, uint64(time.Now().Unix())), wire.Varint(2, 46000000))),
		wire.Varint(7, 3),
		wire.Varint(10, 1),
	)
	body := wire.Join(
		wire.Bytes(1, blueprint),
		wire.Bytes(2, deviceWire()),
		wire.Bytes(3, []byte{1, 3}),
	)
	raw, err := c.authedRPC(ctx, sess, "commit", c.ep.Commit, body, false)
	if err != nil {
		return "", "", err
	}
	key, err := wire.RequireText("media key", raw, 1, 3, 1)
	if err != nil {
		return "", "", err
	}
	dedup, err := wire.TextAt(raw, 1, 3, 2, 21, 1)
	if err != nil {
		dedup = ""
	}
	if dedup == "" {
		// gpmc's fallback: the URL-safe base64 SHA-1 is an accepted dedup key.
		dedup = base64.RawURLEncoding.EncodeToString(sum[:])
	}
	return key, dedup, nil
}

// Trash removes a media key from the library by its dedup key.
func (c *Client) Trash(ctx context.Context, sess *Session, mediaKey, dedupKey string) error {
	if mediaKey == "" || dedupKey == "" {
		return fmt.Errorf("photos: trash needs both a media key and a dedup key")
	}
	body := wire.Join(
		wire.Varint(2, 1),
		wire.String(3, dedupKey),
		wire.Varint(4, 1),
		wire.Bytes(8, wire.Bytes(4, wire.Join(
			wire.Bytes(2, nil),
			wire.Bytes(3, wire.Bytes(1, nil)),
			wire.Bytes(4, nil),
			wire.Bytes(5, wire.Bytes(1, nil)),
		))),
		wire.Bytes(9, wire.Join(
			wire.Varint(1, 5),
			wire.Bytes(2, wire.Join(wire.Varint(1, 49029607), wire.String(2, "28"))),
		)),
	)
	if _, err := c.authedRPC(ctx, sess, "trash", c.ep.Trash, body, false); err != nil {
		return err
	}
	return nil
}

// RestoreFromTrash restores a media item from Google Photos trash by its dedup key
// (same RPC as Trash, with action varint(2, 3)).
func (c *Client) RestoreFromTrash(ctx context.Context, sess *Session, dedupKey string) error {
	if dedupKey == "" {
		return fmt.Errorf("photos: restore needs a dedup key")
	}
	body := wire.Join(
		wire.Varint(2, 3),
		wire.String(3, dedupKey),
		wire.Varint(4, 1),
		wire.Bytes(8, wire.Bytes(4, wire.Join(
			wire.Bytes(2, nil),
			wire.Bytes(3, wire.Bytes(1, nil)),
			wire.Bytes(4, nil),
			wire.Bytes(5, wire.Bytes(1, nil)),
		))),
		wire.Bytes(9, wire.Join(
			wire.Varint(1, 5),
			wire.Bytes(2, wire.Join(wire.Varint(1, 49029607), wire.String(2, "28"))),
		)),
	)
	if _, err := c.authedRPC(ctx, sess, "restore", c.ep.Trash, body, false); err != nil {
		return err
	}
	return nil
}

// DownloadURL prepares an original-resolution content URL for a media key. The
// returned URL is short-lived and carries no account credential.
func (c *Client) DownloadURL(ctx context.Context, sess *Session, mediaKey string, size int64) (string, error) {
	if mediaKey == "" {
		return "", fmt.Errorf("photos: download needs a media key")
	}
	if size <= 0 || size > c.maxDownload {
		return "", fmt.Errorf("photos: download size %d out of range", size)
	}
	body := wire.Join(
		wire.Bytes(1, wire.Bytes(1, wire.String(1, mediaKey))),
		wire.Bytes(2, wire.Join(
			wire.Bytes(1, wire.Bytes(7, wire.Bytes(2, nil))),
			wire.Bytes(5, wire.Join(
				wire.Bytes(2, nil),
				wire.Bytes(3, nil),
				wire.Bytes(5, wire.Join(wire.Bytes(1, nil), wire.Varint(3, 0))),
			)),
		)),
	)
	raw, err := c.authedRPC(ctx, sess, "download", c.ep.Download, body, true)
	if err != nil {
		return "", err
	}
	// 1.5.3.5 is the original video URL; 1.5.2.6 the original image URL.
	// 1.5.2.5 is the re-encoded "edited" variant and is never used here.
	original, err := wire.TextAt(raw, 1, 5, 3, 5)
	if err != nil || original == "" {
		original, err = wire.TextAt(raw, 1, 5, 2, 6)
	}
	if err != nil || original == "" {
		return "", fmt.Errorf("photos: download response has no original URL")
	}
	u, perr := url.Parse(original)
	if perr != nil || !allowedContentHost(u) {
		return "", fmt.Errorf("photos: download URL host is not a Google content host")
	}
	return u.String(), nil
}

// allowedContentHost is the allowlist that keeps a hostile or malformed response
// from turning this process into a credentialed fetch proxy.
func allowedContentHost(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return false
	}
	if p := u.Port(); p != "" && p != "443" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case h == "googleusercontent.com", strings.HasSuffix(h, ".googleusercontent.com"):
		return true
	case h == "ggpht.com", strings.HasSuffix(h, ".ggpht.com"):
		return true
	case h == "photos.google.com":
		return true
	}
	return false
}

func classifyTransport(ctx context.Context, op string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("photos: %s: transport: %w", op, err)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
