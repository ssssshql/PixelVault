package carrier

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestBMPRoundTrip(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("gpix-carrier-"), 1000)
	path := filepath.Join(dir, "a.bmp")
	size, err := WriteBMP(context.Background(), bytes.NewReader(payload), int64(len(payload)), path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != size {
		t.Fatalf("reported size %d, file size %d", size, st.Size())
	}
	if size%3 != 0 && (size-bmpHeaderSize)%bmpRowStride != 0 {
		t.Fatalf("pixel array is not row aligned: %d", size)
	}
	var out bytes.Buffer
	n, err := Extract(context.Background(), path, &out)
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(payload)) || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("round trip mismatch: n=%d equal=%v", n, bytes.Equal(out.Bytes(), payload))
	}
}

func TestBMPHeaderIsADecodableBitmap(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("hello")
	path := filepath.Join(dir, "b.bmp")
	if _, err := WriteBMP(context.Background(), bytes.NewReader(payload), int64(len(payload)), path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw[:2]) != "BM" {
		t.Fatal("missing BM signature")
	}
	if got := uint32(raw[14]) | uint32(raw[15])<<8 | uint32(raw[16])<<16 | uint32(raw[17])<<24; got != 40 {
		t.Fatalf("DIB header size %d, want 40", got)
	}
	if !IsBMPCarrier(raw[:BMPPayloadOffset]) {
		t.Fatal("metadata block not detected")
	}
	// The file must be a whole number of rows after the header.
	if (len(raw)-bmpHeaderSize)%bmpRowStride != 0 {
		t.Fatal("pixel array is not a whole number of rows")
	}
}

func TestBMPRejectsOversizePayload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.bmp")
	n := BMPCapacity() + 1
	if _, err := WriteBMP(context.Background(), io.LimitReader(zeroReader{}, n), n, path); err == nil {
		t.Fatal("expected an oversize rejection")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed write left a published carrier behind")
	}
}

func TestExtractRejectsForeignFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.bmp")
	if err := os.WriteFile(path, bytes.Repeat([]byte("BM"), 200), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(context.Background(), path, io.Discard); err == nil {
		t.Fatal("expected a framing rejection")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}
