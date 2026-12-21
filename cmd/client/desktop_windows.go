package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// The window and icon live on one thread. Use a hidden top-level window so
// Explorer can broadcast TaskbarCreated after a restart.
var (
	user        = syscall.NewLazyDLL("user32.dll")
	shell       = syscall.NewLazyDLL("shell32.dll")
	notify      = shell.NewProc("Shell_NotifyIconW")
	defaultProc = user.NewProc("DefWindowProcW")
	post        = user.NewProc("PostMessageW")
)

const (
	trayMessage = 0x8001
	wmClose     = 0x10
	wmDestroy   = 2
	wmTimer     = 0x113
	leftUp      = 0x202
	rightUp     = 0x205
	nimAdd      = 0
	nimDelete   = 2
)

type windowClass struct {
	style                              uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}

type point struct{ x, y int32 }
type message struct {
	window         uintptr
	id             uint32
	wParam, lParam uintptr
	time           uint32
	pos            point
	private        uint32
}

// NOTIFYICONDATAW, including the fields reserved for balloon notifications.
type iconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func dialog(window uintptr, text string, flags uintptr) uintptr {
	v, _, _ := user.NewProc("MessageBoxW").Call(window, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("印桥 · PrintBridge 1.2"))), flags)
	return v
}

func startupError(err error) { dialog(0, "印桥启动失败。\n"+err.Error(), 0x10) }

// 32-bit BGRA, bottom-up. Draw a mint printer with a status light and page.
func printerIcon() uintptr {
	var pixels [32 * 32]uint32
	var mask [32 * 4]byte
	rect := func(x, y, w, h int, c uint32) {
		for row := y; row < y+h; row++ {
			for col := x; col < x+w; col++ {
				pixels[(31-row)*32+col] = c
			}
		}
	}
	const ink, mint, paper = 0xff10493f, 0xff65d3ad, 0xfffffef4
	rect(6, 1, 20, 30, ink)
	rect(8, 3, 16, 26, paper)
	rect(1, 9, 30, 14, ink)
	rect(3, 11, 26, 10, mint)
	rect(24, 13, 3, 3, 0xffffdc70)
	rect(5, 17, 22, 6, ink)
	rect(8, 19, 16, 10, paper)
	rect(10, 21, 12, 2, ink)
	rect(10, 25, 8, 2, ink)
	for i, p := range pixels {
		if p == 0 {
			mask[i/8] |= 0x80 >> uint(i%8)
		}
	}
	icon, _, _ := user.NewProc("CreateIcon").Call(0, 32, 32, 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&pixels[0])))
	return icon
}

// Same shortcut and ownership check as Login.cmd, including v1.1 shortcuts.
// Pass paths as data. Never modify the login setting merely by starting the app.
func loginEnabled() bool {
	var path [260]uint16
	hr, _, _ := shell.NewProc("SHGetFolderPathW").Call(0, 7, 0, 0, uintptr(unsafe.Pointer(&path[0])))
	if hr != 0 {
		return false
	}
	_, err := os.Stat(filepath.Join(syscall.UTF16ToString(path[:]), "PrintBridge.lnk"))
	return err == nil
}

func changeLogin(enable bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	const script = `$ErrorActionPreference='Stop'
$path=Join-Path ([Environment]::GetFolderPath('Startup')) 'PrintBridge.lnk'
$link=(New-Object -ComObject WScript.Shell).CreateShortcut($path)
if ((Test-Path -LiteralPath $path) -and $link.Description -ne 'PrintBridge login shortcut') {exit 2}
if ($env:PB_ENABLE -eq 'true') {
  $link.TargetPath=$env:PB_APP
  $link.WorkingDirectory=[IO.Path]::GetDirectoryName($env:PB_APP)
  $link.Description='PrintBridge login shortcut'
  $link.Arguments='-no-browser'
  $link.WindowStyle=7
  $link.Save()
} elseif(Test-Path -LiteralPath $path){Remove-Item -LiteralPath $path}`
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "PB_APP="+exe, fmt.Sprintf("PB_ENABLE=%t", enable))
	return cmd.Run()
}

func trayMenu(hwnd uintptr, url string) {
	menu, _, _ := user.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer user.NewProc("DestroyMenu").Call(menu)
	item := func(flags, id uintptr, label string) {
		user.NewProc("AppendMenuW").Call(menu, flags, id, uintptr(unsafe.Pointer(wide(label))))
	}
	enabled := loginEnabled()
	var checked uintptr
	if enabled {
		checked = 8
	}
	item(0, 1, "打开印桥")
	item(checked, 2, "登录时自动启动")
	item(0x800, 0, "")
	item(0, 3, "退出印桥")
	var pos point
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pos)))
	user.NewProc("SetForegroundWindow").Call(hwnd)
	action, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(pos.x), uintptr(pos.y), 0, hwnd, 0)
	post.Call(hwnd, 0, 0, 0)
	switch action {
	case 1:
		go openBrowser(url)
	case 2:
		if err := changeLogin(!enabled); err != nil {
			dialog(hwnd, "无法更改登录自启。请检查启动文件夹权限和同名快捷方式。", 0x10)
		}
	case 3:
		if dialog(hwnd, "退出后这台电脑将暂停收发打印任务。确定退出印桥？", 0x124) == 6 {
			post.Call(hwnd, wmClose, 0, 0)
		}
	}
}

func runDesktop(ctx context.Context, url string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	instance, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	taskbar, _, _ := user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	d := &iconData{id: 1, flags: 7, callback: trayMessage, icon: printerIcon()}
	d.size = uint32(unsafe.Sizeof(*d))
	copy(d.tip[:], syscall.StringToUTF16("印桥 PrintBridge 1.2 · 单击打开，右键管理"))
	defer user.NewProc("DestroyIcon").Call(d.icon)
	add := func() {
		// Explorer may not yet be ready when the user signs in.
		ok, _, _ := notify.Call(nimAdd, uintptr(unsafe.Pointer(d)))
		if ok == 0 {
			user.NewProc("SetTimer").Call(d.window, 1, 5000, 0)
		} else {
			user.NewProc("KillTimer").Call(d.window, 1)
		}
	}
	proc := syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch {
		case msg == trayMessage:
			switch lp {
			case leftUp:
				go openBrowser(url)
			case rightUp:
				trayMenu(hwnd, url)
			}
		case (taskbar != 0 && msg == taskbar) || (msg == wmTimer && wp == 1):
			add()
		case msg == wmDestroy:
			notify.Call(nimDelete, uintptr(unsafe.Pointer(d)))
			user.NewProc("PostQuitMessage").Call(0)
		default:
			v, _, _ := defaultProc.Call(hwnd, msg, wp, lp)
			return v
		}
		return 0
	})
	class := windowClass{instance: instance, proc: proc, name: wide("PrintBridgeTray")}
	atom, _, err := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		startupError(err)
		return
	}
	defer user.NewProc("UnregisterClassW").Call(atom, instance)
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, atom, 0, 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		startupError(err)
		return
	}
	d.window = hwnd
	add()
	stop := context.AfterFunc(ctx, func() { post.Call(hwnd, wmClose, 0, 0) })
	defer stop()
	get, dispatch := user.NewProc("GetMessageW"), user.NewProc("DispatchMessageW")
	var m message
	for {
		r, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}
