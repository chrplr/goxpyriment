// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build js

package apparatus

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"syscall/js"

	"github.com/Zyko0/go-sdl3/sdl"
)

// mobileJS is the page-side half of phone support: canvas layout, the
// response pad, and the input-lag measurement. See mobile_js.js.
//
//go:embed mobile_js.js
var mobileJS string

// mobile is the browser layout chosen when the screen was created.
var mobile struct {
	g        js.Value // window.goxpy
	fit, pad bool
	warned   map[sdl.Keycode]bool
}

// goxpy installs the page-side script on first use and returns its object.
func goxpy() js.Value {
	if mobile.g.Truthy() {
		return mobile.g
	}
	js.Global().Get("Function").New(mobileJS).Invoke()
	mobile.g = js.Global().Get("goxpy")
	return mobile.g
}

// browserLayout decides how the canvas is laid out for a screen whose drawing
// space is width×height. On a touch device, or with the pad forced on, the
// canvas takes the stimulus region of the viewport and the function returns
// that region's size in CSS pixels; otherwise it returns fit == false and the
// canvas keeps the requested size, as on a desktop browser.
func browserLayout(width, height int) (cssW, cssH int, fit bool) {
	g := goxpy()
	touch := g.Call("touchDevice").Bool()
	touchState.Lock()
	mode := touchState.mode
	touchState.Unlock()
	pad := mode == TouchOn || (mode == TouchAuto && touch)
	if !pad && !touch {
		return 0, 0, false
	}
	g.Call("setup", map[string]any{"pad": pad, "aspect": float64(width) / float64(height)})
	var r struct{ W, H int }
	if err := json.Unmarshal([]byte(g.Call("region").String()), &r); err != nil || r.W < 16 || r.H < 16 {
		log.Printf("apparatus: viewport layout unavailable (%v, %dx%d); keeping a %dx%d canvas", err, r.W, r.H, width, height)
		return 0, 0, false
	}
	mobile.fit, mobile.pad = true, pad
	return r.W, r.H, true
}

// canvasPlaced tells the page the window's final size, so it can place the
// canvas and the pad around it.
func canvasPlaced(w, h int32) {
	if mobile.fit {
		goxpy().Call("canvasCreated", w, h)
	}
}

// ShowResponsePad shows one button for each key in keys (any key when nil) on
// the browser's response pad, if it is on. The keyboard's wait functions call
// it, so a keyboard experiment needs nothing more; call it directly from an
// event loop of your own that reads keys through PollEvents.
func ShowResponsePad(keys []sdl.Keycode) {
	if !mobile.pad {
		return
	}
	touchState.Lock()
	labels := touchState.labels
	touchState.Unlock()
	pk, skipped := padKeys(keys, labels)
	for _, k := range skipped {
		if mobile.warned == nil {
			mobile.warned = map[sdl.Keycode]bool{}
		}
		if !mobile.warned[k] {
			mobile.warned[k] = true
			log.Printf("apparatus: the response pad has no button for key %#x; it cannot be answered by touch", uint32(k))
		}
	}
	if pk == nil {
		pk = []padKey{}
	}
	b, err := json.Marshal(pk)
	if err != nil {
		log.Printf("apparatus: response pad: %v", err)
		return
	}
	goxpy().Call("setKeys", string(b))
}

// ResponsePadShown reports whether the browser shows the response pad.
func ResponsePadShown() bool { return mobile.pad }

// TouchDevice reports whether the browser's primary pointer is a finger.
func TouchDevice() bool { return goxpy().Call("touchDevice").Bool() }

// RemoveResponsePad takes the pad off the page at the end of a session.
func RemoveResponsePad() {
	if mobile.pad {
		goxpy().Call("remove")
		mobile.pad = false
	}
}

// BrowserLayoutInfo describes the page layout for the session's -info.txt:
// whether the session could be answered by touch, and how large the stimulus
// area was on the participant's screen.
func BrowserLayoutInfo() []string {
	var in struct {
		Touch, Pad, Fit bool
		Vw, Vh, Cw, Ch  int
		Dpr             float64
		Orientation, Ua string
	}
	if err := json.Unmarshal([]byte(goxpy().Call("info").String()), &in); err != nil {
		return []string{fmt.Sprintf("browser layout: unavailable (%v)", err)}
	}
	touchState.Lock()
	mode := touchState.mode
	touchState.Unlock()
	canvas := "requested size (not fitted to the viewport)"
	if in.Fit {
		canvas = fmt.Sprintf("%dx%d CSS px, fitted to the viewport", in.Cw, in.Ch)
	}
	return []string{
		fmt.Sprintf("browser input: touch device %s, response pad %s (-touchpad %s)", yesNo(in.Touch), onOff(in.Pad), mode),
		fmt.Sprintf("browser viewport: %dx%d CSS px at start, devicePixelRatio %g, %s; canvas %s",
			in.Vw, in.Vh, in.Dpr, in.Orientation, canvas),
		"browser user agent: " + in.Ua,
	}
}

// InputLagInfo summarises how long input events waited between the browser
// receiving them and SDL stamping them: every browser RT includes that wait.
func InputLagInfo() string {
	var l struct {
		N         int
		Mean, Max float64
	}
	if err := json.Unmarshal([]byte(goxpy().Call("lag").String()), &l); err != nil {
		return fmt.Sprintf("browser input lag: unavailable (%v)", err)
	}
	if l.N == 0 {
		return "browser input lag (JS handler - event.timeStamp): no trusted key or pointer events"
	}
	return fmt.Sprintf("browser input lag (JS handler - event.timeStamp): n=%d, mean %.2f ms, max %.2f ms; every RT includes it",
		l.N, l.Mean, l.Max)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
