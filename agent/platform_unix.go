//go:build unix

package main

import (
	"fmt"
	"github.com/ebitengine/purego"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var unixCrashWindow = showGTKCrashWindow

func showCrashWindow(path, report string, p crashPalette) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return unixCrashWindow(path, report, p)
}

// Private, short-lived files let native font systems load the embedded faces.
// They are removed after the notification closes; no system fonts are changed.
func crashFontFiles() (string, error) {
	dir, err := os.MkdirTemp("", "openterm-crash-fonts-")
	if err != nil {
		return "", err
	}
	for name, data := range map[string][]byte{"Inter-Regular.ttf": crashInter, "Inter-Medium.ttf": crashInterMedium, "JetBrainsMono-Regular.ttf": crashMono} {
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}
func nativeFunc[T any](lib uintptr, name string) T {
	var f T
	purego.RegisterLibFunc(&f, lib, name)
	return f
}

func showGTKCrashWindow(path, report string, p crashPalette) (err error) {
	// Missing desktop libraries must not stop the SSH service or supervisor.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("native crash window: %v", r)
		}
	}()
	gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(gtk)
	if nativeFunc[func(uintptr, uintptr) bool](gtk, "gtk_init_check")(0, 0) == false {
		return fmt.Errorf("no graphical desktop")
	}
	dir, err := crashFontFiles()
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	fc, err := purego.Dlopen("libfontconfig.so.1", purego.RTLD_NOW)
	if err != nil {
		return err
	}
	defer purego.Dlclose(fc)
	config := nativeFunc[func() uintptr](fc, "FcConfigGetCurrent")()
	addFont := nativeFunc[func(uintptr, string) bool](fc, "FcConfigAppFontAddFile")
	for _, name := range []string{"Inter-Regular.ttf", "Inter-Medium.ttf", "JetBrainsMono-Regular.ttf"} {
		if !addFont(config, filepath.Join(dir, name)) {
			return fmt.Errorf("load OpenTerm font %s", name)
		}
	}
	nativeFunc[func(uintptr) bool](fc, "FcConfigBuildFonts")(config)
	win := nativeFunc[func(int32) uintptr](gtk, "gtk_window_new")(0)
	nativeFunc[func(uintptr, string)](gtk, "gtk_window_set_title")(win, "OpenTerm closed unexpectedly")
	nativeFunc[func(uintptr, int32, int32)](gtk, "gtk_window_set_default_size")(win, 560, 350)
	nativeFunc[func(uintptr, bool)](gtk, "gtk_window_set_decorated")(win, false)
	nativeFunc[func(uintptr, bool)](gtk, "gtk_window_set_keep_above")(win, true)
	boxNew := nativeFunc[func(int32, int32) uintptr](gtk, "gtk_box_new")
	pack := nativeFunc[func(uintptr, uintptr, bool, bool, uint32)](gtk, "gtk_box_pack_start")
	add := nativeFunc[func(uintptr, uintptr)](gtk, "gtk_container_add")
	label := nativeFunc[func(string) uintptr](gtk, "gtk_label_new")
	name := nativeFunc[func(uintptr, string)](gtk, "gtk_widget_set_name")
	align := nativeFunc[func(uintptr, float32)](gtk, "gtk_label_set_xalign")
	root := boxNew(1, 8)
	name(root, "card")
	add(win, root)
	nativeFunc[func(uintptr, uint32)](gtk, "gtk_container_set_border_width")(root, 16)
	row := boxNew(0, 8)
	pack(root, row, false, false, 0)
	title := label("OpenTerm closed unexpectedly")
	name(title, "heading")
	align(title, 0)
	pack(row, title, true, true, 0)
	connect := nativeFunc[func(uintptr, string, uintptr, uintptr, uintptr, uint32) uint64](gtk, "g_signal_connect_data")
	button := nativeFunc[func(string) uintptr](gtk, "gtk_button_new_with_label")
	destroy := nativeFunc[func(uintptr)](gtk, "gtk_widget_destroy")
	close := button("×")
	pack(row, close, false, false, 0)
	connect(close, "clicked", purego.NewCallback(func(uintptr, uintptr) { destroy(win) }), 0, 0, 0)
	text := label("A crash log was saved. You can review it before reporting the issue.")
	align(text, 0)
	nativeFunc[func(uintptr, bool)](gtk, "gtk_label_set_line_wrap")(text, true)
	pack(root, text, false, false, 0)
	scroll := nativeFunc[func(uintptr, uintptr) uintptr](gtk, "gtk_scrolled_window_new")(0, 0)
	pack(root, scroll, true, true, 0)
	view := nativeFunc[func() uintptr](gtk, "gtk_text_view_new")()
	name(view, "report")
	add(scroll, view)
	nativeFunc[func(uintptr, bool)](gtk, "gtk_text_view_set_editable")(view, false)
	nativeFunc[func(uintptr, int32)](gtk, "gtk_text_view_set_wrap_mode")(view, 3)
	buffer := nativeFunc[func(uintptr) uintptr](gtk, "gtk_text_view_get_buffer")(view)
	nativeFunc[func(uintptr, string, int32)](gtk, "gtk_text_buffer_set_text")(buffer, report, -1)
	saved := label("Saved log:")
	align(saved, 0)
	pack(root, saved, false, false, 0)
	entry := nativeFunc[func() uintptr](gtk, "gtk_entry_new")()
	name(entry, "path")
	nativeFunc[func(uintptr, string)](gtk, "gtk_entry_set_text")(entry, path)
	nativeFunc[func(uintptr, bool)](gtk, "gtk_editable_set_editable")(entry, false)
	pack(root, entry, false, false, 0)
	status := label("")
	align(status, 0)
	setStatus := nativeFunc[func(uintptr, string)](gtk, "gtk_label_set_text")
	row = boxNew(0, 8)
	pack(root, row, false, false, 0)
	for _, caption := range []string{"Copy report", "Open log", "Report issue", "Close"} {
		caption := caption
		b := button(caption)
		pack(row, b, false, false, 0)
		connect(b, "clicked", purego.NewCallback(func(uintptr, uintptr) {
			switch caption {
			case "Close":
				destroy(win)
			case "Copy report":
				clip := nativeFunc[func(uintptr) uintptr](gtk, "gtk_clipboard_get")(nativeFunc[func(string, bool) uintptr](gtk, "gdk_atom_intern")("CLIPBOARD", false))
				nativeFunc[func(uintptr, string, int32)](gtk, "gtk_clipboard_set_text")(clip, report, -1)
				nativeFunc[func(uintptr)](gtk, "gtk_clipboard_store")(clip)
				setStatus(status, "Report copied")
			default:
				target := path
				if caption == "Report issue" {
					target = "https://github.com/realsusmic/openterm/issues/new"
				}
				cmd := exec.Command("xdg-open", target)
				if e := cmd.Start(); e != nil {
					setStatus(status, e.Error())
				} else {
					go cmd.Wait()
				}
			}
		}), 0, 0, 0)
	}
	pack(root, status, false, false, 0)
	css := fmt.Sprintf(`* { font-family: Inter; font-size: 12.5px; color: #%06x; } window, #card, textview, textview text { background: #%06x; } #card { border: 1px solid #%06x; border-radius: 10px; } #heading { color: #%06x; font-weight: 500; font-size: 16px; } #report, #report text, #path { font-family: "JetBrains Mono"; font-size: 11px; } button { background: #%06x; border: 1px solid #%06x; border-radius: 5px; padding: 4px 8px; } button:hover { background: #%06x; }`, p.fg, p.bg, p.border, p.red, p.button, p.border, p.hover)
	css += fmt.Sprintf(` scrollbar, scrollbar trough { background: #%06x; border: none; } scrollbar slider { background: #ffffff; border: none; border-radius: 3px; min-width: 6px; min-height: 18px; }`, p.bg)
	provider := nativeFunc[func() uintptr](gtk, "gtk_css_provider_new")()
	nativeFunc[func(uintptr, string, int64, uintptr) bool](gtk, "gtk_css_provider_load_from_data")(provider, css, -1, 0)
	screen := nativeFunc[func() uintptr](gtk, "gdk_screen_get_default")()
	nativeFunc[func(uintptr, uintptr, uint32)](gtk, "gtk_style_context_add_provider_for_screen")(screen, provider, 800)
	connect(win, "destroy", purego.NewCallback(func(uintptr, uintptr) { nativeFunc[func()](gtk, "gtk_main_quit")() }), 0, 0, 0)
	nativeFunc[func(uintptr)](gtk, "gtk_widget_show_all")(win)
	nativeFunc[func()](gtk, "gtk_main")()
	return nil
}

func disableCrashDumps() error {
	return unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{Cur: 0, Max: 0})
}

func prepareCrashCommand(cmd *exec.Cmd) {
	// Terminating the UI's process group must leave its parent monitor alive.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func emergencyCrashNotification(message string) { unixCrashNotification(message) }

func preserveDownloadTime(file *os.File, modified time.Time) {
	tv := unix.NsecToTimeval(modified.UnixNano())
	_ = unix.Futimes(int(file.Fd()), []unix.Timeval{tv, tv})
}
