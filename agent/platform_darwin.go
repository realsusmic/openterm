//go:build darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ebitengine/purego"
	
	"github.com/ebitengine/purego/objc"
)

func init() {
	// AppKit must run on the process's original thread.
	runtime.LockOSThread()
	unixCrashWindow = showCocoaCrashWindow
}

type cocoaPoint struct{ X, Y float64 }
type cocoaSize struct{ W, H float64 }
type cocoaRect struct {
	Origin cocoaPoint
	Size   cocoaSize
}

func showCocoaCrashWindow(path, report string, p crashPalette) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("native crash window: %v", r)
		}
	}()
	kit, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(kit)
	ct, err := purego.Dlopen("/System/Library/Frameworks/CoreText.framework/CoreText", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	defer purego.Dlclose(ct)
	sel := objc.RegisterName
	str := func(s string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), s)
	}
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(sel("new"))
	defer pool.Send(sel("drain"))
	dir, err := crashFontFiles()
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	register := nativeFunc[func(uintptr, uint32, uintptr) bool](ct, "CTFontManagerRegisterFontsForURL")
	for _, name := range []string{"Inter-Regular.ttf", "Inter-Medium.ttf", "JetBrainsMono-Regular.ttf"} {
		url := objc.ID(objc.GetClass("NSURL")).Send(sel("fileURLWithPath:"), str(filepath.Join(dir, name)))
		if !register(uintptr(url), 1, 0) {
			return fmt.Errorf("load OpenTerm font %s", name)
		}
	}
	font := func(name string, size float64) objc.ID {
		return objc.ID(objc.GetClass("NSFont")).Send(sel("fontWithName:size:"), str(name), size)
	}
	body, heading, mono := font("Inter-Regular", 12.5), font("Inter-Medium", 16), font("JetBrainsMono-Regular", 11)
	if body == 0 || heading == 0 || mono == 0 {
		return fmt.Errorf("OpenTerm fonts unavailable")
	}
	color := func(c uint32) objc.ID {
		return objc.ID(objc.GetClass("NSColor")).Send(sel("colorWithSRGBRed:green:blue:alpha:"), float64(c>>16&255)/255, float64(c>>8&255)/255, float64(c&255)/255, float64(1))
	}
	app := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	app.Send(sel("setActivationPolicy:"), int64(1))
	r := func(x, y, w, h float64) cocoaRect { return cocoaRect{cocoaPoint{x, y}, cocoaSize{w, h}} }
	win := objc.ID(objc.GetClass("NSWindow")).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"), r(0, 0, 560, 350), uint64(0), uint64(2), false)
	if win == 0 {
		return fmt.Errorf("create crash window")
	}
	win.Send(sel("setReleasedWhenClosed:"), false)
	defer win.Send(sel("release"))
	win.Send(sel("setTitle:"), str("OpenTerm closed unexpectedly"))
	win.Send(sel("setLevel:"), int64(3))
	win.Send(sel("setMovableByWindowBackground:"), true)
	win.Send(sel("setOpaque:"), false)
	win.Send(sel("setBackgroundColor:"), objc.ID(objc.GetClass("NSColor")).Send(sel("clearColor")))
	appearance := "NSAppearanceNameDarkAqua"
	if p.bg == 0xf0f2f5 {
		appearance = "NSAppearanceNameAqua"
	}
	win.Send(sel("setAppearance:"), objc.ID(objc.GetClass("NSAppearance")).Send(sel("appearanceNamed:"), str(appearance)))
	view := win.Send(sel("contentView"))
	view.Send(sel("setWantsLayer:"), true)
	layer := view.Send(sel("layer"))
	layer.Send(sel("setBackgroundColor:"), color(p.bg).Send(sel("CGColor")))
	layer.Send(sel("setCornerRadius:"), float64(10))
	layer.Send(sel("setMasksToBounds:"), true)
	layer.Send(sel("setBorderWidth:"), float64(1))
	layer.Send(sel("setBorderColor:"), color(p.border).Send(sel("CGColor")))
	add := func(v objc.ID) { view.Send(sel("addSubview:"), v) }
	label := func(text string, rect cocoaRect, f objc.ID, c uint32) objc.ID {
		v := objc.ID(objc.GetClass("NSTextField")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		v.Send(sel("setStringValue:"), str(text))
		v.Send(sel("setEditable:"), false)
		v.Send(sel("setBezeled:"), false)
		v.Send(sel("setDrawsBackground:"), false)
		v.Send(sel("setFont:"), f)
		v.Send(sel("setTextColor:"), color(c))
		add(v)
		v.Send(sel("release"))
		return v
	}
	label("OpenTerm closed unexpectedly", r(17, 310, 495, 24), heading, p.red)
	label("A crash log was saved. You can review it before reporting the issue.", r(17, 275, 526, 32), body, p.muted)
	scroll := objc.ID(objc.GetClass("NSScrollView")).Send(sel("alloc")).Send(sel("initWithFrame:"), r(17, 125, 526, 140))
	scroll.Send(sel("setHasVerticalScroller:"), true)
	scroll.Send(sel("setScrollerStyle:"), int64(1))     // transparent overlay track
	scroll.Send(sel("setScrollerKnobStyle:"), int64(2)) // white thumb
	scroll.Send(sel("setBackgroundColor:"), color(p.bg))
	text := objc.ID(objc.GetClass("NSTextView")).Send(sel("alloc")).Send(sel("initWithFrame:"), r(0, 0, 510, 140))
	text.Send(sel("setString:"), str(report))
	text.Send(sel("setFont:"), mono)
	text.Send(sel("setTextColor:"), color(p.fg))
	text.Send(sel("setBackgroundColor:"), color(p.bg))
	text.Send(sel("setEditable:"), false)
	text.Send(sel("setVerticallyResizable:"), true)
	scroll.Send(sel("setDocumentView:"), text)
	add(scroll)
	text.Send(sel("release"))
	scroll.Send(sel("release"))
	label("Saved log:", r(17, 96, 526, 18), body, p.muted)
	pathLabel := label(path, r(17, 73, 526, 20), mono, p.fg)
	pathLabel.Send(sel("setSelectable:"), true)
	status := label("", r(17, 9, 526, 18), body, p.muted)
	open := func(target string) {
		var url objc.ID
		if target == path {
			url = objc.ID(objc.GetClass("NSURL")).Send(sel("fileURLWithPath:"), str(target))
		} else {
			url = objc.ID(objc.GetClass("NSURL")).Send(sel("URLWithString:"), str(target))
		}
		workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(sel("sharedWorkspace"))
		if !objc.Send[bool](workspace, sel("openURL:"), url) {
			status.Send(sel("setStringValue:"), str("Could not open viewer"))
		}
	}
	class, err := objc.RegisterClass("OpenTermCrashActions", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{Cmd: sel("perform:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
		switch objc.Send[int64](sender, sel("tag")) {
		case 0:
			pb := objc.ID(objc.GetClass("NSPasteboard")).Send(sel("generalPasteboard"))
			pb.Send(sel("clearContents"))
			pb.Send(sel("setString:forType:"), str(report), str("public.utf8-plain-text"))
			status.Send(sel("setStringValue:"), str("Report copied"))
		case 1:
			open(path)
		case 2:
			open("https://github.com/realsusmic/openterm/issues/new")
		default:
			win.Send(sel("orderOut:"), objc.ID(0))
			app.Send(sel("stop:"), objc.ID(0))
		}
	}}})
	if err != nil {
		return err
	}
	target := objc.ID(class).Send(sel("new"))
	defer target.Send(sel("release"))
	for i, item := range []struct {
		label string
		x, w  float64
	}{{"Copy report", 17, 100}, {"Open log", 125, 80}, {"Report issue", 213, 102}, {"Close", 323, 64}, {"×", 516, 28}} {
		y := float64(35)
		if i == 4 {
			y = 310
		}
		b := objc.ID(objc.GetClass("NSButton")).Send(sel("alloc")).Send(sel("initWithFrame:"), r(item.x, y, item.w, 28))
		b.Send(sel("setTitle:"), str(item.label))
		b.Send(sel("setFont:"), body)
		b.Send(sel("setBezelStyle:"), uint64(1))
		b.Send(sel("setBordered:"), false)
		b.Send(sel("setContentTintColor:"), color(p.fg))
		b.Send(sel("setWantsLayer:"), true)
		buttonLayer := b.Send(sel("layer"))
		buttonLayer.Send(sel("setBackgroundColor:"), color(p.button).Send(sel("CGColor")))
		buttonLayer.Send(sel("setCornerRadius:"), float64(5))
		b.Send(sel("setTag:"), int64(i))
		b.Send(sel("setTarget:"), target)
		b.Send(sel("setAction:"), sel("perform:"))
		add(b)
		b.Send(sel("release"))
	}
	screen := objc.ID(objc.GetClass("NSScreen")).Send(sel("mainScreen"))
	visible := objc.Send[cocoaRect](screen, sel("visibleFrame"))
	win.Send(sel("setFrameOrigin:"), cocoaPoint{visible.Origin.X + visible.Size.W - 580, visible.Origin.Y + 20})
	win.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
	app.Send(sel("activateIgnoringOtherApps:"), true)
	app.Send(sel("run"))
	return nil
}
