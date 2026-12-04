package store

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gpix/internal/photos"
)

// CloudLibraryCache persists the synced Google Photos library metadata and
// incremental sync token so subsequent refreshes only fetch deltas.
type CloudLibraryCache struct {
	SyncToken string                           `json:"syncToken,omitempty"`
	UpdatedAt time.Time                        `json:"updatedAt,omitempty"`
	Albums    map[string]photos.CloudAlbum     `json:"albums"`
	Items     map[string]photos.CloudMediaItem `json:"items"`
}

// LoadCloudLibrary reads cloud_library.json, returning an initialized empty cache if absent.
func (s *Store) LoadCloudLibrary() (*CloudLibraryCache, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	empty := &CloudLibraryCache{
		Albums: map[string]photos.CloudAlbum{},
		Items:  map[string]photos.CloudMediaItem{},
	}
	raw, err := os.ReadFile(s.path("cloud_library.json"))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read cloud_library.json: %w", err)
	}
	var cache CloudLibraryCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		return empty, nil
	}
	if cache.Albums == nil {
		cache.Albums = map[string]photos.CloudAlbum{}
	}
	if cache.Items == nil {
		cache.Items = map[string]photos.CloudMediaItem{}
	}
	return &cache, nil
}

// SaveCloudLibrary persists cloud_library.json atomically.
func (s *Store) SaveCloudLibrary(cache *CloudLibraryCache) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cache.Albums == nil {
		cache.Albums = map[string]photos.CloudAlbum{}
	}
	if cache.Items == nil {
		cache.Items = map[string]photos.CloudMediaItem{}
	}
	return writeJSONAtomic(s.path("cloud_library.json"), cache, 0o600)
}

// MediaCachePath returns the on-disk cache path for a cloud media thumbnail,
// preview, or original image.
func (s *Store) MediaCachePath(kind, mediaKey string) (string, error) {
	ext := ".jpg"
	switch kind {
	case "thumbs", "preview":
	case "original":
		ext = ".bin"
	default:
		kind = "thumbs"
	}
	dir := filepath.Join(s.dir, "cache", kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(mediaKey))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+ext), nil
}
