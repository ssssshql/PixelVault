// Package store keeps the two things this tool cannot afford to lose: the
// device identity (android id + master token) and the mapping from local files
// to the media keys already uploaded for them.
//
// It is deliberately a directory of JSON files rather than a database: the
// state is tiny, human-inspectable, and easy to back up by hand.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Document is the on-disk account state.
type Document struct {
	Email        string    `json:"email"`
	AvatarURL    string    `json:"avatar_url,omitempty"`
	AndroidID    string    `json:"android_id"`
	MasterToken  string    `json:"master_token"`
	LastRefresh  time.Time `json:"last_refresh,omitempty"`
	IndexVersion int       `json:"index_version"`
}

// Record maps one local file to its uploaded media keys. Keys are ordered by
// part index, and AlbumKey is set once the album exists.
type Record struct {
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	ModTime  time.Time `json:"mod_time"`
	SHA1     string    `json:"sha1"`
	Parts    []string  `json:"parts"`
	AlbumKey string    `json:"album_key,omitempty"`
	Uploaded time.Time `json:"uploaded"`
}

// Index is the per-account upload ledger.
type Index struct {
	Version int               `json:"version"`
	Records map[string]Record `json:"records"` // keyed by normalized path
}

// Store owns one account's state directory.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open prepares dir with owner-only permissions.
func Open(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("store: resolve %q: %w", dir, err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("store: create %q: %w", abs, err)
	}
	if st, err := os.Lstat(abs); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("store: %q is not a directory", abs)
	}
	return &Store{dir: abs}, nil
}

// Dir returns the resolved state directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

// LoadDocument reads the account state, returning (nil, nil) when absent.
func (s *Store) LoadDocument() (*Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path("account.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read account: %w", err)
	}
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("store: parse account.json: %w", err)
	}
	if doc.MasterToken == "" || doc.AndroidID == "" {
		return nil, errors.New("store: account.json is missing credentials; run login again")
	}
	return &doc, nil
}

// SaveDocument writes the account state atomically with 0600 permissions.
func (s *Store) SaveDocument(doc Document) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(s.path("account.json"), doc, 0o600)
}

// LoadIndex reads the upload ledger, initializing an empty one when absent.
func (s *Store) LoadIndex() (*Index, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path("index.json"))
	if errors.Is(err, os.ErrNotExist) {
		return &Index{Version: 1, Records: map[string]Record{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read index: %w", err)
	}
	var idx Index
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("store: parse index.json: %w", err)
	}
	if idx.Records == nil {
		idx.Records = map[string]Record{}
	}
	if idx.Version == 0 {
		idx.Version = 1
	}
	return &idx, nil
}

// SaveIndex writes the ledger atomically.
func (s *Store) SaveIndex(idx *Index) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx.Records == nil {
		idx.Records = map[string]Record{}
	}
	return writeJSONAtomic(s.path("index.json"), idx, 0o600)
}

// Put records one upload result and persists immediately, so an interrupted run
// never re-uploads media it already confirmed.
func (s *Store) Put(rec Record) error {
	idx, err := s.LoadIndex()
	if err != nil {
		return err
	}
	rec.Uploaded = time.Now().UTC()
	idx.Records[rec.Path] = rec
	return s.SaveIndex(idx)
}

// List returns ledger entries sorted by path for stable output.
func (s *Store) List(paths []string) ([]Record, error) {
	idx, err := s.LoadIndex()
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(idx.Records))
	if len(paths) > 0 {
		for _, p := range paths {
			if rec, ok := idx.Records[p]; ok {
				out = append(out, rec)
			}
		}
	} else {
		for _, rec := range idx.Records {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// writeJSONAtomic writes to a sibling temp file, fsyncs, and renames over the
// target, so a crash leaves either the old or the new file but never a torn one.
func writeJSONAtomic(path string, value any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode %s: %w", filepath.Base(path), err)
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return fmt.Errorf("store: write %s: %w", filepath.Base(path), err)
	}
	if _, err = f.Write(raw); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("store: write %s: %w", filepath.Base(path), err)
	}
	if err = f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("store: sync %s: %w", filepath.Base(path), err)
	}
	if err = f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("store: close %s: %w", filepath.Base(path), err)
	}
	// On Windows the OpenFile mode only toggles the read-only bit, so the
	// permission is applied explicitly once the handle is closed.
	if err = os.Chmod(tmp, perm); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("store: restrict %s: %w", filepath.Base(path), err)
	}
	if err = os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("store: publish %s: %w", filepath.Base(path), err)
	}
	return nil
}

// NormalizePath canonicalizes a local path for ledger keys so that ./a/b and
// a/b do not produce duplicate uploads.
func NormalizePath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

// AlbumTitle derives the Photos album title from a directory name, falling back
// to the last path unit so an album is always named after something stable.
func AlbumTitle(p string) string {
	base := filepath.Base(filepath.Clean(p))
	if base == "." || base == string(filepath.Separator) || base == "" {
		return "gpix"
	}
	base = strings.TrimSpace(base)
	if len(base) > 200 {
		base = base[:200]
	}
	return base
}

// SyncFolder represents one local directory watched for album synchronization.
type SyncFolder struct {
	Path      string    `json:"path"`
	AlbumName string    `json:"albumName"`
	Recursive bool      `json:"recursive"`
	Enabled   bool      `json:"enabled"`
	AddedAt   time.Time `json:"addedAt"`
}

// SyncConfig persists the user's multi-folder and auto-sync preferences.
type SyncConfig struct {
	AutoSync     bool         `json:"autoSync"`
	IntervalSec  int          `json:"intervalSec"`
	DisableTray  bool         `json:"disableTray,omitempty"`
	Proxy        string       `json:"proxy,omitempty"`
	IgnoredPaths []string     `json:"ignoredPaths,omitempty"`
	Folders      []SyncFolder `json:"folders"`
}

// LoadConfig reads config.json or returns sensible defaults when absent.
func (s *Store) LoadConfig() (SyncConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	def := SyncConfig{
		AutoSync:    true,
		IntervalSec: 30,
		Folders:     []SyncFolder{},
	}
	raw, err := os.ReadFile(s.path("config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return def, fmt.Errorf("store: read config: %w", err)
	}
	var cfg SyncConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return def, fmt.Errorf("store: parse config.json: %w", err)
	}
	if cfg.IntervalSec < 10 {
		cfg.IntervalSec = 30
	}
	if cfg.Folders == nil {
		cfg.Folders = []SyncFolder{}
	}
	return cfg, nil
}

// SaveConfig writes config.json atomically.
func (s *Store) SaveConfig(cfg SyncConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.IntervalSec < 10 {
		cfg.IntervalSec = 30
	}
	if cfg.Folders == nil {
		cfg.Folders = []SyncFolder{}
	}
	return writeJSONAtomic(s.path("config.json"), cfg, 0o600)
}
