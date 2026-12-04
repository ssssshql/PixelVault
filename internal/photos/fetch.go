package photos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// Fetch streams a prepared content URL to out. The URL comes from DownloadURL and
// carries its own authorization, so the bearer is never attached here.
//
// A Range request is sent for exactly the carrier length. If Google ignores it
// and answers 200, the response is bounded to size bytes so a misbehaving CDN
// cannot write past the expected item.
func (c *Client) Fetch(ctx context.Context, contentURL string, size int64, out string) (int64, error) {
	if size <= 0 || size > c.maxDownload {
		return 0, fmt.Errorf("photos: fetch size %d out of range", size)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", contentURL, nil)
	if err != nil {
		return 0, fmt.Errorf("photos: fetch: build request: %w", err)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", size-1))
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, classifyTransport(ctx, "fetch", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	default:
		return 0, &Error{Op: "fetch", Status: resp.StatusCode}
	}
	if resp.Uncompressed {
		return 0, errors.New("photos: fetch: unexpected decompression")
	}
	body := io.LimitReader(resp.Body, size)
	if resp.StatusCode == http.StatusPartialContent {
		// Already sliced server-side; still bound the write.
		body = io.LimitReader(resp.Body, size)
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("photos: fetch: create output: %w", err)
	}
	n, copyErr := io.Copy(f, body)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(out)
		return n, fmt.Errorf("photos: fetch: write: %w", copyErr)
	}
	if closeErr != nil {
		return n, fmt.Errorf("photos: fetch: close: %w", closeErr)
	}
	if n != size {
		os.Remove(out)
		return n, fmt.Errorf("photos: fetch: got %d of %d bytes", n, size)
	}
	return n, nil
}
