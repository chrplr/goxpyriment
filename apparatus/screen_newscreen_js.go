// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build js

package apparatus

import (
	"fmt"

	"github.com/Zyko0/go-sdl3/sdl"
)

// ListDisplays returns an empty slice on WASM — display enumeration is not
// available in the browser context.
func ListDisplays() ([]DisplayInfo, error) {
	return nil, nil
}

// FullscreenPolicy exists on WASM so callers compile unchanged, but the browser
// gives no control over presentation mode: the canvas is what it is.
type FullscreenPolicy int

const (
	FullscreenAuto FullscreenPolicy = iota
	FullscreenExclusive
	FullscreenDesktop
)

func (p FullscreenPolicy) String() string { return "n/a (browser)" }

// SetFullscreenPolicy is a no-op on WASM.
func SetFullscreenPolicy(FullscreenPolicy) {}

// SetFullscreenResolution is a no-op on WASM: the page cannot set a display
// mode.
func SetFullscreenResolution(w, h int) {}

// FullscreenResolution always reports (0, 0) on WASM.
func FullscreenResolution() (w, h int) { return 0, 0 }

// FullscreenPolicyInEffect always reports FullscreenAuto on WASM: there is no
// exclusive/desktop distinction to report.
func FullscreenPolicyInEffect() FullscreenPolicy { return FullscreenAuto }

// NewScreen creates an SDL window and renderer for the WASM/browser target.
//
// fullscreen and displayIndex are ignored in WASM. The drawing space is the
// requested width×height (1024×768 when they are 0).
//
// On a desktop browser the canvas has exactly that size. On a phone or tablet
// (or with SetTouchMode(TouchOn)) the canvas instead fills the stimulus region
// of the viewport at the device's full pixel density, and the drawing space is
// letterboxed into it with SetLogicalSize, so drawing code written for
// 1024×768 runs unchanged. The rest of the viewport holds the response pad
// (see ShowResponsePad).
func NewScreen(title string, width, height int, bgColor sdl.Color, fullscreen bool, displayIndex int) (*Screen, error) {
	if width == 0 {
		width = 1024
	}
	if height == 0 {
		height = 768
	}

	winW, winH := width, height
	var flags sdl.WindowFlags
	cssW, cssH, fit := browserLayout(width, height)
	if fit {
		winW, winH = cssW, cssH
		flags |= sdl.WINDOW_HIGH_PIXEL_DENSITY
	}

	window, renderer, err := sdl.CreateWindowAndRenderer(title, winW, winH, flags)
	if err != nil {
		return nil, fmt.Errorf("apparatus.NewScreen: creating window and renderer: %w", err)
	}

	logW, logH, _ := window.Size()
	if logW <= 0 {
		logW = int32(winW)
	}
	if logH <= 0 {
		logH = int32(winH)
	}

	s := &Screen{
		Window:      window,
		Renderer:    renderer,
		BgColor:     bgColor,
		Width:       int(logW),
		Height:      int(logH),
		LogicalSize: &sdl.FPoint{X: float32(logW), Y: float32(logH)},
	}
	if fit {
		canvasPlaced(logW, logH)
		if err := s.SetLogicalSize(int32(width), int32(height)); err != nil {
			return nil, fmt.Errorf("apparatus.NewScreen: drawing space %dx%d: %w", width, height, err)
		}
	}

	return s, nil
}
