package photos

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"gpix/internal/device"
	"gpix/internal/wire"

	"google.golang.org/protobuf/encoding/protowire"
)

// CloudMediaItem is a media item reported by the Google Photos library sync RPC.
type CloudMediaItem struct {
	MediaKey       string `json:"mediaKey"`
	DedupKey       string `json:"dedupKey,omitempty"`
	Filename       string `json:"filename"`
	CollectionID   string `json:"collectionId,omitempty"`
	SizeBytes      int64  `json:"sizeBytes"`
	UTCTimestamp   int64  `json:"utcTimestamp"` // milliseconds since epoch
	IsVideo        bool   `json:"isVideo"`
	Width          int64  `json:"width,omitempty"`
	Height         int64  `json:"height,omitempty"`
	TrashTimestamp int64  `json:"trashTimestamp,omitempty"`
}

// CloudAlbum is a collection (album) reported by the library sync RPC.
type CloudAlbum struct {
	Key           string `json:"key"`
	Title         string `json:"title"`
	CoverMediaKey string `json:"coverMediaKey,omitempty"`
	TotalItems    int64  `json:"totalItems"`
}

// LibrarySyncPage is one page of items, albums, and deletions from 18047484249733410717.
type LibrarySyncPage struct {
	SyncToken   string
	ResumeToken string
	Items       []CloudMediaItem
	Albums      []CloudAlbum
	Deletions   []string
}

func buildLibrarySyncRequest(syncToken, resumeToken string) []byte {
	mediaMask := wire.Join(
		wire.Bytes(1, nil),
		wire.Bytes(3, nil),
		wire.Bytes(4, nil),
		wire.Bytes(5, wire.Join(
			wire.Bytes(1, nil), wire.Bytes(2, nil), wire.Bytes(3, nil),
			wire.Bytes(4, nil), wire.Bytes(5, nil), wire.Bytes(7, nil),
		)),
		wire.Bytes(6, nil),
		wire.Bytes(7, wire.Bytes(2, nil)),
		wire.Bytes(10, nil),
		wire.Bytes(11, nil),
		wire.Bytes(16, nil),
		wire.Bytes(26, nil),
		wire.Bytes(21, wire.Join(wire.Bytes(5, wire.Bytes(3, nil)), wire.Bytes(6, nil))),
		wire.Bytes(30, wire.Bytes(2, nil)),
		wire.Bytes(31, nil),
	)
	photoMask := wire.Join(
		wire.Bytes(1, nil),
		wire.Bytes(2, wire.Bytes(2, wire.Join(
			wire.Bytes(3, wire.Bytes(2, nil)),
			wire.Bytes(4, wire.Join(wire.Bytes(2, nil), wire.Bytes(4, nil))),
		))),
		wire.Bytes(3, wire.Join(
			wire.Bytes(2, wire.Join(wire.Bytes(3, nil), wire.Bytes(4, nil))),
			wire.Bytes(4, nil),
		)),
		wire.Bytes(5, wire.Bytes(2, wire.Join(wire.Bytes(3, nil), wire.Bytes(4, nil)))),
	)
	itemMask := wire.Join(
		wire.Bytes(1, mediaMask),
		wire.Bytes(5, photoMask),
		wire.Bytes(8, nil),
		wire.Bytes(9, wire.Join(wire.Bytes(2, nil), wire.Bytes(3, nil), wire.Bytes(4, nil))),
	)
	colMask := wire.Join(
		wire.Bytes(4, nil),
		wire.Bytes(5, nil),
		wire.Bytes(7, nil),
		wire.Bytes(8, nil),
		wire.Bytes(10, wire.Join(
			wire.Bytes(6, wire.Bytes(1, nil)),
			wire.Bytes(7, wire.Bytes(1, nil)),
			wire.Bytes(10, nil),
		)),
		wire.Bytes(17, wire.Bytes(1, nil)),
	)

	var parts [][]byte
	parts = append(parts, wire.Bytes(1, wire.Join(
		wire.Bytes(2, itemMask),
		wire.Bytes(3, colMask),
	)))
	if resumeToken != "" {
		parts = append(parts, wire.String(4, resumeToken))
	}
	if syncToken != "" {
		parts = append(parts, wire.String(6, syncToken))
	}
	parts = append(parts,
		wire.Varint(7, 2),
		wire.Varint(11, 1),
		wire.Varint(11, 2),
		wire.Varint(11, 6),
	)
	mode := uint64(1)
	if resumeToken != "" {
		mode = 2
	}
	parts = append(parts, wire.Bytes(22, wire.Varint(1, mode)))

	tail := wire.Bytes(2, wire.Join(
		wire.Bytes(1, wire.Bytes(1, wire.Join(
			wire.Bytes(1, wire.Bytes(1, nil)),
			wire.Bytes(2, nil),
		))),
		wire.Bytes(2, nil),
	))
	return wire.Join(wire.Bytes(1, wire.Join(parts...)), tail)
}

// SyncLibraryPage fetches one page of the user's Google Photos library and albums.
// Pass empty tokens for the first page of an initial full sync, resumeToken to
// continue paging, or syncToken for an incremental delta sync.
func (c *Client) SyncLibraryPage(ctx context.Context, sess *Session, syncToken, resumeToken string) (LibrarySyncPage, error) {
	body := buildLibrarySyncRequest(syncToken, resumeToken)
	raw, err := c.authedRPC(ctx, sess, "sync-library", c.ep.LibrarySync, body, true)
	if err != nil {
		return LibrarySyncPage{}, err
	}
	return parseLibrarySyncPage(raw)
}

func parseLibrarySyncPage(raw []byte) (LibrarySyncPage, error) {
	var page LibrarySyncPage
	root, err := wire.At(raw, 1)
	if err != nil {
		return page, err
	}
	if len(root) == 0 {
		return page, nil
	}
	fields, err := wire.Fields(root)
	if err != nil {
		return page, err
	}
	for _, f := range fields {
		if f.Type != protowire.BytesType {
			continue
		}
		switch f.Num {
		case 1:
			page.ResumeToken = string(f.Bytes)
		case 6:
			page.SyncToken = string(f.Bytes)
		case 2:
			if item, ok := parseCloudMediaItem(f.Bytes); ok {
				page.Items = append(page.Items, item)
			}
		case 3:
			if alb, ok := parseCloudAlbum(f.Bytes); ok {
				page.Albums = append(page.Albums, alb)
			}
		case 9:
			if typ, _ := varintAt(f.Bytes, 1, 1); typ == 1 {
				if key, _ := wire.TextAt(f.Bytes, 1, 2, 1); key != "" {
					page.Deletions = append(page.Deletions, key)
				}
			}
		}
	}
	return page, nil
}

func parseCloudMediaItem(b []byte) (CloudMediaItem, bool) {
	key, err := wire.TextAt(b, 1)
	if err != nil || key == "" {
		return CloudMediaItem{}, false
	}
	// Filter out non-canonical copies (d2.5 entry with field 1 == 27) so
	// album-filed items do not appear duplicated alongside the main library item.
	if d2, _ := wire.At(b, 2); len(d2) > 0 {
		if fs, ferr := wire.Fields(d2); ferr == nil {
			for _, f := range fs {
				if f.Num == 5 && f.Type == protowire.BytesType {
					if propType, ok := varintAt(f.Bytes, 1); ok && propType == 27 {
						return CloudMediaItem{}, false
					}
				}
			}
		}
	}
	item := CloudMediaItem{MediaKey: key}
	if dk, _ := wire.TextAt(b, 2, 21, 1); dk != "" {
		item.DedupKey = dk
	} else if hashBytes, _ := wire.At(b, 2, 13, 1); len(hashBytes) > 0 {
		item.DedupKey = base64.RawURLEncoding.EncodeToString(hashBytes)
	} else {
		item.DedupKey = key
	}
	if name, _ := wire.TextAt(b, 2, 4); name != "" {
		item.Filename = name
	} else {
		item.Filename = key + ".jpg"
	}
	item.CollectionID, _ = wire.TextAt(b, 2, 1, 1)
	item.SizeBytes, _ = varintAt(b, 2, 10)
	item.UTCTimestamp, _ = varintAt(b, 2, 7)
	item.TrashTimestamp, _ = varintAt(b, 2, 16, 3)

	if d5, _ := wire.At(b, 5); len(d5) > 0 {
		if t, _ := varintAt(d5, 1); t == 2 {
			item.IsVideo = true
		}
		if vid, _ := wire.At(d5, 3); len(vid) > 0 {
			item.IsVideo = true
			item.Width, _ = varintAt(vid, 4, 4)
			item.Height, _ = varintAt(vid, 4, 5)
		} else if photo, _ := wire.At(d5, 2); len(photo) > 0 {
			item.Width, _ = varintAt(photo, 1, 9, 1)
			item.Height, _ = varintAt(photo, 1, 9, 2)
		}
	}
	if IsVideoFilename(item.Filename) {
		item.IsVideo = true
	}
	return item, true
}

// IsVideoFilename checks whether a filename has a known video extension.
func IsVideoFilename(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mov", ".m4v", ".3gp", ".mkv", ".webm", ".avi":
		return true
	default:
		return false
	}
}

func parseCloudAlbum(b []byte) (CloudAlbum, bool) {
	key, err := wire.TextAt(b, 1)
	if err != nil || key == "" {
		return CloudAlbum{}, false
	}
	title, _ := wire.TextAt(b, 2, 5)
	if title == "" {
		return CloudAlbum{}, false
	}
	cover, _ := wire.TextAt(b, 2, 17, 1)
	total, _ := varintAt(b, 2, 7)
	return CloudAlbum{
		Key:           key,
		Title:         title,
		CoverMediaKey: cover,
		TotalItems:    total,
	}, true
}

func varintAt(b []byte, path ...protowire.Number) (int64, bool) {
	if len(path) == 0 {
		return 0, false
	}
	cur := b
	if len(path) > 1 {
		var err error
		cur, err = wire.At(b, path[:len(path)-1]...)
		if err != nil || len(cur) == 0 {
			return 0, false
		}
	}
	target := path[len(path)-1]
	fs, err := wire.Fields(cur)
	if err != nil {
		return 0, false
	}
	for _, f := range fs {
		if f.Num == target && f.Type == protowire.VarintType {
			return int64(f.Value), true
		}
	}
	return 0, false
}

// FetchThumbnail downloads a resized JPEG thumbnail/preview for mediaKey.
// Using width/height avoids pulling full-resolution originals when browsing.
func (c *Client) FetchThumbnail(ctx context.Context, sess *Session, mediaKey string, width, height int, crop bool) ([]byte, error) {
	if mediaKey == "" {
		return nil, fmt.Errorf("photos: empty media key")
	}
	url := fmt.Sprintf("https://ap2.googleusercontent.com/gpa/%s=k-sg", mediaKey)
	if width > 0 {
		url += fmt.Sprintf("-w%d", width)
	}
	if height > 0 {
		url += fmt.Sprintf("-h%d", height)
	}
	url += "-rj-no"
	if crop {
		url += "-c"
	}

	doFetch := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", device.UserAgent())
		return c.http.Do(req)
	}

	tok, err := sess.Token(ctx, c)
	if err != nil {
		return nil, err
	}
	resp, err := doFetch(tok)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		sess.Invalidate(tok)
		tok, err = sess.Token(ctx, c)
		if err != nil {
			return nil, err
		}
		resp, err = doFetch(tok)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &Error{Op: "thumbnail", Status: resp.StatusCode}
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

// FetchOriginalBytes downloads a short-lived original content URL produced by
// DownloadURL (bounded to 120 MB) using the client's configured proxy/transport.
func (c *Client) FetchOriginalBytes(ctx context.Context, contentURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", contentURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, &Error{Op: "original", Status: resp.StatusCode}
	}
	return io.ReadAll(io.LimitReader(resp.Body, 120<<20))
}

// DoRaw executes an arbitrary HTTP request using the client's configured
// transport and proxy settings. The caller is responsible for closing Body.
func (c *Client) DoRaw(req *http.Request) (*http.Response, error) {
	return c.http.Do(req)
}

// FetchStreamManifest requests an adaptive HLS (#EXTM3U) playlist for mediaKey.
func (c *Client) FetchStreamManifest(ctx context.Context, sess *Session, mediaKey string) (string, error) {
	if mediaKey == "" {
		return "", fmt.Errorf("photos: empty media key")
	}
	u := fmt.Sprintf("https://lh3.googleusercontent.com/p/%s%%3Dmm%%2Chls-vm", mediaKey)
	doReq := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", device.UserAgent())
		return c.http.Do(req)
	}
	tok, err := sess.Token(ctx, c)
	if err != nil {
		return "", err
	}
	resp, err := doReq(tok)
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		sess.Invalidate(tok)
		tok, err = sess.Token(ctx, c)
		if err != nil {
			return "", err
		}
		resp, err = doReq(tok)
		if err != nil {
			return "", err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &Error{Op: "stream-manifest", Status: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
