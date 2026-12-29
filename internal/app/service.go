// Package app is the UI-agnostic service layer: everything the CLI prints and
// everything a GUI binds to goes through here, so both front ends share one
// implementation and one set of invariants.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gpix/internal/album"
	"gpix/internal/device"
	"gpix/internal/photos"
	"gpix/internal/store"
)

// Config is what a front end must supply before any call.
type Config struct {
	// StateDir holds account.json and index.json.
	StateDir string
	// Proxy is an optional http/https/socks5 URL applied to every request.
	Proxy string
}

// Service owns the client, auth and store for one state directory. All exported
// methods are safe for concurrent use by a GUI binding layer.
type Service struct {
	mu          sync.Mutex
	cfg         Config
	client      *photos.Client
	auth        *photos.Auth
	store       *store.Store
	running     bool
	autoWake    chan struct{}
	autoStateMu sync.Mutex
	autoState   AutoSyncState

	sessMu      sync.Mutex
	cachedSess  *photos.Session
	thumbFlight sync.Mutex
	thumbLocks  map[string]*sync.Mutex
	urlCacheMu  sync.Mutex
	urlCache    map[string]cachedDownloadURL
}

type cachedDownloadURL struct {
	url       string
	expiresAt time.Time
}

// Status is a snapshot the UI can render directly. It never contains credentials.
type Status struct {
	StateDir     string `json:"stateDir"`
	SignedIn     bool   `json:"signedIn"`
	Email        string `json:"email"`
	AvatarURL    string `json:"avatarUrl,omitempty"`
	AndroidID    string `json:"androidId"`
	DeviceModel  string `json:"deviceModel"`
	DeviceBuild  string `json:"deviceBuild"`
	BearerOK     bool   `json:"bearerOK"`
	BearerError  string `json:"bearerError"`
	Uploaded     int    `json:"uploaded"`
	Version      string `json:"version"`
	LastSyncedAt string `json:"lastSyncedAt,omitempty"`
}

// Version is set at link time for GUI builds.
var Version = "dev"

// Open validates the state directory and builds a client. An empty account is a
// valid state; it just means the UI must ask for a login first.
func Open(cfg Config) (*Service, error) {
	if cfg.StateDir == "" {
		cfg.StateDir = defaultStateDir()
	}
	st, err := store.Open(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	proxy := cfg.Proxy
	if proxy == "" {
		if savedCfg, cerr := st.LoadConfig(); cerr == nil {
			proxy = savedCfg.Proxy
		}
	}
	client, err := photos.New(photos.Options{Proxy: proxy})
	if err != nil {
		return nil, err
	}
	return &Service{
		cfg:        cfg,
		client:     client,
		auth:       photos.NewAuth(client),
		store:      st,
		autoWake:   make(chan struct{}, 1),
		thumbLocks: map[string]*sync.Mutex{},
		urlCache:   map[string]cachedDownloadURL{},
	}, nil
}

func defaultStateDir() string {
	if v := os.Getenv("GPIX_STATE"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		if raw, rerr := os.ReadFile(filepath.Join(filepath.Dir(exe), "data_dir.txt")); rerr == nil {
			if p := strings.TrimSpace(string(raw)); p != "" {
				return p
			}
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil {
		if raw, rerr := os.ReadFile(filepath.Join(cfgDir, "PixelVault", "data_dir.txt")); rerr == nil {
			if p := strings.TrimSpace(string(raw)); p != "" {
				return p
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "gpix-state"
	}
	return filepath.Join(home, ".gpix")
}

// MigrateStateDir copies core state files (account, config, index, cloud cache)
// into newDir and persists the pointer so future launches use newDir.
func (s *Service) MigrateStateDir(newDir string, copyExisting bool) error {
	target := store.NormalizePath(newDir)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return fmt.Errorf("无法创建目录 %s: %w", target, err)
	}
	if copyExisting && target != s.store.Dir() {
		for _, name := range []string{"account.json", "config.json", "index.json", "cloud_library.json"} {
			src := filepath.Join(s.store.Dir(), name)
			raw, err := os.ReadFile(src)
			if err != nil {
				continue
			}
			_ = os.WriteFile(filepath.Join(target, name), raw, 0o600)
		}
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	ptrDir := filepath.Join(cfgDir, "PixelVault")
	if err := os.MkdirAll(ptrDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(ptrDir, "data_dir.txt"), []byte(target+"\n"), 0o600)
}

// CachedStatus returns the persisted identity immediately without network calls
// so the UI never flashes "signed out" while Google is being contacted.
func (s *Service) CachedStatus() (Status, error) {
	out := Status{
		StateDir:    s.store.Dir(),
		DeviceModel: device.Model,
		DeviceBuild: device.Build,
		Version:     Version,
	}
	doc, err := s.store.LoadDocument()
	if err != nil {
		return out, err
	}
	idx, err := s.store.LoadIndex()
	if err != nil {
		return out, err
	}
	out.Uploaded = len(idx.Records)
	var latest time.Time
	for _, rec := range idx.Records {
		if rec.Uploaded.After(latest) {
			latest = rec.Uploaded
		}
	}
	if !latest.IsZero() {
		out.LastSyncedAt = latest.Format(time.RFC3339)
	}
	if doc == nil {
		return out, nil
	}
	out.SignedIn = true
	out.Email = doc.Email
	out.AvatarURL = doc.AvatarURL
	out.AndroidID = doc.AndroidID
	out.BearerOK = true
	return out, nil
}

// Status reports the persisted identity and whether the bearer still works.
func (s *Service) Status(ctx context.Context) (Status, error) {
	out := Status{
		StateDir:    s.store.Dir(),
		DeviceModel: device.Model,
		DeviceBuild: device.Build,
		Version:     Version,
	}
	doc, err := s.store.LoadDocument()
	if err != nil {
		return out, err
	}
	idx, err := s.store.LoadIndex()
	if err != nil {
		return out, err
	}
	out.Uploaded = len(idx.Records)
	var latest time.Time
	for _, rec := range idx.Records {
		if rec.Uploaded.After(latest) {
			latest = rec.Uploaded
		}
	}
	if !latest.IsZero() {
		out.LastSyncedAt = latest.Format(time.RFC3339)
	}
	if doc == nil {
		return out, nil
	}
	out.SignedIn = true
	out.Email = doc.Email
	out.AvatarURL = doc.AvatarURL
	out.AndroidID = doc.AndroidID
	acct := photos.Account{Email: doc.Email, AndroidID: doc.AndroidID, MasterToken: doc.MasterToken}
	sess, err := s.auth.Open(ctx, acct)
	if err != nil {
		out.BearerError = err.Error()
		return out, nil
	}
	out.BearerOK = true
	if out.AvatarURL == "" {
		if bearer, berr := sess.Token(ctx, s.client); berr == nil {
			if pic, perr := s.auth.FetchAvatarURL(ctx, bearer); perr == nil && pic != "" {
				out.AvatarURL = pic
				doc.AvatarURL = pic
				_ = s.store.SaveDocument(*doc)
			}
		}
	}
	return out, nil
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Login exchanges a browser oauth_token, proves the Photos scope works, then
// persists the identity. Nothing is written unless the whole chain succeeds.
func (s *Service) Login(ctx context.Context, oauthToken string) (Status, error) {
	acct, err := s.auth.Login(ctx, oauthToken)
	if err != nil {
		return Status{}, err
	}
	if _, err := s.auth.Open(ctx, acct); err != nil {
		return Status{}, fmt.Errorf("device identity issued but the Photos scope failed: %w", err)
	}
	if err := s.store.SaveDocument(store.Document{
		Email:        acct.Email,
		AndroidID:    acct.AndroidID,
		MasterToken:  acct.MasterToken,
		LastRefresh:  time.Now().UTC(),
		IndexVersion: 1,
	}); err != nil {
		return Status{}, err
	}
	return s.Status(ctx)
}

// Logout forgets the local identity. It does not revoke anything upstream.
func (s *Service) Logout() error {
	s.urlCacheMu.Lock()
	clear(s.urlCache)
	s.urlCacheMu.Unlock()
	s.sessMu.Lock()
	s.cachedSess = nil
	s.sessMu.Unlock()
	path := filepath.Join(s.store.Dir(), "account.json")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove account: %w", err)
	}
	return nil
}

// Preview lists what a sync would upload without contacting Google.
type Preview struct {
	Root    string       `json:"root"`
	Album   string       `json:"album"`
	Files   []PreviewRow `json:"files"`
	Pending int          `json:"pending"`
	Skipped int          `json:"skipped"`
	Bytes   int64        `json:"bytes"`
}

// PreviewRow is one file in the plan.
type PreviewRow struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Skipped  bool   `json:"skipped"`
	SkipWhy  string `json:"skipWhy,omitempty"`
	IsVideo  bool   `json:"isVideo"`
	Modified string `json:"modified"`
}

// SyncOptions mirrors album.Options for the front ends.
type SyncOptions struct {
	Root      string `json:"root"`
	Recursive bool   `json:"recursive"`
	AlbumName string `json:"albumName"`
	DryRun    bool   `json:"dryRun"`
	Force     bool   `json:"force"`
}

// SyncResult is the outcome a UI shows on completion.
type SyncResult struct {
	Planned   int    `json:"planned"`
	Uploaded  int    `json:"uploaded"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	BytesSent int64  `json:"bytesSent"`
	AlbumKey  string `json:"albumKey"`
	Elapsed   string `json:"elapsed"`
}

// Preview computes the same plan Run uses, without network access.
func (s *Service) Preview(root string, recursive bool) (Preview, error) {
	idx, err := s.store.LoadIndex()
	if err != nil {
		return Preview{}, err
	}
	cfg, _ := s.store.LoadConfig()
	ignored := ignoredMap(cfg)
	trashed := s.trashedCloudKeys()
	files, err := album.Collect(root, recursive, time.Time{}, time.Time{})
	if err != nil {
		return Preview{}, err
	}
	title := store.AlbumTitle(root)
	out := Preview{Root: root, Album: title}
	for _, f := range files {
		row := PreviewRow{
			Path:     f.Path,
			Name:     filepath.Base(f.Path),
			Size:     f.Size,
			IsVideo:  f.IsVideo,
			Modified: f.ModTime.Format("2006-01-02 15:04"),
		}
		rec, known := idx.Records[f.Path]
		inTrash := false
		if known {
			for _, pk := range rec.Parts {
				if trashed[pk] {
					inTrash = true
					break
				}
			}
		}
		if ignored[f.Path] {
			row.Skipped = true
			row.SkipWhy = "ignored"
		} else if known && !inTrash && rec.Size == f.Size && rec.ModTime.Equal(f.ModTime) {
			row.Skipped = true
			row.SkipWhy = "already uploaded"
		}
		if row.Skipped {
			out.Skipped++
		} else {
			out.Pending++
			out.Bytes += f.Size
		}
		out.Files = append(out.Files, row)
	}
	return out, nil
}

// EventSink receives sync progress. A GUI implements it over Wails events.
type EventSink interface {
	Event(name string, data map[string]any)
}

// Run performs a sync. It refuses to start a second concurrent run for the same
// service so a double-click in the UI cannot interleave uploads.
func (s *Service) Run(ctx context.Context, opts SyncOptions, sink EventSink) (SyncResult, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return SyncResult{}, errors.New("a sync is already running")
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	cfg, _ := s.store.LoadConfig()
	started := time.Now()
	rep := &sinkReporter{sink: sink}
	syncer := &album.Syncer{Client: s.client, Auth: s.auth, Store: s.store, Opts: album.Options{
		Recursive: opts.Recursive,
		AlbumName: opts.AlbumName,
		DryRun:    opts.DryRun,
		Force:     opts.Force,
		Ignored:   ignoredMap(cfg),
		Trashed:   s.trashedCloudKeys(),
		Reporter:  rep,
	}}
	stats, err := syncer.Run(ctx, opts.Root)
	return SyncResult{
		Planned:   stats.Planned,
		Uploaded:  stats.Uploaded,
		Skipped:   stats.Skipped,
		Failed:    stats.Failed,
		BytesSent: stats.BytesSent,
		AlbumKey:  rep.albumKey,
		Elapsed:   time.Since(started).Round(time.Millisecond).String(),
	}, err
}

// Records returns the ledger for the UI table.
func (s *Service) Records() ([]store.Record, error) {
	return s.store.List(nil)
}

// StateDir is exposed so the UI can show or open it.
func (s *Service) StateDir() string { return s.store.Dir() }

// sinkReporter fans album progress out to a GUI event sink.
type sinkReporter struct {
	sink     EventSink
	albumKey string
}

func (r *sinkReporter) emit(name string, data map[string]any) {
	if r.sink != nil {
		r.sink.Event(name, data)
	}
}

func (r *sinkReporter) Plan(path string, size int64) {
	r.emit("sync:plan", map[string]any{"path": path, "size": size})
}

func (r *sinkReporter) Skip(path, reason string) {
	r.emit("sync:skip", map[string]any{"path": path, "reason": reason})
}

func (r *sinkReporter) Upload(path string) {
	r.emit("sync:upload", map[string]any{"path": path})
}

func (r *sinkReporter) Done(path string, parts int, albumKey string) {
	r.albumKey = albumKey
	r.emit("sync:done", map[string]any{"path": path, "parts": parts, "albumKey": albumKey})
}

func (r *sinkReporter) Fail(path string, err error) {
	r.emit("sync:fail", map[string]any{"path": path, "error": err.Error()})
}

// AutoSyncState describes the current state of the background sync loop.
type AutoSyncState struct {
	Enabled       bool   `json:"enabled"`
	IntervalSec   int    `json:"intervalSec"`
	Running       bool   `json:"running"`
	CurrentFolder string `json:"currentFolder,omitempty"`
	LastRunAt     string `json:"lastRunAt,omitempty"`
	LastError     string `json:"lastError,omitempty"`
}

// AlbumMediaItem represents one local photo/video in an album folder with its sync state.
type AlbumMediaItem struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	IsVideo    bool   `json:"isVideo"`
	Modified   string `json:"modified"`
	Synced     bool   `json:"synced"`
	Ignored    bool   `json:"ignored,omitempty"`
	AlbumKey   string `json:"albumKey,omitempty"`
	UploadedAt string `json:"uploadedAt,omitempty"`
}

// AlbumView aggregates one watched folder as an album with synced/pending counts and media items.
type AlbumView struct {
	Path         string           `json:"path"`
	AlbumName    string           `json:"albumName"`
	Recursive    bool             `json:"recursive"`
	Enabled      bool             `json:"enabled"`
	TotalCount   int              `json:"totalCount"`
	SyncedCount  int              `json:"syncedCount"`
	PendingCount int              `json:"pendingCount"`
	PendingBytes int64            `json:"pendingBytes"`
	Error        string           `json:"error,omitempty"`
	Files        []AlbumMediaItem `json:"files"`
}

// Config returns the persisted multi-folder and auto-sync configuration.
func (s *Service) Config() (store.SyncConfig, error) {
	return s.store.LoadConfig()
}

// SetAutoSync updates auto-sync toggle and polling interval, waking the scheduler if enabled.
func (s *Service) SetAutoSync(enabled bool, intervalSec int) (store.SyncConfig, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	cfg.AutoSync = enabled
	if intervalSec >= 10 {
		cfg.IntervalSec = intervalSec
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	s.updateAutoState(func(st *AutoSyncState) {
		st.Enabled = cfg.AutoSync
		st.IntervalSec = cfg.IntervalSec
	}, nil)
	if enabled {
		s.TriggerAutoSync()
	}
	return cfg, nil
}

// AddFolder registers a local directory for album syncing.
func (s *Service) AddFolder(path string, recursive bool, albumName string) (store.SyncConfig, error) {
	norm := store.NormalizePath(path)
	st, err := os.Stat(norm)
	if err != nil || !st.IsDir() {
		return store.SyncConfig{}, fmt.Errorf("无效目录：%s", path)
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	title := albumName
	if title == "" {
		title = store.AlbumTitle(norm)
	}
	found := false
	for i := range cfg.Folders {
		if cfg.Folders[i].Path == norm {
			cfg.Folders[i].Recursive = recursive
			cfg.Folders[i].AlbumName = title
			cfg.Folders[i].Enabled = true
			found = true
			break
		}
	}
	if !found {
		cfg.Folders = append(cfg.Folders, store.SyncFolder{
			Path:      norm,
			AlbumName: title,
			Recursive: recursive,
			Enabled:   true,
			AddedAt:   time.Now().UTC(),
		})
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	if cfg.AutoSync {
		s.TriggerAutoSync()
	}
	return cfg, nil
}

// RemoveFolder unregisters a directory from the watch list (keeps already uploaded ledger records).
func (s *Service) RemoveFolder(path string) (store.SyncConfig, error) {
	norm := store.NormalizePath(path)
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	next := make([]store.SyncFolder, 0, len(cfg.Folders))
	for _, f := range cfg.Folders {
		if f.Path != norm {
			next = append(next, f)
		}
	}
	cfg.Folders = next
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// ToggleFolder enables or disables automatic syncing for a single folder.
func (s *Service) ToggleFolder(path string, enabled bool) (store.SyncConfig, error) {
	norm := store.NormalizePath(path)
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	for i := range cfg.Folders {
		if cfg.Folders[i].Path == norm {
			cfg.Folders[i].Enabled = enabled
		}
	}
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	if enabled && cfg.AutoSync {
		s.TriggerAutoSync()
	}
	return cfg, nil
}

// AlbumsOverview scans all configured folders and returns each album's files with sync status.
func (s *Service) AlbumsOverview() ([]AlbumView, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return nil, err
	}
	idx, err := s.store.LoadIndex()
	if err != nil {
		return nil, err
	}
	cloudCache, _ := s.store.LoadCloudLibrary()
	trashedKeys := map[string]bool{}
	if cloudCache != nil {
		for k, ci := range cloudCache.Items {
			if ci.TrashTimestamp > 0 {
				trashedKeys[k] = true
			}
		}
	}
	views := make([]AlbumView, 0, len(cfg.Folders))
	for _, f := range cfg.Folders {
		title := f.AlbumName
		if title == "" {
			title = store.AlbumTitle(f.Path)
		}
		v := AlbumView{
			Path:      f.Path,
			AlbumName: title,
			Recursive: f.Recursive,
			Enabled:   f.Enabled,
			Files:     []AlbumMediaItem{},
		}
		files, cerr := album.Collect(f.Path, f.Recursive, time.Time{}, time.Time{})
		if cerr != nil {
			v.Error = cerr.Error()
			views = append(views, v)
			continue
		}
		v.TotalCount = len(files)
		ignored := ignoredMap(cfg)
		for _, mf := range files {
			rec, known := idx.Records[mf.Path]
			isIgnored := ignored[mf.Path]
			inCloudTrash := false
			if known {
				for _, pk := range rec.Parts {
					if trashedKeys[pk] {
						inCloudTrash = true
						break
					}
				}
			}
			synced := !isIgnored && !inCloudTrash && known && rec.Size == mf.Size && !rec.ModTime.IsZero() && rec.ModTime.Equal(mf.ModTime)
			item := AlbumMediaItem{
				Path:     mf.Path,
				Name:     filepath.Base(mf.Path),
				Size:     mf.Size,
				IsVideo:  mf.IsVideo,
				Modified: mf.ModTime.Format("2006-01-02 15:04"),
				Synced:   synced,
				Ignored:  isIgnored,
			}
			if synced {
				v.SyncedCount++
				item.AlbumKey = rec.AlbumKey
				if !rec.Uploaded.IsZero() {
					item.UploadedAt = rec.Uploaded.Format("2006-01-02 15:04")
				}
			} else if !isIgnored {
				v.PendingCount++
				v.PendingBytes += mf.Size
			}
			v.Files = append(v.Files, item)
		}
		views = append(views, v)
	}
	return views, nil
}

// AutoSyncState returns the latest snapshot of the background sync scheduler.
func (s *Service) AutoSyncState() AutoSyncState {
	s.autoStateMu.Lock()
	defer s.autoStateMu.Unlock()
	return s.autoState
}

// TriggerAutoSync wakes the background loop to check for pending files immediately.
func (s *Service) TriggerAutoSync() {
	if s.autoWake == nil {
		return
	}
	select {
	case s.autoWake <- struct{}{}:
	default:
	}
}

// StartAutoSync runs the background polling loop until ctx is cancelled.
func (s *Service) StartAutoSync(ctx context.Context, sink EventSink) {
	cfg, _ := s.store.LoadConfig()
	s.updateAutoState(func(st *AutoSyncState) {
		st.Enabled = cfg.AutoSync
		st.IntervalSec = cfg.IntervalSec
	}, sink)

	go func() {
		// Initial delay so UI finishes mounting before first background pass.
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		var lastCloudSync time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.autoWake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
			}

			curCfg, err := s.store.LoadConfig()
			interval := 30 * time.Second
			if err == nil && curCfg.IntervalSec >= 10 {
				interval = time.Duration(curCfg.IntervalSec) * time.Second
			}
			if err == nil && curCfg.AutoSync {
				s.SyncAllFolders(ctx, false, sink)
				// Automatically delta-sync the cloud library when a SyncToken
				// already exists (throttled to at most once per 60s).
				if time.Since(lastCloudSync) >= 60*time.Second {
					if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil && cache.SyncToken != "" {
						lastCloudSync = time.Now()
						if _, rerr := s.RefreshCloudLibrary(ctx, sink); rerr == nil && sink != nil {
							sink.Event("cloud:updated", nil)
						}
					}
				}
			}
			timer.Reset(interval)
		}
	}()
}

// SyncAllFolders scans all enabled folders and uploads any pending media.
// When manual is true, it emits sync:finish even if there are no pending files.
func (s *Service) SyncAllFolders(ctx context.Context, manual bool, sink EventSink) {
	doc, err := s.store.LoadDocument()
	if err != nil || doc == nil {
		if manual && sink != nil {
			sink.Event("sync:finish", map[string]any{"ok": false, "error": "请先登录 Google 账号"})
		}
		return
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		if manual && sink != nil {
			sink.Event("sync:finish", map[string]any{"ok": false, "error": err.Error()})
		}
		return
	}

	var active []store.SyncFolder
	for _, f := range cfg.Folders {
		if f.Enabled {
			active = append(active, f)
		}
	}
	if len(active) == 0 {
		if manual && sink != nil {
			sink.Event("sync:finish", map[string]any{"ok": true, "uploaded": 0})
		}
		return
	}

	s.updateAutoState(func(st *AutoSyncState) {
		st.Enabled = cfg.AutoSync
		st.IntervalSec = cfg.IntervalSec
		st.Running = true
		st.LastError = ""
	}, sink)

	totalUploaded := 0
	var lastErr string
	for _, f := range active {
		if ctx.Err() != nil {
			break
		}
		// Check locally first so idle polling does not spam events or auth calls.
		pv, perr := s.Preview(f.Path, f.Recursive)
		if perr != nil {
			lastErr = perr.Error()
			continue
		}
		if pv.Pending == 0 {
			continue
		}
		s.updateAutoState(func(st *AutoSyncState) {
			st.CurrentFolder = f.AlbumName
		}, sink)
		res, rerr := s.Run(ctx, SyncOptions{
			Root:      f.Path,
			Recursive: f.Recursive,
			AlbumName: f.AlbumName,
		}, sink)
		totalUploaded += res.Uploaded
		if rerr != nil {
			lastErr = rerr.Error()
		}
	}

	s.updateAutoState(func(st *AutoSyncState) {
		st.Running = false
		st.CurrentFolder = ""
		st.LastRunAt = time.Now().Format("15:04:05")
		st.LastError = lastErr
	}, sink)

	if manual || totalUploaded > 0 || lastErr != "" {
		if totalUploaded > 0 {
			if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil && cache.SyncToken != "" {
				if _, rerr := s.RefreshCloudLibrary(ctx, sink); rerr == nil && sink != nil {
					sink.Event("cloud:updated", nil)
				}
			}
		}
		if sink != nil {
			if lastErr != "" {
				sink.Event("sync:finish", map[string]any{"ok": false, "error": lastErr, "uploaded": totalUploaded})
			} else {
				sink.Event("sync:finish", map[string]any{"ok": true, "uploaded": totalUploaded})
			}
		}
	}
}

func (s *Service) updateAutoState(fn func(*AutoSyncState), sink EventSink) {
	s.autoStateMu.Lock()
	fn(&s.autoState)
	snapshot := s.autoState
	s.autoStateMu.Unlock()
	if sink != nil {
		sink.Event("autosync:state", map[string]any{
			"enabled":       snapshot.Enabled,
			"intervalSec":   snapshot.IntervalSec,
			"running":       snapshot.Running,
			"currentFolder": snapshot.CurrentFolder,
			"lastRunAt":     snapshot.LastRunAt,
			"lastError":     snapshot.LastError,
		})
	}
}

// CloudLibraryView is the cached cloud albums & media items presented to the UI.
type CloudLibraryView struct {
	HasSyncToken bool                    `json:"hasSyncToken"`
	UpdatedAt    string                  `json:"updatedAt,omitempty"`
	Albums       []photos.CloudAlbum     `json:"albums"`
	Items        []photos.CloudMediaItem `json:"items"`
}

func (s *Service) ensureSession(ctx context.Context) (*photos.Session, error) {
	doc, err := s.store.LoadDocument()
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("请先登录 Google 账号")
	}
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	if s.cachedSess != nil && s.cachedSess.Account.Email == doc.Email && s.cachedSess.Account.MasterToken == doc.MasterToken {
		return s.cachedSess, nil
	}
	sess, err := s.auth.Open(ctx, photos.Account{
		Email:       doc.Email,
		AndroidID:   doc.AndroidID,
		MasterToken: doc.MasterToken,
	})
	if err != nil {
		return nil, err
	}
	s.cachedSess = sess
	return sess, nil
}

// CloudLibrary returns the locally cached cloud albums and media without hitting the network.
func (s *Service) CloudLibrary() (CloudLibraryView, error) {
	cache, err := s.store.LoadCloudLibrary()
	if err != nil {
		return CloudLibraryView{}, err
	}
	return buildCloudView(cache), nil
}

func buildCloudView(cache *store.CloudLibraryCache) CloudLibraryView {
	albums := make([]photos.CloudAlbum, 0, len(cache.Albums))
	for _, a := range cache.Albums {
		albums = append(albums, a)
	}
	sort.Slice(albums, func(i, j int) bool {
		return albums[i].Title < albums[j].Title
	})

	items := make([]photos.CloudMediaItem, 0, len(cache.Items))
	seenSig := make(map[string]bool, len(cache.Items))
	for _, it := range cache.Items {
		if it.TrashTimestamp > 0 {
			continue
		}
		if photos.IsVideoFilename(it.Filename) {
			it.IsVideo = true
		}
		if it.UTCTimestamp > 0 && it.SizeBytes > 0 {
			sig := fmt.Sprintf("%s|%d|%d", it.Filename, it.SizeBytes, it.UTCTimestamp)
			if seenSig[sig] {
				continue
			}
			seenSig[sig] = true
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].UTCTimestamp > items[j].UTCTimestamp
	})

	var updated string
	if !cache.UpdatedAt.IsZero() {
		updated = cache.UpdatedAt.Local().Format("2006-01-02 15:04:05")
	}
	return CloudLibraryView{
		HasSyncToken: cache.SyncToken != "",
		UpdatedAt:    updated,
		Albums:       albums,
		Items:        items,
	}
}

// RefreshCloudLibrary performs an incremental (or initial paged) sync of the
// user's Google Photos library, persisting metadata to cloud_library.json.
func (s *Service) RefreshCloudLibrary(ctx context.Context, sink EventSink) (CloudLibraryView, error) {
	sess, err := s.ensureSession(ctx)
	if err != nil {
		return CloudLibraryView{}, err
	}
	cache, err := s.store.LoadCloudLibrary()
	if err != nil {
		return CloudLibraryView{}, err
	}

	syncTok := cache.SyncToken
	resumeTok := ""
	const maxPages = 30
	for pageNum := 0; pageNum < maxPages; pageNum++ {
		if ctx.Err() != nil {
			break
		}
		page, perr := s.client.SyncLibraryPage(ctx, sess, syncTok, resumeTok)
		if perr != nil {
			return buildCloudView(cache), perr
		}
		for _, it := range page.Items {
			cache.Items[it.MediaKey] = it
		}
		for _, alb := range page.Albums {
			cache.Albums[alb.Key] = alb
		}
		for _, delKey := range page.Deletions {
			delete(cache.Items, delKey)
		}
		if page.SyncToken != "" {
			cache.SyncToken = page.SyncToken
		}
		cache.UpdatedAt = time.Now().UTC()
		_ = s.store.SaveCloudLibrary(cache)

		if sink != nil {
			sink.Event("cloud:progress", map[string]any{
				"items":  len(cache.Items),
				"albums": len(cache.Albums),
			})
		}
		if page.ResumeToken == "" {
			break
		}
		resumeTok = page.ResumeToken
	}
	return buildCloudView(cache), nil
}

// CloudMediaFile returns the local disk cache path for a cloud media thumbnail,
// preview, or original image, downloading it once on cache miss.
func (s *Service) CloudMediaFile(ctx context.Context, mediaKey, kind string) (string, error) {
	if kind != "preview" && kind != "original" {
		kind = "thumbs"
	}
	path, err := s.store.MediaCachePath(kind, mediaKey)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}

	lockKey := kind + ":" + mediaKey
	s.thumbFlight.Lock()
	mu, ok := s.thumbLocks[lockKey]
	if !ok {
		mu = &sync.Mutex{}
		s.thumbLocks[lockKey] = mu
	}
	s.thumbFlight.Unlock()

	mu.Lock()
	defer mu.Unlock()
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}

	sess, err := s.ensureSession(ctx)
	if err != nil {
		return "", err
	}
	var data []byte
	if kind == "original" {
		var sz int64 = 100 << 20
		if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil {
			if it, ok := cache.Items[mediaKey]; ok && it.SizeBytes > 0 {
				sz = it.SizeBytes
			}
		}
		dlURL, derr := s.client.DownloadURL(ctx, sess, mediaKey, sz)
		if derr != nil {
			return "", derr
		}
		data, err = s.client.FetchOriginalBytes(ctx, dlURL)
		if err != nil {
			return "", err
		}
	} else {
		w, h, crop := 360, 360, true
		if kind == "preview" {
			w, h, crop = 1600, 1600, false
		}
		data, err = s.client.FetchThumbnail(ctx, sess, mediaKey, w, h, crop)
		if err != nil {
			// Fallback to original content if Google's thumbnailer fails (e.g. .jpg.bmp uploads).
			var sz int64 = 100 << 20
			if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil {
				if it, ok := cache.Items[mediaKey]; ok && it.SizeBytes > 0 && it.SizeBytes < 25<<20 {
					sz = it.SizeBytes
				} else if ok && it.IsVideo {
					return "", err
				}
			}
			if dlURL, derr := s.client.DownloadURL(ctx, sess, mediaKey, sz); derr == nil {
				if origData, oerr := s.client.FetchOriginalBytes(ctx, dlURL); oerr == nil && len(origData) > 0 {
					data = origData
					err = nil
				}
			}
			if err != nil {
				return "", err
			}
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, nil
}

func ignoredMap(cfg store.SyncConfig) map[string]bool {
	m := make(map[string]bool, len(cfg.IgnoredPaths))
	for _, p := range cfg.IgnoredPaths {
		m[store.NormalizePath(p)] = true
	}
	return m
}

func (s *Service) trashedCloudKeys() map[string]bool {
	m := map[string]bool{}
	cache, err := s.store.LoadCloudLibrary()
	if err != nil || cache == nil {
		return m
	}
	for k, ci := range cache.Items {
		if ci.TrashTimestamp > 0 {
			m[k] = true
		}
	}
	return m
}

// TrashCloudMedia moves a cloud photo/video to Google Photos trash, removes it
// from the local cloud cache, and marks any matching local file as ignored so
// auto-sync does not re-upload it.
func (s *Service) TrashCloudMedia(ctx context.Context, mediaKey, dedupKey string) error {
	if mediaKey == "" {
		return errors.New("mediaKey 不能为空")
	}
	if dedupKey == "" {
		dedupKey = mediaKey
	}
	sess, err := s.ensureSession(ctx)
	if err != nil {
		return err
	}
	if err := s.client.Trash(ctx, sess, mediaKey, dedupKey); err != nil {
		return err
	}
	if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil {
		delete(cache.Items, mediaKey)
		_ = s.store.SaveCloudLibrary(cache)
	}
	if idx, ierr := s.store.LoadIndex(); ierr == nil {
		var toIgnore []string
		for p, rec := range idx.Records {
			for _, pk := range rec.Parts {
				if pk == mediaKey {
					toIgnore = append(toIgnore, p)
					break
				}
			}
		}
		if len(toIgnore) > 0 {
			for _, p := range toIgnore {
				delete(idx.Records, p)
			}
			_ = s.store.SaveIndex(idx)
			_ = s.addIgnoredPaths(toIgnore)
		}
	}
	return nil
}

func (s *Service) addIgnoredPaths(paths []string) error {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return err
	}
	seen := ignoredMap(cfg)
	for _, p := range paths {
		norm := store.NormalizePath(p)
		if !seen[norm] {
			seen[norm] = true
			cfg.IgnoredPaths = append(cfg.IgnoredPaths, norm)
		}
	}
	return s.store.SaveConfig(cfg)
}

// IgnoreLocalPath adds or removes a local file path from the upload ignore list.
func (s *Service) IgnoreLocalPath(path string, ignored bool) (store.SyncConfig, error) {
	norm := store.NormalizePath(path)
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	next := make([]string, 0, len(cfg.IgnoredPaths))
	exists := false
	for _, p := range cfg.IgnoredPaths {
		if store.NormalizePath(p) == norm {
			exists = true
			if ignored {
				next = append(next, norm)
			}
		} else {
			next = append(next, p)
		}
	}
	if ignored && !exists {
		next = append(next, norm)
	}
	cfg.IgnoredPaths = next
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	if !ignored {
		if idx, ierr := s.store.LoadIndex(); ierr == nil {
			if _, existsInLedger := idx.Records[norm]; existsInLedger {
				delete(idx.Records, norm)
				_ = s.store.SaveIndex(idx)
			}
		}
		if cfg.AutoSync {
			s.TriggerAutoSync()
		}
	}
	return cfg, nil
}

// CloudOriginalURL resolves a short-lived original-quality content URL for
// viewing/playing cloud videos or downloading full-resolution originals.
func (s *Service) CloudOriginalURL(ctx context.Context, mediaKey string, sizeBytes int64) (string, error) {
	s.urlCacheMu.Lock()
	if c, ok := s.urlCache[mediaKey]; ok && time.Now().Before(c.expiresAt) {
		s.urlCacheMu.Unlock()
		return c.url, nil
	}
	s.urlCacheMu.Unlock()

	sess, err := s.ensureSession(ctx)
	if err != nil {
		return "", err
	}
	if sizeBytes <= 0 {
		if cache, cerr := s.store.LoadCloudLibrary(); cerr == nil {
			if it, ok := cache.Items[mediaKey]; ok && it.SizeBytes > 0 {
				sizeBytes = it.SizeBytes
			}
		}
		if sizeBytes <= 0 {
			sizeBytes = 100 << 20
		}
	}
	u, err := s.client.DownloadURL(ctx, sess, mediaKey, sizeBytes)
	if err != nil {
		return "", err
	}
	s.urlCacheMu.Lock()
	s.urlCache[mediaKey] = cachedDownloadURL{url: u, expiresAt: time.Now().Add(10 * time.Minute)}
	s.urlCacheMu.Unlock()
	return u, nil
}

// StreamCloudVideo proxies an HTTP Range stream from Google's content server
// through the configured proxy/client so large videos seek and play immediately.
func (s *Service) StreamCloudVideo(w http.ResponseWriter, r *http.Request, mediaKey string, sizeBytes int64) {
	u, err := s.CloudOriginalURL(r.Context(), mediaKey, sizeBytes)
	if err != nil {
		http.Error(w, "video unavailable", http.StatusBadGateway)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", u, nil)
	if err != nil {
		http.Error(w, "invalid video URL", http.StatusBadGateway)
		return
	}
	req.Header.Set("Accept-Encoding", "identity")
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	// The regular RPC client has a two-minute whole-body timeout. Keep its
	// proxy, TLS and header timeouts, but let the player cancel long streams.
	s.mu.Lock()
	base := s.client.HTTP()
	s.mu.Unlock()
	client := http.Client{Transport: base.Transport, CheckRedirect: base.CheckRedirect}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "video connection failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			s.urlCacheMu.Lock()
			if s.urlCache[mediaKey].url == u {
				delete(s.urlCache, mediaKey)
			}
			s.urlCacheMu.Unlock()
		}
		http.Error(w, "video unavailable", http.StatusBadGateway)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "video/") {
		ct = "video/mp4"
	}
	w.Header().Set("Content-Type", ct)
	if length := resp.Header.Get("Content-Length"); length != "" {
		w.Header().Set("Content-Length", length)
	}
	// Some originals ignore Range and send a sequential 200 response.
	// Advertising seek support then makes Chromium restart the same download.
	if resp.StatusCode == http.StatusPartialContent {
		w.Header().Set("Content-Range", resp.Header.Get("Content-Range"))
		w.Header().Set("Accept-Ranges", "bytes")
	} else if req.Header.Get("Range") == "" && resp.Header.Get("Accept-Ranges") == "bytes" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

var hlsURLRe = regexp.MustCompile(`https://[^\s"']+`)

func rewriteHLSPlaylist(manifest string) string {
	return hlsURLRe.ReplaceAllStringFunc(manifest, func(raw string) string {
		return "/cloud-hls-proxy?u=" + url.QueryEscape(raw)
	})
}

func allowedHLSURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return strings.HasSuffix(h, ".googlevideo.com") ||
		strings.HasSuffix(h, ".googleusercontent.com") ||
		strings.HasSuffix(h, ".ggpht.com")
}

// ServeCloudHLS returns a rewritten HLS master playlist whose segment and variant
// URLs route through /cloud-hls-proxy so playback uses the app's configured proxy.
func (s *Service) ServeCloudHLS(w http.ResponseWriter, r *http.Request, mediaKey string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	sess, err := s.ensureSession(ctx)
	if err != nil {
		http.Error(w, "session unavailable", http.StatusUnauthorized)
		return
	}
	manifest, err := s.client.FetchStreamManifest(ctx, sess, mediaKey)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(manifest), "#EXTM3U") {
		var upstream *photos.Error
		if errors.As(err, &upstream) && upstream.Status == http.StatusNotFound {
			http.Error(w, "playlist unavailable", http.StatusNotFound)
			return
		}
		http.Error(w, "playlist unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, rewriteHLSPlaylist(manifest))
}

// ServeCloudHLSProxy proxies HLS sub-playlists and media segments through the
// configured client transport.
func (s *Service) ServeCloudHLSProxy(w http.ResponseWriter, r *http.Request, target string) {
	if !allowedHLSURL(target) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", target, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := s.client.DoRaw(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "mpegurl") || strings.Contains(target, "hls_playlist") {
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if rerr != nil {
			http.Error(w, rerr.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.WriteString(w, rewriteHLSPlaylist(string(raw)))
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// SetDisableTray configures whether closing the window hides to the system tray.
func (s *Service) SetDisableTray(disable bool) (store.SyncConfig, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	cfg.DisableTray = disable
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// SetProxy validates and persists a new HTTP/SOCKS5 proxy URL and rebuilds the
// underlying HTTP client immediately.
func (s *Service) SetProxy(proxy string) (store.SyncConfig, error) {
	client, err := photos.New(photos.Options{Proxy: proxy})
	if err != nil {
		return store.SyncConfig{}, err
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	cfg.Proxy = proxy
	if err := s.store.SaveConfig(cfg); err != nil {
		return cfg, err
	}
	s.mu.Lock()
	s.client = client
	s.auth = photos.NewAuth(client)
	s.mu.Unlock()
	s.sessMu.Lock()
	s.cachedSess = nil
	s.sessMu.Unlock()
	return cfg, nil
}

// CacheStats summarizes disk usage under <StateDir>/cache.
type CacheStats struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// CacheStats returns the number of cached thumbnails/previews and total bytes.
func (s *Service) CacheStats() CacheStats {
	var st CacheStats
	root := filepath.Join(s.store.Dir(), "cache")
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Mode().IsRegular() {
			st.Files++
			st.Bytes += info.Size()
		}
		return nil
	})
	return st
}

// ClearCache deletes cached cloud thumbnails and previews on disk.
func (s *Service) ClearCache() error {
	root := filepath.Join(s.store.Dir(), "cache")
	return os.RemoveAll(root)
}
