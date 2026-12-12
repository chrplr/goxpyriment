// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"log"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/chrplr/goxpyriment/apparatus"
)

// Phones and tablets (browser build). See "Phones and tablets" in docs/WASM.md.
//
// A keyboard experiment needs nothing from this file: every key wait shows its
// keys on the response pad. These are for the cases it cannot guess.

// touchpadDefault is the default of the -touchpad flag.
var touchpadDefault = "auto"

// SetTouchpadDefault changes the default of the -touchpad flag (auto, on or
// off); the URL or command line still wins. Call it before
// NewExperimentFromFlags. A paradigm answered by tapping the stimulus itself
// sets "off", so that a phone gives the whole screen to the canvas; see
// examples/demo_touch.
func SetTouchpadDefault(mode string) {
	if _, err := apparatus.ParseTouchMode(mode); err != nil {
		log.Fatalf("SetTouchpadDefault: %v", err)
	}
	touchpadDefault = mode
}

// SetResponseKeys shows these keys on the browser's response pad. The
// keyboard's wait functions do this themselves; call it before an event loop
// of your own that reads keys through PollEvents or HandleEvents, which the
// pad cannot see into. No effect on the desktop, or when the pad is off.
func (e *Experiment) SetResponseKeys(keys ...Keycode) {
	if keys == nil {
		keys = []Keycode{} // nil would mean "any key"
	}
	apparatus.ShowResponsePad(keys)
}

// SetResponseLabels names the response pad's buttons by what they mean
// ({K_F: "odd", K_J: "even"}) instead of by their key. A label for K_SPACE
// also replaces "Continue" on the button shown when any key is accepted.
func (e *Experiment) SetResponseLabels(labels map[Keycode]string) {
	apparatus.SetResponseLabels(labels)
}

// TouchInput reports whether this session is answered on a touch screen
// through the response pad, so that instructions can say "tap" rather than
// "press". Always false on the desktop.
func (e *Experiment) TouchInput() bool {
	return apparatus.ResponsePadShown()
}

// fingerToWindow converts SDL's normalised finger position (0…1 across the
// window) into window coordinates, the space mouse events use.
func (e *Experiment) fingerToWindow(nx, ny float32) (float32, float32) {
	if e.Screen == nil || e.Screen.Window == nil {
		return nx, ny
	}
	w, h, err := e.Screen.Window.Size()
	if err != nil {
		return nx, ny
	}
	return nx * float32(w), ny * float32(h)
}

// TouchFingerEvent re-exports the SDL finger event returned by
// Event.TouchFingerEvent(). X, Y are normalised to the window (0…1, top-left
// origin); Timestamp is on the TicksNS clock. Most programs want exp.Touch
// instead, which hands back taps in stimulus coordinates.
type TouchFingerEvent = sdl.TouchFingerEvent

// Finger event types, for hand-rolled loops that track a finger (drag, swipe).
const (
	EVENT_FINGER_DOWN     = sdl.EVENT_FINGER_DOWN
	EVENT_FINGER_UP       = sdl.EVENT_FINGER_UP
	EVENT_FINGER_MOTION   = sdl.EVENT_FINGER_MOTION
	EVENT_FINGER_CANCELED = sdl.EVENT_FINGER_CANCELED
)

// Tap is one touch of the screen in stimulus coordinates, as returned by
// exp.Touch.GetTapTS.
type Tap = apparatus.Tap
