//go:build windows

// Package weblogin opens a native Win32 window hosting a WebView2 control on the
// Google device-setup page and reads the oauth_token cookie once the user has
// signed in.
//
// This exists so the user never has to open DevTools: they log in inside the
// window and the token is harvested from the browser's own cookie jar. The
// window closes itself the moment a usable token appears.
//
// Cookie access note: ICoreWebView2CookieManager::GetCookies is asynchronous and
// takes an ICoreWebView2GetCookiesCompletedHandler. go-webview2's wrapper passes
// a plain pointer there, which faults, so the handler is implemented here as a
// small COM object and the vtable is called directly.
package weblogin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmTimer   = 0x0113
	wmSize    = 0x0005
	swShow    = 5
	cwUseDef  = 0x80000000
	wsOverlap = 0x00CF0000
	wsVisible = 0x10000000
	timerID   = 1001
	// Poll interval for the cookie jar; WebView2 exposes no change callback here.
	pollMillis = 800
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procUpdateWindow     = user32.NewProc("UpdateWindow")
	procSetFocus         = user32.NewProc("SetFocus")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procSetTimer         = user32.NewProc("SetTimer")
	procKillTimer        = user32.NewProc("KillTimer")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procGetClientRect    = user32.NewProc("GetClientRect")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type msgStruct struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// trace, when set, receives diagnostic lines about cookie probing.
var trace func(format string, args ...any)

// SetTrace installs a diagnostic sink for cookie probing.
func SetTrace(f func(format string, args ...any)) { trace = f }

// Result is what the window reports back.
type Result struct {
	Token string
	Err   error
}

// loginURL is the device-setup flow: the only page that mints an oauth_token
// usable by the ac2dm exchange.
const loginURL = "https://accounts.google.com/EmbeddedSetup"

// cookieURIs are probed in order; the token can land on any of these hosts.
var cookieURIs = []string{
	"https://accounts.google.com/",
	"https://accounts.google.cn/",
	"https://accounts.youtube.com/",
	"https://www.google.com/",
	"https://www.google.cn/",
	"https://photos.google.com/",
	"https://myaccount.google.com/",
}

// Open shows the login window and blocks until a token is captured, the user
// closes the window, or timeout elapses. Call it from its own goroutine.
func Open(timeout time.Duration) Result {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	done := make(chan Result, 1)
	var once sync.Once
	finish := func(r Result) {
		once.Do(func() { done <- r })
	}

	var (
		chromium   *edge.Chromium
		cookieMgr  *edge.ICoreWebView2CookieManager
		validating atomic.Bool
		saved      atomic.Bool
		wndProc    func(h, m, w, l uintptr) uintptr
	)

	className, _ := syscall.UTF16PtrFromString("gpixWebLogin")
	title, _ := syscall.UTF16PtrFromString("PixelVault - Google 登录")
	hinst, _, _ := procGetModuleHandleW.Call(0)

	wndProc = func(h, m, w, l uintptr) uintptr {
		switch m {
		case wmTimer:
			if uint32(w) == timerID && cookieMgr != nil && !validating.Load() && !saved.Load() {
				validating.Store(true)
				requestToken(cookieMgr, func(tok string) {
					if tok != "" && !saved.Load() {
						saved.Store(true)
						if trace != nil {
							trace("token found, closing window")
						}
						finish(Result{Token: tok})
						procDestroyWindow.Call(h)
						return
					}
					validating.Store(false)
				})
			}
			return 0
		case wmClose:
			// DestroyWindow sends WM_CLOSE first, so a successful capture also
			// lands here. Only report a close error when no token was captured.
			if saved.Load() {
				procDestroyWindow.Call(h)
				return 0
			}
			if trace != nil {
				trace("WM_CLOSE received (window closing without token)")
			}
			finish(Result{Err: errors.New("登录窗口已关闭")})
			procDestroyWindow.Call(h)
			return 0
		case wmDestroy:
			if trace != nil {
				trace("WM_DESTROY received")
			}
			procPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(h, m, w, l)
		return r
	}

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		Style:         0x0020, // CS_OWNDC
		LpfnWndProc:   syscall.NewCallback(func(h, m, w, l uintptr) uintptr { return wndProc(h, m, w, l) }),
		HInstance:     windows.Handle(hinst),
		HbrBackground: windows.Handle(6), // COLOR_WINDOW
		LpszClassName: className,
	}
	if rc, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); rc == 0 {
		println("[weblogin] RegisterClassExW failed:", err.Error())
	}

	hwndRaw, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlap|wsVisible,
		cwUseDef, cwUseDef, 520, 740,
		0, 0, hinst, 0,
	)
	if hwndRaw == 0 {
		return Result{Err: errors.New("无法创建登录窗口")}
	}

	// A second WebView2 in the same process must not share the main window's
	// user data folder; give this login window its own throwaway profile.
	tmpDataPath := filepath.Join(os.TempDir(), fmt.Sprintf("gpix-login-%d", time.Now().UnixNano()))
	defer os.RemoveAll(tmpDataPath)

	chromium = edge.NewChromium()
	chromium.DataPath = tmpDataPath
	if !chromium.Embed(hwndRaw) {
		procDestroyWindow.Call(hwndRaw)
		return Result{Err: errors.New("无法启动内嵌浏览器")}
	}
	if cm, err := chromium.GetCookieManager(); err == nil && cm != nil {
		cookieMgr = cm
		defer cookieMgr.Release()
	} else {
		procDestroyWindow.Call(hwndRaw)
		return Result{Err: errors.New("无法访问浏览器 Cookie 管理器")}
	}

	chromium.Resize()
	chromium.Navigate(loginURL)
	procShowWindow.Call(hwndRaw, swShow)
	procUpdateWindow.Call(hwndRaw)
	procSetFocus.Call(hwndRaw)
	procSetTimer.Call(hwndRaw, timerID, pollMillis, 0)

	// Watchdog: close the window if the user never finishes.
	stopWatchdog := make(chan struct{})
	defer close(stopWatchdog)
	go func() {
		select {
		case <-time.After(timeout):
			if !saved.Load() {
				finish(Result{Err: errors.New("登录超时")})
				procDestroyWindow.Call(hwndRaw)
			}
		case <-stopWatchdog:
		}
	}()

	var msg msgStruct
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	procKillTimer.Call(hwndRaw, timerID)

	select {
	case r := <-done:
		return r
	default:
		return Result{Err: errors.New("登录窗口已关闭")}
	}
}

// ---------- asynchronous cookie read ----------

// getCookiesHandlerVtbl is the COM vtable for
// ICoreWebView2GetCookiesCompletedHandler: IUnknown plus Invoke.
type getCookiesHandlerVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	Invoke         uintptr
}

type getCookiesHandler struct {
	vtbl     *getCookiesHandlerVtbl
	callback func(string, []string)
}

var (
	cookieHandlersMu sync.Mutex
	cookieHandlers   = make(map[*getCookiesHandler]struct{})

	cookieHandlerVtbl = &getCookiesHandlerVtbl{
		QueryInterface: syscall.NewCallback(func(this, _, ppv uintptr) uintptr {
			if ppv != 0 {
				*(*uintptr)(unsafe.Pointer(ppv)) = this
			}
			return 0
		}),
		AddRef: syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		Release: syscall.NewCallback(func(uintptr) uintptr { return 1 }),
		Invoke: syscall.NewCallback(func(this, result, listPtr uintptr) uintptr {
			h := (*getCookiesHandler)(unsafe.Pointer(this))
			cookieHandlersMu.Lock()
			delete(cookieHandlers, h)
			cookieHandlersMu.Unlock()
			if int32(result) >= 0 && listPtr != 0 && h.callback != nil {
				tok, names := scanCookieList((*edge.ICoreWebView2CookieList)(unsafe.Pointer(listPtr)))
				h.callback(tok, names)
			} else if h.callback != nil {
				h.callback("", nil)
			}
			return 0
		}),
	}
)

// requestToken reads the whole cookie jar once. GetCookies with an empty URI
// returns every cookie in the profile, which avoids guessing which host Google
// happened to plant oauth_token on.
func requestToken(cm *edge.ICoreWebView2CookieManager, cb func(string)) {
	uri, err := windows.UTF16PtrFromString("")
	if err != nil {
		cb("")
		return
	}
	h := &getCookiesHandler{vtbl: cookieHandlerVtbl, callback: func(tok string, names []string) {
		if trace != nil {
			trace("cookie jar: %d cookies %v", len(names), names)
		}
		cb(tok)
	}}
	cookieHandlersMu.Lock()
	cookieHandlers[h] = struct{}{}
	cookieHandlersMu.Unlock()

	// ICoreWebView2CookieManager vtable: [0]QI [1]AddRef [2]Release
	// [3]CreateCookie [4]CopyCookie [5]GetCookies
	vtbl := *(**[6]uintptr)(unsafe.Pointer(cm))
	hr, _, _ := syscall.SyscallN(
		vtbl[5],
		uintptr(unsafe.Pointer(cm)),
		uintptr(unsafe.Pointer(uri)),
		uintptr(unsafe.Pointer(h)),
	)
	if hr != 0 {
		cookieHandlersMu.Lock()
		delete(cookieHandlers, h)
		cookieHandlersMu.Unlock()
		if trace != nil {
			trace("GetCookies(empty) failed hr=0x%x", hr)
		}
		cb("")
	}
}

// scanCookieList returns the oauth_token value if present in the list, and
// reports every cookie name seen so a miss can be diagnosed from the log.
func scanCookieList(list *edge.ICoreWebView2CookieList) (token string, names []string) {
	n, err := list.GetCount()
	if err != nil || n == 0 {
		return "", nil
	}
	for i := uint32(0); i < n; i++ {
		c, err := list.GetItem(i)
		if err != nil || c == nil {
			continue
		}
		name, _ := c.GetName()
		val, _ := c.GetValue()
		c.Release()
		if name == "" {
			continue
		}
		names = append(names, name)
		if name == "oauth_token" && val != "" && token == "" {
			token = val
		}
	}
	return token, names
}
