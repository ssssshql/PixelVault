// Command gpix-gui is the Wails desktop front end for gpix.
//
// It binds the UI-agnostic service in internal/app to a native window. The CLI
// (cmd/gpix) and this binary share the same service layer, so a fix in one is a
// fix in both.
package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"gpix/gui/weblogin"
	"gpix/internal/album"
	"gpix/internal/app"
	"gpix/internal/store"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed winres/app.ico
var trayIcon []byte

// App is the binding surface. Every exported method becomes window.go.main.App.<Name>
// in the front end. It holds no state of its own beyond the service and context.
type App struct {
	svc       *app.Service
	ctx       context.Context
	tray      *trayHandle
	forceQuit atomic.Bool
}

// NewApp builds the service from the same environment the CLI uses.
func NewApp() (*App, error) {
	svc, err := app.Open(app.Config{})
	if err != nil {
		return nil, err
	}
	return &App{svc: svc}, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.svc.StartAutoSync(ctx, wailsSink{ctx: ctx})
	a.tray = startTray(
		trayIcon,
		func() {
			runtime.WindowShow(ctx)
			runtime.WindowUnminimise(ctx)
		},
		func() {
			a.SyncNow()
		},
		func() {
			a.QuitApp()
		},
	)
}

func (a *App) beforeClose(ctx context.Context) bool {
	if a.forceQuit.Load() {
		return false
	}
	cfg, err := a.svc.Config()
	if err == nil && !cfg.DisableTray {
		runtime.WindowHide(ctx)
		return true
	}
	return false
}

func (a *App) shutdown(_ context.Context) {
	if a.tray != nil {
		a.tray.Close()
	}
}

// Status returns the current identity and bearer health for the header.
func (a *App) Status() (app.Status, error) {
	return a.svc.Status(a.context())
}

// CachedStatus returns the locally persisted identity immediately without network calls.
func (a *App) CachedStatus() (app.Status, error) {
	return a.svc.CachedStatus()
}

// Login exchanges a pasted oauth_token and persists the device identity.
func (a *App) Login(oauthToken string) (app.Status, error) {
	return a.svc.Login(a.context(), oauthToken)
}

// LoginWithBrowser opens an embedded WebView2 window on the Google device-setup
// page and harvests oauth_token from its cookie jar, so the user never touches
// DevTools.
//
// It returns immediately. The window runs on its own OS thread with its own
// message loop: doing that on the Wails binding thread would seize the UI
// thread and crash the process. The outcome arrives as a "login:browser"
// event carrying either a status or an error.
func (a *App) LoginWithBrowser() {
	weblogin.SetTrace(logf)
	go func() {
		logf("browser login: window opening")
		res := weblogin.Open(10 * time.Minute)
		if res.Err != nil {
			logf("browser login: window error: %v", res.Err)
			runtime.EventsEmit(a.context(), "login:browser", map[string]any{
				"ok": false, "error": res.Err.Error(),
			})
			return
		}
		logf("browser login: token captured, len=%d prefix=%s", len(res.Token), safePrefix(res.Token))
		st, err := a.svc.Login(a.context(), res.Token)
		if err != nil {
			logf("browser login: svc.Login failed: %v", err)
			runtime.EventsEmit(a.context(), "login:browser", map[string]any{
				"ok": false, "error": err.Error(),
			})
			return
		}
		logf("browser login: success email=%s", st.Email)
		runtime.EventsEmit(a.context(), "login:browser", map[string]any{
			"ok": true, "status": st,
		})
	}()
}

// logf appends a line to gpix-login.log beside the executable. The GUI has no
// console, so this is the only way a failed login leaves a trace.
func logf(format string, args ...any) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "gpix-login.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// safePrefix shows enough of a token to tell "empty" from "wrong cookie" without
// writing the whole secret to disk.
func safePrefix(t string) string {
	if len(t) <= 12 {
		return t
	}
	return t[:12] + "..."
}

// Logout forgets the local identity.
func (a *App) Logout() error { return a.svc.Logout() }

// Preview lists what a sync would upload without contacting Google.
func (a *App) Preview(root string, recursive bool) (app.Preview, error) {
	return a.svc.Preview(root, recursive)
}

// SyncOptions is the request the UI sends for a run.
type SyncOptions struct {
	Root      string `json:"root"`
	Recursive bool   `json:"recursive"`
	AlbumName string `json:"albumName"`
	DryRun    bool   `json:"dryRun"`
	Force     bool   `json:"force"`
}

// StartSync runs a sync in the background and streams progress as events.
// It returns immediately; the UI listens for sync:done / sync:fail / sync:finish.
func (a *App) StartSync(opts SyncOptions) error {
	go func() {
		_, err := a.svc.Run(a.context(), app.SyncOptions{
			Root:      opts.Root,
			Recursive: opts.Recursive,
			AlbumName: opts.AlbumName,
			DryRun:    opts.DryRun,
			Force:     opts.Force,
		}, wailsSink{ctx: a.context()})
		if err != nil {
			runtime.EventsEmit(a.context(), "sync:finish", map[string]any{"ok": false, "error": err.Error()})
			return
		}
		runtime.EventsEmit(a.context(), "sync:finish", map[string]any{"ok": true})
	}()
	return nil
}

// Records returns the upload ledger for the table.
func (a *App) Records() ([]Record, error) {
	recs, err := a.svc.Records()
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(recs))
	for _, r := range recs {
		out = append(out, Record{
			Path:     r.Path,
			Size:     r.Size,
			Parts:    len(r.Parts),
			AlbumKey: r.AlbumKey,
			Uploaded: r.Uploaded.Format("2006-01-02 15:04"),
		})
	}
	return out, nil
}

// Record is the flattened ledger row the table renders.
type Record struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Parts    int    `json:"parts"`
	AlbumKey string `json:"albumKey"`
	Uploaded string `json:"uploaded"`
}

// StateDir is shown in the footer so the user knows where credentials live.
func (a *App) StateDir() string { return a.svc.StateDir() }

// PickFolder opens the native directory chooser.
func (a *App) PickFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.context(), runtime.OpenDialogOptions{
		Title: "选择要同步到 Google Photos 的目录",
	})
}

// OpenStateDir reveals the state directory in the OS file manager.
func (a *App) OpenStateDir() {
	runtime.BrowserOpenURL(a.context(), "file:///"+a.svc.StateDir())
}

// GetConfig returns the persisted multi-folder and auto-sync settings.
func (a *App) GetConfig() (store.SyncConfig, error) {
	return a.svc.Config()
}

// SetAutoSync updates auto-sync enabled state and interval.
func (a *App) SetAutoSync(enabled bool, intervalSec int) (store.SyncConfig, error) {
	return a.svc.SetAutoSync(enabled, intervalSec)
}

// AddFolder registers a local folder for album syncing.
func (a *App) AddFolder(path string, recursive bool, albumName string) (store.SyncConfig, error) {
	return a.svc.AddFolder(path, recursive, albumName)
}

// RemoveFolder unregisters a watched folder.
func (a *App) RemoveFolder(path string) (store.SyncConfig, error) {
	return a.svc.RemoveFolder(path)
}

// ToggleFolder enables or disables automatic syncing for a single folder.
func (a *App) ToggleFolder(path string, enabled bool) (store.SyncConfig, error) {
	return a.svc.ToggleFolder(path, enabled)
}

// AlbumsOverview returns all watched folders with synced/pending counts and media items.
func (a *App) AlbumsOverview() ([]app.AlbumView, error) {
	return a.svc.AlbumsOverview()
}

// AutoSyncState returns the current status of the background auto-sync loop.
func (a *App) AutoSyncState() app.AutoSyncState {
	return a.svc.AutoSyncState()
}

// SyncNow triggers an immediate sync across all enabled folders in the background.
func (a *App) SyncNow() {
	go a.svc.SyncAllFolders(a.context(), true, wailsSink{ctx: a.context()})
}

// CloudLibrary returns the locally cached cloud albums and media items.
func (a *App) CloudLibrary() (app.CloudLibraryView, error) {
	return a.svc.CloudLibrary()
}

// RefreshCloudLibrary runs an incremental delta sync against Google Photos and
// updates the local cloud_library.json cache.
func (a *App) RefreshCloudLibrary() (app.CloudLibraryView, error) {
	return a.svc.RefreshCloudLibrary(a.context(), wailsSink{ctx: a.context()})
}

// TrashCloudMedia moves a cloud item to trash and ignores its matching local file.
func (a *App) TrashCloudMedia(mediaKey, dedupKey string) error {
	return a.svc.TrashCloudMedia(a.context(), mediaKey, dedupKey)
}

// IgnoreLocalPath adds or removes a local file from the upload ignore list.
func (a *App) IgnoreLocalPath(path string, ignored bool) (store.SyncConfig, error) {
	return a.svc.IgnoreLocalPath(path, ignored)
}

// CloudOriginalURL resolves a short-lived original-resolution URL for download or video playback.
func (a *App) CloudOriginalURL(mediaKey string, sizeBytes int64) (string, error) {
	return a.svc.CloudOriginalURL(a.context(), mediaKey, sizeBytes)
}

// SetDisableTray configures whether closing the window hides to the system tray.
func (a *App) SetDisableTray(disable bool) (store.SyncConfig, error) {
	return a.svc.SetDisableTray(disable)
}

// SetProxy validates, persists, and hot-reloads the HTTP/SOCKS5 proxy URL.
func (a *App) SetProxy(proxy string) (store.SyncConfig, error) {
	return a.svc.SetProxy(proxy)
}

// CacheStats returns disk usage of cached cloud thumbnails and previews.
func (a *App) CacheStats() app.CacheStats {
	return a.svc.CacheStats()
}

// ClearCache deletes cached cloud thumbnails and previews.
func (a *App) ClearCache() error {
	return a.svc.ClearCache()
}

// GetAutoStart reports whether PixelVault starts automatically on Windows login.
func (a *App) GetAutoStart() (bool, error) {
	return GetAutoStart()
}

// SetAutoStart enables or disables Windows login auto-start.
func (a *App) SetAutoStart(enabled bool) error {
	return SetAutoStart(enabled)
}

// SetCompactMode resizes the window between compact mini mode and full mode.
func (a *App) SetCompactMode(compact bool) {
	ctx := a.context()
	if compact {
		runtime.WindowSetMinSize(ctx, 380, 480)
		runtime.WindowSetSize(ctx, 400, 560)
	} else {
		runtime.WindowSetMinSize(ctx, 860, 560)
		runtime.WindowSetSize(ctx, 1000, 680)
	}
}

// QuitApp exits the application completely instead of hiding to the tray.
func (a *App) QuitApp() {
	a.forceQuit.Store(true)
	runtime.Quit(a.context())
}

// MigrateStateDir changes the data directory and optionally copies existing state files.
func (a *App) MigrateStateDir(newDir string, copyExisting bool) error {
	return a.svc.MigrateStateDir(newDir, copyExisting)
}

// CheckUpdate checks GitHub Releases for a newer version of PixelVault.
func (a *App) CheckUpdate() (app.UpdateInfo, error) {
	return a.svc.CheckUpdate(a.context())
}

// ApplyUpdate downloads the release binary and schedules a self-replacing restart.
func (a *App) ApplyUpdate(downloadURL string) error {
	if err := a.svc.ApplyUpdate(a.context(), downloadURL); err != nil {
		return err
	}
	a.QuitApp()
	return nil
}

func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// wailsSink forwards service progress to the front end as Wails events.
type wailsSink struct{ ctx context.Context }

func (s wailsSink) Event(name string, data map[string]any) {
	runtime.EventsEmit(s.ctx, name, data)
}

func main() {
	app, err := NewApp()
	if err != nil {
		log.Fatal(err)
	}
	startHidden := false
	for _, arg := range os.Args[1:] {
		if arg == "--minimized" {
			startHidden = true
			break
		}
	}
	err = wails.Run(&options.App{
		Title:            "PixelVault",
		Frameless:        true,
		StartHidden:      startHidden,
		Width:            1000,
		Height:           680,
		MinWidth:         860,
		MinHeight:        560,
		BackgroundColour: &options.RGBA{R: 255, G: 255, B: 255, A: 255},
		AssetServer: &assetserver.Options{
			Assets:  assets,
			Handler: mediaHandler(app),
		},
		OnStartup:     app.startup,
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.ssssshql.pixelvault.single-instance",
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				if app.ctx != nil {
					runtime.WindowShow(app.ctx)
					runtime.WindowUnminimise(app.ctx)
				}
			},
		},
		Bind: []interface{}{app},
		Windows: &windows.Options{
			IsZoomControlEnabled: false,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}

// mediaHandler serves local supported media files at /media?path=... and
// cached Google Photos thumbnails/previews at /cloud-media?key=...&kind=thumbs|preview.
func mediaHandler(a *App) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media":
			p := r.URL.Query().Get("path")
			if p == "" {
				http.Error(w, "missing path", http.StatusBadRequest)
				return
			}
			ok, _ := album.IsSupportedMedia(p)
			if !ok {
				http.Error(w, "unsupported media type", http.StatusForbidden)
				return
			}
			clean := filepath.Clean(p)
			info, err := os.Stat(clean)
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "private, max-age=3600")
			http.ServeFile(w, r, clean)
		case "/cloud-media":
			key := r.URL.Query().Get("key")
			if key == "" {
				http.Error(w, "missing key", http.StatusBadRequest)
				return
			}
			kind := r.URL.Query().Get("kind")
			cachedPath, err := a.svc.CloudMediaFile(r.Context(), key, kind)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Cache-Control", "private, max-age=86400")
			http.ServeFile(w, r, cachedPath)
		case "/cloud-video":
			key := r.URL.Query().Get("key")
			if key == "" {
				http.Error(w, "missing key", http.StatusBadRequest)
				return
			}
			sz, _ := strconv.ParseInt(r.URL.Query().Get("size"), 10, 64)
			a.svc.StreamCloudVideo(w, r, key, sz)
		case "/cloud-hls":
			key := r.URL.Query().Get("key")
			if key == "" {
				http.Error(w, "missing key", http.StatusBadRequest)
				return
			}
			a.svc.ServeCloudHLS(w, r, key)
		case "/cloud-hls-proxy":
			u := r.URL.Query().Get("u")
			if u == "" {
				http.Error(w, "missing u", http.StatusBadRequest)
				return
			}
			a.svc.ServeCloudHLSProxy(w, r, u)
		default:
			http.NotFound(w, r)
		}
	})
}
