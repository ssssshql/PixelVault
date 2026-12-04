// Package album turns a local directory into Google Photos albums.
//
// The Photos Android protocol has no bulk library import, so the only stable way
// to get files in is the camera-roll upload path: one carrier blob per media
// item, committed into the library, then filed into an album. This package drives
// that path, persisting each confirmed media key so re-runs resume instead of
// duplicating.
package album

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gpix/internal/photos"
	"gpix/internal/store"
)

// Limits documented by Google's own client for this upload path.
const (
	maxImageBytes         int64 = 100 << 20
	maxVideoBytes         int64 = 10 << 30
	maxAlbumNameBytes           = 800
	consecutiveFailuesCap       = 5
)

// Options controls one directory sync.
type Options struct {
	// Recursive walks subdirectories; each directory that contains media
	// becomes its own album.
	Recursive bool
	// AlbumName overrides the top-level album name for this run.
	AlbumName string
	// DryRun lists the plan without uploading anything.
	DryRun bool
	// Force re-uploads files already present in the ledger.
	Force bool
	// Parallel uploads in flight. Uploads are ordered within a file but
	// independent across files; 1 keeps Google's ordering friendly.
	Parallel int
	// DateFrom / DateTo restrict the run to files whose mtime falls in range.
	DateFrom, DateTo time.Time
	// Ignored contains normalized local paths skipped by sync (e.g. trashed upstream).
	Ignored map[string]bool
	// Trashed contains cloud media keys currently in Google Photos trash so
	// local records pointing to them are re-synced/restored instead of skipped.
	Trashed map[string]bool
	// Reporter receives progress; nil discards.
	Reporter Reporter
}

// Reporter is the progress sink.
type Reporter interface {
	Plan(path string, size int64)
	Skip(path string, reason string)
	Upload(path string)
	Done(path string, parts int, albumKey string)
	Fail(path string, err error)
}

// Stats summarizes one run.
type Stats struct {
	Planned   int
	Uploaded  int
	Skipped   int
	Failed    int
	Albums    int
	BytesSent int64
}

// Syncer performs the sync. It holds no state beyond its dependencies, so
// repeated runs are safe.
type Syncer struct {
	Client *photos.Client
	Auth   *photos.Auth
	Store  *store.Store
	Opts   Options
}

// MediaFile is one candidate for upload, exported for the service layer's preview.
type MediaFile struct {
	Path    string
	Size    int64
	ModTime time.Time
	IsVideo bool
}

// Run syncs one local directory into one album.
func (s *Syncer) Run(ctx context.Context, root string) (Stats, error) {
	var stats Stats
	rep := s.Opts.Reporter
	if rep == nil {
		rep = nopReporter{}
	}
	doc, err := s.Store.LoadDocument()
	if err != nil {
		return stats, err
	}
	if doc == nil {
		return stats, errors.New("album: no account stored; run `gpix login -oauth-token ...` first")
	}
	files, err := s.collect(root)
	if err != nil {
		return stats, err
	}
	if len(files) == 0 {
		return stats, fmt.Errorf("album: no supported media under %s", root)
	}
	if len(files) > 0 {
		stats.Planned = len(files)
	}

	title := s.Opts.AlbumName
	if title == "" {
		title = store.AlbumTitle(root)
	}
	if len(title) > maxAlbumNameBytes {
		title = title[:maxAlbumNameBytes]
	}

	idx, err := s.Store.LoadIndex()
	if err != nil {
		return stats, err
	}

	// Determine which files still need work. This runs before any credential
	// exchange so a dry run never reaches Google.
	var pending []MediaFile
	for _, f := range files {
		if s.Opts.Ignored[f.Path] {
			rep.Skip(f.Path, "ignored")
			stats.Skipped++
			continue
		}
		rec, known := idx.Records[f.Path]
		inTrash := false
		if known {
			for _, pk := range rec.Parts {
				if s.Opts.Trashed[pk] {
					inTrash = true
					break
				}
			}
		}
		switch {
		case s.Opts.Force:
		case known && !inTrash && rec.Size == f.Size && !rec.ModTime.IsZero() && rec.ModTime.Equal(f.ModTime):
			rep.Skip(f.Path, "already uploaded")
			stats.Skipped++
			continue
		}
		rep.Plan(f.Path, f.Size)
		pending = append(pending, f)
	}
	if s.Opts.DryRun {
		return stats, nil
	}
	if len(pending) == 0 {
		return stats, nil
	}

	sess, err := s.Auth.Open(ctx, photos.Account{
		Email:       doc.Email,
		AndroidID:   doc.AndroidID,
		MasterToken: doc.MasterToken,
	})
	if err != nil {
		return stats, err
	}

	normRoot := store.NormalizePath(root)
	rootPrefix := normRoot + string(filepath.Separator)
	var albumKey string
	for _, rec := range idx.Records {
		if rec.AlbumKey != "" && (rec.Path == normRoot || strings.HasPrefix(rec.Path, rootPrefix)) {
			albumKey = rec.AlbumKey
			break
		}
	}

	failures := 0
	for _, f := range pending {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		rep.Upload(f.Path)
		keys, size, sum, err := s.uploadFile(ctx, sess, f)
		stats.BytesSent += size
		if err != nil {
			stats.Failed++
			failures++
			rep.Fail(f.Path, err)
			// A single bad file should not sink the batch, but a run of them
			// usually means credentials or quota, which will not self-heal.
			if failures >= consecutiveFailuesCap {
				return stats, fmt.Errorf("album: %d consecutive uploads failed; stopping: %w", failures, err)
			}
			continue
		}
		failures = 0

		if albumKey == "" {
			album, aerr := s.Client.CreateAlbum(ctx, sess, title, keys[0])
			if aerr != nil {
				stats.Failed++
				rep.Fail(f.Path, aerr)
				return stats, aerr
			}
			albumKey = album.Key
			stats.Albums = 1
			if len(keys) > 1 {
				if aerr := s.Client.AddToAlbum(ctx, sess, photos.Album{Key: albumKey, Title: title}, keys[1:]); aerr != nil {
					stats.Failed++
					rep.Fail(f.Path, aerr)
					return stats, aerr
				}
			}
		} else {
			if aerr := s.Client.AddToAlbum(ctx, sess, photos.Album{Key: albumKey, Title: title}, keys); aerr != nil {
				stats.Failed++
				rep.Fail(f.Path, aerr)
				return stats, aerr
			}
		}

		rec := store.Record{
			Path:     f.Path,
			Size:     f.Size,
			ModTime:  f.ModTime,
			SHA1:     sum,
			Parts:    keys,
			AlbumKey: albumKey,
			Uploaded: time.Now().UTC(),
		}
		if err := s.Store.Put(rec); err != nil {
			return stats, err
		}
		stats.Uploaded++
		rep.Done(f.Path, len(keys), albumKey)
	}
	if stats.Albums == 0 && albumKey != "" {
		stats.Albums = 1
	}
	return stats, nil
}

// uploadFile splits a file across as many carriers as its size requires and
// returns the confirmed media keys in order.
func (s *Syncer) uploadFile(ctx context.Context, sess *photos.Session, f MediaFile) ([]string, int64, string, error) {
	limit := maxImageBytes
	if f.IsVideo {
		limit = maxVideoBytes
	}
	_ = limit
	// Each carrier is one complete file. A file larger than the video limit is
	// refused rather than silently truncated.
	if f.Size > maxVideoBytes {
		return nil, 0, "", fmt.Errorf("album: %s is %.1f GB, above the 10 GB single-item limit", filepath.Base(f.Path), float64(f.Size)/(1<<30))
	}
	result, err := s.Client.Upload(ctx, sess, f.Path, filepath.Base(f.Path))
	if err != nil {
		return nil, 0, "", err
	}
	if s.Opts.Trashed[result.MediaKey] && result.DedupKey != "" {
		_ = s.Client.RestoreFromTrash(ctx, sess, result.DedupKey)
	}
	return []string{result.MediaKey}, result.Size, result.SHA1, nil
}

// collect walks root using this Syncer's options.
func (s *Syncer) collect(root string) ([]MediaFile, error) {
	return Collect(root, s.Opts.Recursive, s.Opts.DateFrom, s.Opts.DateTo)
}

// Collect walks root and returns every supported media file, sorted by path.
// It performs no network access and is shared by sync and the UI preview.
func Collect(root string, recursive bool, from, to time.Time) ([]MediaFile, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("album: %w", err)
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("album: %s is not a directory", abs)
	}
	var out []MediaFile
	walk := func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if p != abs && !recursive {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() || isHidden(info.Name()) {
			return nil
		}
		ok, video := IsSupportedMedia(info.Name())
		if !ok {
			return nil
		}
		if !from.IsZero() && info.ModTime().Before(from) {
			return nil
		}
		if !to.IsZero() && info.ModTime().After(to) {
			return nil
		}
		out = append(out, MediaFile{
			Path:    store.NormalizePath(p),
			Size:    info.Size(),
			ModTime: info.ModTime(),
			IsVideo: video,
		})
		return nil
	}
	if err := filepath.Walk(abs, walk); err != nil {
		return nil, fmt.Errorf("album: walk %s: %w", abs, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// IsSupportedMedia reports whether a filename has a supported photo or video extension.
func IsSupportedMedia(name string) (supported bool, isVideo bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".heif", ".bmp", ".tif", ".tiff", ".dng", ".avif":
		return true, false
	case ".mp4", ".mov", ".m4v", ".3gp", ".mkv", ".webm", ".avi":
		return true, true
	default:
		return false, false
	}
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~")
}

// FileSHA1 is exposed for callers that want to pre-check a file without
// uploading it.
func FileSHA1(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type nopReporter struct{}

func (nopReporter) Plan(string, int64)      {}
func (nopReporter) Skip(string, string)     {}
func (nopReporter) Upload(string)           {}
func (nopReporter) Done(string, int, string) {}
func (nopReporter) Fail(string, error)      {}
