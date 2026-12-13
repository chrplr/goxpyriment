// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"fmt"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/chrplr/goxpyriment/apparatus"
)

// SetGamma installs a uniform inverse-gamma corrector on the experiment.
// Call once after Initialize(), before the trial loop.
// A gamma of 2.2 is typical for sRGB monitors.
//
// After calling SetGamma, pass all stimulus colors through CorrectColor so
// that linear luminance values are mapped to the physical digital values
// required by the monitor.
func (e *Experiment) SetGamma(gamma float64) {
	e.GammaCorrector = apparatus.NewGammaCorrectorUniform(gamma)
}

// CorrectColor applies the experiment's GammaCorrector (if set) to c and
// returns the corrected color. When GammaCorrector is nil (the default),
// c is returned unchanged, so callers can always call CorrectColor without
// first checking whether gamma correction is enabled.
func (e *Experiment) CorrectColor(c sdl.Color) sdl.Color {
	if e.GammaCorrector == nil {
		return c
	}
	return e.GammaCorrector.CorrectColor(c)
}

// ---------------------------------------------------------------------------
// Screen / rendering delegation
// ---------------------------------------------------------------------------

// SetVSync toggles vertical synchronization on the screen.
// 1 to enable, 0 to disable.
func (e *Experiment) SetVSync(vsync int) error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.SetVSync(vsync)
	})
}

// SetLogicalSize sets a device-independent resolution for the experiment.
func (e *Experiment) SetLogicalSize(width, height int32) error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.SetLogicalSize(width, height)
	})
}

// Flip presents the backbuffer to the display using the experiment's screen.
// When VSync is enabled, this will typically block until the next vertical retrace.
func (e *Experiment) Flip() error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.Flip()
	})
}

// HideCursor hides the mouse cursor. Initialize() already does this, so it is
// only needed to hide the cursor again after a ShowCursor call.
func (e *Experiment) HideCursor() error {
	if err := sdl.HideCursor(); err != nil {
		return fmt.Errorf("control.Experiment.HideCursor: %w", err)
	}
	e.CursorVisible = false
	return nil
}

// ShowCursor makes the mouse cursor visible. Call it after Initialize() in
// mouse-driven paradigms — Initialize() hides the cursor by default.
func (e *Experiment) ShowCursor() error {
	if err := sdl.ShowCursor(); err != nil {
		return fmt.Errorf("control.Experiment.ShowCursor: %w", err)
	}
	e.CursorVisible = true
	return nil
}
