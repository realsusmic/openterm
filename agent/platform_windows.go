//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Native GDI controls keep the reporter independent of OpenGL and the Rust UI.
var crashUser = windows.NewLazySystemDLL("user32.dll")
var crashGDI = windows.NewLazySystemDLL("gdi32.dll")

func cu(name string, args ...uintptr) uintptr {
	v, _, _ := crashUser.NewProc(name).Call(args...)
	return v
}
func cg(name string, args ...uintptr) uintptr {
	v, _, _ := crashGDI.NewProc(name).Call(args...)
	return v
}
func cw(s string) *uint16 {
	v, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return v
}

type crashRect struct{ left, top, right, bottom int32 }
type crashPoint struct{ x, y int32 }
type crashTextMetrics struct {
	height, ascent, descent, internalLeading, externalLeading  int32
	averageWidth, maxWidth, weight, overhang, aspectX, aspectY int32
	first, last, defaultChar, breakChar                        uint16
	italic, underlined, struckOut, pitch, charset              byte
}

func crashRoundFill(dc uintptr, r crashRect, color uint32, radius int32) {
	brush := cg("CreateSolidBrush", crashRGB(color))
	oldBrush := cg("SelectObject", dc, brush)
	oldPen := cg("SelectObject", dc, cg("GetStockObject", 8)) // NULL_PEN
	cg("RoundRect", dc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom), uintptr(radius*2), uintptr(radius*2))
	cg("SelectObject", dc, oldPen)
	cg("SelectObject", dc, oldBrush)
	cg("DeleteObject", brush)
}

type crashMessage struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	point          crashPoint
	private        uint32
}
type crashPaint struct {
	dc              uintptr
	erase           int32
	rect            crashRect
	restore, update int32
	reserved        [32]byte
}
type crashClass struct {
	size, style                        uint32
	callback                           uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

func crashRGB(c uint32) uintptr { return uintptr((c>>16)&255 | c&0xff00 | (c&255)<<16) }

func showCrashWindow(path, report string, p crashPalette) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	aware := crashUser.NewProc("SetProcessDpiAwarenessContext")
	if aware.Find() == nil {
		aware.Call(^uintptr(3))
	} // per-monitor DPI awareness v2
	// Private in-memory registration: no font installation or temporary files.
	var registrations []uintptr
	for _, data := range [][]byte{crashInter, crashInterMedium, crashMono} {
		var count uint32
		h := cg("AddFontMemResourceEx", uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, uintptr(unsafe.Pointer(&count)))
		if h == 0 {
			return fmt.Errorf("load OpenTerm crash font")
		}
		registrations = append(registrations, h)
	}
	defer func() {
		for _, h := range registrations {
			cg("RemoveFontMemResourceEx", h)
		}
	}()
	dpi := uintptr(96)
	proc := crashUser.NewProc("GetDpiForSystem")
	if proc.Find() == nil {
		dpi, _, _ = proc.Call()
	}
	scale := func(n int32) int32 { return n * int32(dpi) / 96 }
	w, h := scale(560), scale(350)
	font := func(size, weight int32, name string) uintptr {
		return cg("CreateFontW", uintptr(-scale(size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(cw(name))))
	}
	body, heading, mono := font(13, 400, "Inter"), font(16, 500, "Inter"), font(11, 400, "JetBrains Mono")
	defer cg("DeleteObject", body)
	defer cg("DeleteObject", heading)
	defer cg("DeleteObject", mono)
	brush := cg("CreateSolidBrush", crashRGB(p.bg))
	defer cg("DeleteObject", brush)
	var hwnd, edit uintptr
	buttons := []struct {
		label string
		rect  crashRect
	}{{"Copy report", crashRect{17, 286, 116, 314}}, {"Open log", crashRect{124, 286, 204, 314}}, {"Report issue", crashRect{212, 286, 313, 314}}, {"Close", crashRect{321, 286, 384, 314}}, {"×", crashRect{516, 12, 543, 37}}}
	for i := range buttons {
		r := &buttons[i].rect
		r.left = scale(r.left)
		r.right = scale(r.right)
		r.top = scale(r.top)
		r.bottom = scale(r.bottom)
	}
	hover := -1
	pressed := -1
	status := ""
	drawText := func(dc uintptr, s string, r crashRect, color uint32, f uintptr, flags uintptr) {
		old := cg("SelectObject", dc, f)
		cg("SetTextColor", dc, crashRGB(color))
		cg("SetBkMode", dc, 1)
		cu("DrawTextW", dc, uintptr(unsafe.Pointer(cw(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
		cg("SelectObject", dc, old)
	}
	box := func(x, y, x2, y2 int32) crashRect { return crashRect{scale(x), scale(y), scale(x2), scale(y2)} }
	track := box(531, 84, 543, 225)
	lineHeight := scale(14)
	// Keep the standard selectable text control, but draw its scrollbar ourselves.
	// Windows does not honor custom colors on an EDIT's non-client scrollbar.
	scrollGeometry := func() (thumb crashRect, top, maxTop, page int32) {
		if edit == 0 {
			return
		}
		var format crashRect
		cu("SendMessageW", edit, 0x00b2, 0, uintptr(unsafe.Pointer(&format))) // EM_GETRECT
		page = (format.bottom - format.top) / lineHeight
		if page < 1 {
			page = 1
		}
		lines := int32(cu("SendMessageW", edit, 0x00ba, 0, 0))
		top = int32(cu("SendMessageW", edit, 0x00ce, 0, 0))
		maxTop = lines - page
		if maxTop <= 0 {
			maxTop = 0
			return
		}
		height := track.bottom - track.top
		thumbHeight := height * page / lines
		if thumbHeight < scale(18) {
			thumbHeight = scale(18)
		}
		if thumbHeight > height {
			thumbHeight = height
		}
		if top > maxTop {
			top = maxTop
		}
		y := track.top + (height-thumbHeight)*top/maxTop
		thumb = crashRect{track.left + scale(3), y, track.right - scale(3), y + thumbHeight}
		return
	}
	scrollTo := func(target int32) {
		_, top, maxTop, _ := scrollGeometry()
		if target < 0 {
			target = 0
		}
		if target > maxTop {
			target = maxTop
		}
		cu("SendMessageW", edit, 0x00b6, 0, uintptr(target-top)) // EM_LINESCROLL
		cu("InvalidateRect", hwnd, uintptr(unsafe.Pointer(&track)), 0)
	}
	draggingScroll := false
	var dragOffset int32
	open := func(target string) {
		result, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW").Call(hwnd, uintptr(unsafe.Pointer(cw("open"))), uintptr(unsafe.Pointer(cw(target))), 0, 0, 1)
		if result <= 32 {
			status = "Could not open viewer"
		}
	}
	copyReport := func() {
		if cu("OpenClipboard", hwnd) == 0 {
			status = "Clipboard unavailable"
			return
		}
		defer cu("CloseClipboard")
		u, _ := windows.UTF16FromString(strings.ReplaceAll(report, "\x00", ""))
		k := windows.NewLazySystemDLL("kernel32.dll")
		mem, _, _ := k.NewProc("GlobalAlloc").Call(2, uintptr(len(u)*2))
		if mem == 0 {
			return
		}
		ptr, _, _ := k.NewProc("GlobalLock").Call(mem)
		if ptr == 0 {
			k.NewProc("GlobalFree").Call(mem)
			return
		}
		k.NewProc("RtlMoveMemory").Call(ptr, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
		runtime.KeepAlive(u)
		k.NewProc("GlobalUnlock").Call(mem)
		cu("EmptyClipboard")
		if cu("SetClipboardData", 13, mem) == 0 {
			k.NewProc("GlobalFree").Call(mem)
			status = "Could not copy report"
		} else {
			status = "Report copied"
		}
	}
	callback := syscall.NewCallback(func(window uintptr, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case 0x000f:
			var ps crashPaint
			dc := cu("BeginPaint", window, uintptr(unsafe.Pointer(&ps)))
			r := crashRect{0, 0, w, h}
			cu("FillRect", dc, uintptr(unsafe.Pointer(&r)), brush)
			pen := cg("CreatePen", 0, 1, crashRGB(p.border))
			oldPen := cg("SelectObject", dc, pen)
			oldBrush := cg("SelectObject", dc, cg("GetStockObject", 5))
			cg("RoundRect", dc, 1, 1, uintptr(w-1), uintptr(h-1), uintptr(scale(20)), uintptr(scale(20)))
			cg("SelectObject", dc, oldPen)
			cg("SelectObject", dc, oldBrush)
			cg("DeleteObject", pen)
			drawText(dc, "OpenTerm closed unexpectedly", box(17, 16, 514, 40), p.red, heading, 0x24)
			drawText(dc, "A crash log was saved. You can review it before reporting the issue.", box(17, 45, 543, 75), p.muted, body, 0x10)
			drawText(dc, "Saved log:", box(17, 237, 543, 253), p.muted, body, 0x20)
			drawText(dc, path, box(17, 258, 543, 278), p.fg, mono, 0x8020)
			for i, b := range buttons {
				col := p.button
				if hover == i {
					col = p.hover
				}
				crashRoundFill(dc, b.rect, col, scale(5))
				drawText(dc, b.label, b.rect, p.fg, body, 0x25)
			}
			if thumb, _, maxTop, _ := scrollGeometry(); maxTop > 0 {
				crashRoundFill(dc, thumb, 0xffffff, scale(3))
			}
			drawText(dc, status, box(17, 321, 543, 340), p.muted, body, 0x8020)
			cu("EndPaint", window, uintptr(unsafe.Pointer(&ps)))
			return 0
		case 0x0133, 0x0138:
			cg("SetTextColor", wp, crashRGB(p.fg))
			cg("SetBkColor", wp, crashRGB(p.bg))
			return brush
		case 0x0200, 0x0201, 0x0202:
			x, y := int32(int16(lp)), int32(int16(lp>>16))
			if draggingScroll {
				thumb, _, maxTop, _ := scrollGeometry()
				travel := track.bottom - track.top - (thumb.bottom - thumb.top)
				if travel > 0 {
					scrollTo((y - dragOffset - track.top) * maxTop / travel)
				}
				if msg == 0x0202 {
					draggingScroll = false
					cu("ReleaseCapture")
				}
				return 0
			}
			if msg == 0x0201 && x >= track.left && x < track.right && y >= track.top && y < track.bottom {
				thumb, top, maxTop, page := scrollGeometry()
				if maxTop > 0 {
					if y >= thumb.top && y < thumb.bottom {
						draggingScroll = true
						dragOffset = y - thumb.top
						cu("SetCapture", window)
					} else if y < thumb.top {
						scrollTo(top - page)
					} else {
						scrollTo(top + page)
					}
				}
				return 0
			}
			next := -1
			for i, b := range buttons {
				r := b.rect
				if x >= r.left && x < r.right && y >= r.top && y < r.bottom {
					next = i
					break
				}
			}
			if next != hover {
				hover = next
				cu("InvalidateRect", window, 0, 0)
			}
			if msg == 0x0201 {
				pressed = next
				if next >= 0 {
					cu("SetCapture", window)
				} else if y < scale(42) {
					cu("SendMessageW", window, 0x00a1, 2, 0)
				}
			}
			if msg == 0x0202 {
				cu("ReleaseCapture")
				if next >= 0 && next == pressed {
					switch next {
					case 0:
						copyReport()
					case 1:
						open(path)
					case 2:
						open("https://github.com/realsusmic/openterm/issues/new")
					case 3, 4:
						cu("DestroyWindow", window)
					}
					cu("InvalidateRect", window, 0, 0)
				}
				pressed = -1
			}
			return 0
		case 0x020a: // Wheel over the track follows the text control's wheel settings.
			return cu("SendMessageW", edit, uintptr(msg), wp, lp)
		case 0x0215:
			draggingScroll = false // WM_CAPTURECHANGED
		case 0x0010:
			cu("DestroyWindow", window)
			return 0
		case 0x0002:
			cu("PostQuitMessage", 0)
			return 0
		}
		return cu("DefWindowProcW", window, uintptr(msg), wp, lp)
	})
	instance, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	name := cw("OpenTermGoCrashNotification")
	class := crashClass{callback: callback, instance: instance, cursor: cu("LoadCursorW", 0, 32512), name: name}
	class.size = uint32(unsafe.Sizeof(class))
	if cu("RegisterClassExW", uintptr(unsafe.Pointer(&class))) == 0 {
		return fmt.Errorf("register crash window")
	}
	defer cu("UnregisterClassW", uintptr(unsafe.Pointer(name)), instance)
	var work crashRect
	cu("SystemParametersInfoW", 0x30, 0, uintptr(unsafe.Pointer(&work)), 0)
	x, y := work.right-w-scale(20), work.bottom-h-scale(20)
	if x < work.left {
		x = work.left
	}
	if y < work.top {
		y = work.top
	}
	hwnd = cu("CreateWindowExW", 0x88, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(cw("OpenTerm closed unexpectedly"))), 0x80000000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("create crash window")
	}
	region := cg("CreateRoundRectRgn", 0, 0, uintptr(w+1), uintptr(h+1), uintptr(scale(20)), uintptr(scale(20)))
	if cu("SetWindowRgn", hwnd, region, 1) == 0 {
		cg("DeleteObject", region)
	}
	r := box(17, 84, 527, 225)
	edit = cu("CreateWindowExW", 0, uintptr(unsafe.Pointer(cw("EDIT"))), uintptr(unsafe.Pointer(cw(strings.ReplaceAll(report, "\n", "\r\n")))), 0x50000844, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), hwnd, 0, instance, 0)
	if edit == 0 {
		cu("DestroyWindow", hwnd)
		return fmt.Errorf("create scrollable crash report")
	}
	cu("SendMessageW", edit, 0x30, mono, 1)
	cu("SendMessageW", edit, 0x00c5, 256*1024, 0)
	dc := cu("GetDC", edit)
	oldFont := cg("SelectObject", dc, mono)
	var metrics crashTextMetrics
	if cg("GetTextMetricsW", dc, uintptr(unsafe.Pointer(&metrics))) != 0 && metrics.height > 0 {
		lineHeight = metrics.height
	}
	cg("SelectObject", dc, oldFont)
	cu("ReleaseDC", edit, dc)
	var oldEditProc uintptr
	editProc := syscall.NewCallback(func(control uintptr, msg uint32, wp, lp uintptr) uintptr {
		result := cu("CallWindowProcW", oldEditProc, control, uintptr(msg), wp, lp)
		switch msg {
		case 0x020a, 0x0100, 0x0101, 0x0102, 0x0200, 0x0202, 0x0113, 0x00b6, 0x00b7, 0x00b1, 0x000c:
			cu("InvalidateRect", hwnd, uintptr(unsafe.Pointer(&track)), 0)
		}
		return result
	})
	oldEditProc = cu("SetWindowLongPtrW", edit, ^uintptr(3), editProc)
	if oldEditProc == 0 {
		cu("DestroyWindow", hwnd)
		return fmt.Errorf("style crash report scrollbar")
	}
	cu("ShowWindow", hwnd, 5)
	cu("UpdateWindow", hwnd)
	var message crashMessage
	for {
		result := int32(cu("GetMessageW", uintptr(unsafe.Pointer(&message)), 0, 0, 0))
		if result < 0 {
			return fmt.Errorf("crash window message loop")
		}
		if result == 0 {
			break
		}
		cu("TranslateMessage", uintptr(unsafe.Pointer(&message)))
		cu("DispatchMessageW", uintptr(unsafe.Pointer(&message)))
	}
	runtime.KeepAlive(callback)
	runtime.KeepAlive(editProc)
	return nil
}

const (
	semFailCriticalErrors = 0x0001
	semNoGpFaultErrorBox  = 0x0002
	semNoOpenFileErrorBox = 0x8000
	werNoHeap             = 0x0001
)

func disableCrashDumps() error {
	windows.SetErrorMode(semFailCriticalErrors | semNoGpFaultErrorBox | semNoOpenFileErrorBox)
	// Keep heap pages (where framed credentials live) out of Windows Error
	// Reporting data when the host exports this optional WER API. Some Windows
	// editions omit the export; crash hardening must never prevent agent startup.
	wer := windows.NewLazySystemDLL("wer.dll").NewProc("WerSetFlags")
	if err := wer.Find(); err != nil {
		return nil
	}
	result, _, _ := wer.Call(werNoHeap)
	if int32(result) < 0 {
		return nil
	}
	return nil
}

func prepareCrashCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func emergencyCrashNotification(message string) {
	title, _ := windows.UTF16PtrFromString("OpenTerm closed unexpectedly")
	text, _ := windows.UTF16PtrFromString(message)
	// A renderer-independent fallback when OpenGL or window initialization failed.
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(
		0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10|0x10000)
}

func preserveDownloadTime(file *os.File, modified time.Time) {
	ft := windows.NsecToFiletime(modified.UnixNano())
	_ = windows.SetFileTime(windows.Handle(file.Fd()), nil, &ft, &ft)
}
