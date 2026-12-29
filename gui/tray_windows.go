//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var runRegPath = `Software\Microsoft\Windows\CurrentVersion\Run`

const runRegName = "PixelVault"

func autoStartCommand(exe string) string {
	return `"` + exe + `" --minimized`
}

// Only recognize the quoted command produced by SetAutoStart.
func autoStartTarget(command string) string {
	path, ok := strings.CutPrefix(command, `"`)
	if !ok {
		return ""
	}
	path, ok = strings.CutSuffix(path, `" --minimized`)
	if !ok || strings.Contains(path, `"`) || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".exe") {
		return ""
	}
	return path
}

func registeredAutoStartExe() (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer k.Close()
	val, typ, err := k.GetStringValue(runRegName)
	if err == registry.ErrNotExist || err == registry.ErrUnexpectedType {
		return "", nil
	}
	if err != nil || typ != registry.SZ {
		return "", err
	}
	return autoStartTarget(val), nil
}

// GetAutoStart reports whether this copy is registered for silent login.
func GetAutoStart() (bool, error) {
	target, err := registeredAutoStartExe()
	if err != nil || target == "" {
		return false, err
	}
	exe, err := os.Executable()
	return strings.EqualFold(target, exe), err
}

// Repair a moved portable build. Never probe UNC paths or take over a
// registration for another copy that still exists.
func repairAutoStart() error {
	target, err := registeredAutoStartExe()
	if err != nil || len(filepath.VolumeName(target)) != 2 {
		return err
	}
	if _, err := os.Stat(target); os.IsNotExist(err) {
		return SetAutoStart(true)
	}
	return nil
}

// SetAutoStart writes or deletes the HKCU Run entry for PixelVault.
// When enabled, it passes --minimized so the app starts silently in the tray.
func SetAutoStart(enabled bool) error {
	if !enabled {
		k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
		if err != nil {
			if err == registry.ErrNotExist {
				return nil
			}
			return err
		}
		defer k.Close()
		err = k.DeleteValue(runRegName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runRegName, autoStartCommand(exe))
}

// ---------- Win32 System Tray (Shell_NotifyIconW) ----------

var (
	user32Tray   = windows.NewLazySystemDLL("user32.dll")
	shell32Tray  = windows.NewLazySystemDLL("shell32.dll")
	kernel32Tray = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW   = user32Tray.NewProc("RegisterClassExW")
	pCreateWindowExW    = user32Tray.NewProc("CreateWindowExW")
	pDefWindowProcW     = user32Tray.NewProc("DefWindowProcW")
	pGetMessageW        = user32Tray.NewProc("GetMessageW")
	pTranslateMessage   = user32Tray.NewProc("TranslateMessage")
	pDispatchMessageW   = user32Tray.NewProc("DispatchMessageW")
	pPostQuitMessage    = user32Tray.NewProc("PostQuitMessage")
	pPostMessageW       = user32Tray.NewProc("PostMessageW")
	pDestroyWindow      = user32Tray.NewProc("DestroyWindow")
	pLoadImageW         = user32Tray.NewProc("LoadImageW")
	pDestroyIcon        = user32Tray.NewProc("DestroyIcon")
	pCreatePopupMenu    = user32Tray.NewProc("CreatePopupMenu")
	pAppendMenuW        = user32Tray.NewProc("AppendMenuW")
	pDestroyMenu        = user32Tray.NewProc("DestroyMenu")
	pTrackPopupMenu     = user32Tray.NewProc("TrackPopupMenu")
	pSetForegroundWin   = user32Tray.NewProc("SetForegroundWindow")
	pGetCursorPos       = user32Tray.NewProc("GetCursorPos")
	pShellNotifyIconW   = shell32Tray.NewProc("Shell_NotifyIconW")
	pGetModuleHandleW   = kernel32Tray.NewProc("GetModuleHandleW")
)

const (
	wmUser          = 0x0400
	wmTrayCallback  = wmUser + 1
	wmCommand       = 0x0111
	wmClose         = 0x0010
	wmDestroy       = 0x0002
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmBottom   = 0x0020
	tpmLeft     = 0x0000

	cmdOpen = 1001
	cmdSync = 1002
	cmdQuit = 1003
)

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             windows.Handle
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     windows.Handle
}

type trayWndClassExW struct {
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

type trayMsg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

type trayHandle struct {
	hwnd windows.Handle
	nid  notifyIconDataW
}

func startTray(icoBytes []byte, onShow, onSync, onQuit func()) *trayHandle {
	th := &trayHandle{}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tmpIco := filepath.Join(os.TempDir(), "pixelvault-tray.ico")
		_ = os.WriteFile(tmpIco, icoBytes, 0o600)
		defer os.Remove(tmpIco)

		icoPtr, _ := syscall.UTF16PtrFromString(tmpIco)
		hicon, _, _ := pLoadImageW.Call(0, uintptr(unsafe.Pointer(icoPtr)), 1, 0, 0, 0x0010|0x0040)
		if hicon != 0 {
			defer pDestroyIcon.Call(hicon)
		}

		className, _ := syscall.UTF16PtrFromString("PixelVaultTrayClass")
		hinst, _, _ := pGetModuleHandleW.Call(0)

		showMenu := func(hwnd uintptr) {
			menu, _, _ := pCreatePopupMenu.Call()
			if menu == 0 {
				return
			}
			defer pDestroyMenu.Call(menu)

			sOpen, _ := syscall.UTF16PtrFromString("打开 PixelVault")
			sSync, _ := syscall.UTF16PtrFromString("立即同步")
			sQuit, _ := syscall.UTF16PtrFromString("退出程序")
			pAppendMenuW.Call(menu, mfString, cmdOpen, uintptr(unsafe.Pointer(sOpen)))
			pAppendMenuW.Call(menu, mfString, cmdSync, uintptr(unsafe.Pointer(sSync)))
			pAppendMenuW.Call(menu, mfSeparator, 0, 0)
			pAppendMenuW.Call(menu, mfString, cmdQuit, uintptr(unsafe.Pointer(sQuit)))

			var pt struct{ X, Y int32 }
			pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			pSetForegroundWin.Call(hwnd)
			pTrackPopupMenu.Call(menu, tpmBottom|tpmLeft, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
			pPostMessageW.Call(hwnd, 0, 0, 0)
		}

		wndProc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
			switch m {
			case wmTrayCallback:
				switch l {
				case wmLButtonUp, wmLButtonDblClk:
					if onShow != nil {
						onShow()
					}
				case wmRButtonUp:
					showMenu(h)
				}
				return 0
			case wmCommand:
				switch uint16(w & 0xFFFF) {
				case cmdOpen:
					if onShow != nil {
						onShow()
					}
				case cmdSync:
					if onSync != nil {
						onSync()
					}
				case cmdQuit:
					if onQuit != nil {
						onQuit()
					}
				}
				return 0
			case wmClose:
				pDestroyWindow.Call(h)
				return 0
			case wmDestroy:
				pPostQuitMessage.Call(0)
				return 0
			}
			r, _, _ := pDefWindowProcW.Call(h, m, w, l)
			return r
		})

		wc := trayWndClassExW{
			CbSize:        uint32(unsafe.Sizeof(trayWndClassExW{})),
			LpfnWndProc:   wndProc,
			HInstance:     windows.Handle(hinst),
			LpszClassName: className,
		}
		pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		hwndRaw, _, _ := pCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(className)),
			0, 0, 0, 0, 0, 0, 0, hinst, 0,
		)
		if hwndRaw == 0 {
			return
		}
		th.hwnd = windows.Handle(hwndRaw)
		th.nid = notifyIconDataW{
			CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			Hwnd:             th.hwnd,
			UID:              1,
			UFlags:           nifMessage | nifIcon | nifTip,
			UCallbackMessage: wmTrayCallback,
			HIcon:            windows.Handle(hicon),
		}
		tip, _ := syscall.UTF16FromString("PixelVault - Google Photos 同步")
		copy(th.nid.SzTip[:], tip)
		pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&th.nid)))

		var msg trayMsg
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&th.nid)))
	}()
	return th
}

func (t *trayHandle) Close() {
	if t != nil && t.hwnd != 0 {
		pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&t.nid)))
		pPostMessageW.Call(uintptr(t.hwnd), wmClose, 0, 0)
	}
}
