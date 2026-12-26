//go:build windows

// Windows-specific process termination checks.
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestGoCrashWindowUsesEmbeddedFontsAndRealReport(t *testing.T) {
	if testing.Short() {
		t.Skip("native desktop integration")
	}
	report := "OpenTerm crash report\nVersion: test\nExit code: 23\n"
	path := filepath.Join(t.TempDir(), "crash.log")
	if err := os.WriteFile(path, []byte(report), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- showCrashWindow(path, report, crashColors("")) }()
	deadline := time.Now().Add(10 * time.Second)
	var hwnd uintptr
	for time.Now().Before(deadline) {
		hwnd = cu("FindWindowW", uintptr(unsafe.Pointer(cw("OpenTermGoCrashNotification"))), 0)
		if hwnd != 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("window failed: %v", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if hwnd == 0 {
		t.Fatal("Go crash window did not open")
	}
	defer cu("PostMessageW", hwnd, 0x0010, 0, 0)
	var pid uint32
	cu("GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		t.Fatal("window belongs to another process")
	}
	var edit uintptr
	for time.Now().Before(deadline) {
		edit = cu("FindWindowExW", hwnd, 0, uintptr(unsafe.Pointer(cw("EDIT"))), 0)
		if edit != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if edit == 0 {
		t.Fatal("missing report viewer")
	}
	var text [256]uint16
	cu("SendMessageW", edit, 0x000d, uintptr(len(text)), uintptr(unsafe.Pointer(&text[0])))
	if windows.UTF16ToString(text[:]) != "OpenTerm crash report\r\nVersion: test\r\nExit code: 23\r\n" {
		t.Fatalf("report viewer contents: %q", windows.UTF16ToString(text[:]))
	}
	dc := cu("GetDC", edit)
	font := cu("SendMessageW", edit, 0x0031, 0, 0)
	old := cg("SelectObject", dc, font)
	var face [128]uint16
	cg("GetTextFaceW", dc, uintptr(len(face)), uintptr(unsafe.Pointer(&face[0])))
	cg("SelectObject", dc, old)
	cu("ReleaseDC", edit, dc)
	if windows.UTF16ToString(face[:]) != "JetBrains Mono" {
		t.Fatalf("font fallback: %q", windows.UTF16ToString(face[:]))
	}
	// Exercise scrolling through the same selectable text control after removing
	// Windows' bright non-client scrollbar. No additional test files or fixtures.
	if cu("GetWindowLongPtrW", edit, ^uintptr(15))&0x00200000 != 0 {
		t.Fatal("system scrollbar is still visible")
	}
	longReport := strings.Repeat("OpenTerm diagnostic line\r\n", 200)
	cu("SendMessageW", edit, 0x000c, 0, uintptr(unsafe.Pointer(cw(longReport))))
	dpi := cu("GetDpiForWindow", hwnd)
	if dpi == 0 {
		dpi = 96
	}
	point := func(x, y int32) uintptr { return uintptr(uint32(x*int32(dpi)/96)&0xffff | uint32(y*int32(dpi)/96)<<16) }
	// Page down by clicking the track below the initial thumb.
	cu("SendMessageW", hwnd, 0x0201, 1, point(536, 200))
	if cu("SendMessageW", edit, 0x00ce, 0, 0) == 0 {
		t.Fatal("scrollbar track did not scroll report")
	}
	cu("SendMessageW", edit, 0x00b6, 0, ^uintptr(999)) // return to top
	// Drag the thumb down and back to the start.
	cu("SendMessageW", hwnd, 0x0201, 1, point(536, 87))
	cu("SendMessageW", hwnd, 0x0200, 1, point(536, 195))
	if cu("SendMessageW", edit, 0x00ce, 0, 0) == 0 {
		t.Fatal("scrollbar thumb did not drag")
	}
	cu("SendMessageW", hwnd, 0x0202, 0, point(536, 87))
	if cu("SendMessageW", edit, 0x00ce, 0, 0) != 0 {
		t.Fatal("scrollbar thumb did not return to top")
	}
	cu("PostMessageW", hwnd, 0x0010, 0, 0)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Go crash window failed to close")
	}
}

func TestForcedWindowsZeroExitIsNotCleanShutdown(t *testing.T) {
	app, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(t.TempDir(), "child-pid")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, app)
	cmd.Env = append(os.Environ(), "OTM_CRASH_TEST_FIXTURE=hold", "OTM_CRASH_TEST_READY="+ready)
	done := make(chan supervisedExit, 1)
	go func() { done <- watchCommand(cmd) }()
	var pid int
	for ctx.Err() == nil {
		data, err := os.ReadFile(ready)
		if err == nil {
			pid, _ = strconv.Atoi(string(data))
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("child did not start")
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	err = windows.TerminateProcess(handle, 0)
	_ = windows.CloseHandle(handle)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result.exitCode != 0 {
			t.Fatalf("expected actual zero exit, got %+v", result)
		}
		confirmShutdown(&result, filepath.Join(t.TempDir(), "absent-clean-marker"))
		if !result.failed {
			t.Fatal("forced zero exit was incorrectly treated as clean shutdown")
		}
	case <-ctx.Done():
		t.Fatal("monitor failed to detect termination")
	}
}
