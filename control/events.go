// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/chrplr/goxpyriment/apparatus"
	"github.com/chrplr/goxpyriment/clock"
)

// WaitAnyEventTS blocks until a matching input event arrives from any device
// and returns an InputEvent carrying the SDL3 hardware nanosecond timestamp.
//
// keys filters keyboard events: pass nil to accept any key.
// catchMouse controls whether mouse button presses are accepted.
// timeoutMS is the maximum wait in milliseconds; pass -1 for no timeout.
//
// On timeout, returns a zero InputEvent and nil error.
// On ESC or window-close, returns sdl.EndLoop.
//
// Because TimestampNS is on the same SDL3 nanosecond clock as ShowTS, reaction
// time is simply:
//
//	onset, _ := exp.ShowTS(stim)
//	ev, _ := exp.WaitAnyEventTS(keys, true, -1)
//	rtNS := int64(ev.TimestampNS - onset)
func (e *Experiment) WaitAnyEventTS(keys []sdl.Keycode, catchMouse bool, timeoutMS int) (apparatus.InputEvent, error) {
	start := sdl.Ticks()
	for {
		if timeoutMS >= 0 {
			if int(sdl.Ticks()-start) >= timeoutMS {
				return apparatus.InputEvent{}, nil
			}
		}

		state := e.PollEvents(nil)
		if state.QuitRequested {
			return apparatus.InputEvent{}, sdl.EndLoop
		}

		if state.LastKey != 0 {
			key := state.LastKey
			if key == sdl.K_ESCAPE {
				return apparatus.InputEvent{
					Device:      apparatus.DeviceKeyboard,
					Key:         sdl.K_ESCAPE,
					TimestampNS: state.LastKeyTimestamp,
				}, sdl.EndLoop
			}
			matched := keys == nil
			if !matched {
				for _, kc := range keys {
					if key == kc {
						matched = true
						break
					}
				}
			}
			if matched {
				return apparatus.InputEvent{
					Device:      apparatus.DeviceKeyboard,
					Key:         key,
					TimestampNS: state.LastKeyTimestamp,
				}, nil
			}
		}

		if catchMouse && state.LastMouseButton != 0 {
			return apparatus.InputEvent{
				Device:      apparatus.DeviceMouse,
				Button:      state.LastMouseButton,
				TimestampNS: state.LastMouseTimestamp,
			}, nil
		}

		time.Sleep(1 * time.Millisecond)
	}
}

// quitPending reports whether a quit has already been requested: by the signal
// handler (Ctrl-C, SIGTERM), or by an ESC or window close that some earlier
// poll saw. QuitRequested is sticky — nothing resets it — so once it is set
// every key wait returns sdl.EndLoop at once.
//
// pumpFrame and every presentation helper consult it, so that the next Wait,
// Blank or Show ends the run. They used to look only for an ESC still held or
// a QUIT event still queued. An experiment that discarded a key wait's error —
// `key, rt, _ := exp.ShowAndGetRT(...)`, the documented skeleton — therefore
// carried on after ESC, every later wait returning at once, and wrote a junk
// row for every remaining trial.
func (e *Experiment) quitPending() bool {
	return e.quitFlag.Load() != 0 || e.event.QuitRequested
}

// pumpFrame pumps OS events for one frame: keeps the window responsive on all
// platforms (including Wayland), updates input-device state (mouse position,
// keyboard state), and checks for quit/ESC — all without dequeuing events, so
// keyboard/mouse events remain in the SDL queue for GetKeyEventTS to consume
// with their original hardware timestamps.
//
// Returns sdl.EndLoop if quit or ESC was detected, nil otherwise.
func (e *Experiment) pumpFrame() error {
	// Honor a quit already requested — by the signal handler, or by an ESC or
	// window close an earlier poll consumed — before issuing any SDL calls, so
	// a pending shutdown is detected even while SDL is mid-teardown (and so this
	// is checkable without a live SDL context).
	if e.quitPending() {
		return sdl.EndLoop
	}
	pumpEvents()
	if hasEvent(sdl.EVENT_QUIT) {
		return sdl.EndLoop
	}
	kbState := getKeyboardState()
	if len(kbState) > int(sdl.SCANCODE_ESCAPE) && kbState[sdl.SCANCODE_ESCAPE] {
		return sdl.EndLoop
	}
	return nil
}

// SDL seams for pumpFrame, swappable in unit tests that run Experiment.Run
// without a live SDL context (same pattern as pollEvent below).
var (
	pumpEvents       = sdl.PumpEvents
	hasEvent         = sdl.HasEvent
	getKeyboardState = sdl.GetKeyboardState
)

// Wait blocks for the given number of milliseconds while keeping the OS
// responsive by pumping SDL events each frame (see pumpFrame). If a quit
// request, quit event, or ESC key is detected during the wait, it panics with
// an internal sentinel so the run loop exits gracefully.
func (e *Experiment) Wait(ms int) error {
	start := getTicks()
	for {
		if elapsed := int(getTicks() - start); elapsed >= ms {
			return nil
		}
		if err := e.pumpFrame(); err != nil {
			panic(exitPanic{err: err})
		}
		clock.Wait(1)
	}
}

// pollEvent and getTicks are test seams: indirection over sdl.PollEvent and
// sdl.Ticks so that event-loop and timing logic can be exercised without a live
// SDL context (which would crash in a headless CI environment). They are
// reassigned only by experiment_test.go, which restores them via defer. Do not
// mutate them in production code.
var pollEvent = sdl.PollEvent
var getTicks = sdl.Ticks

// ---------------------------------------------------------------------------
// Event handling
// ---------------------------------------------------------------------------

// PollEvents processes pending SDL events, updates the experiment's
// aggregate `EventState`, and optionally forwards each SDL event to the
// provided handler callback.
//
// The handler can return true to stop processing further events for this
// polling cycle. The returned `EventState` summarizes the first keyboard and
// mouse button event of the cycle and whether a quit/escape was requested.
//
// A cycle ends right after the first key or mouse-button event (down or up),
// leaving the rest of the queue for the next call. EventState has one slot per
// kind, and it used to drain the whole queue regardless, so a second key press
// in the same cycle was consumed and thrown away: with F and J accepted, a
// stray G followed by F lost the F, and the trial timed out or took a later key
// with the wrong RT. Other events (motion, window, text) are still drained in
// the same cycle; a handler sees every event exactly once, across calls.
//
// A Ctrl-C or SIGTERM caught by the signal handler is reported as
// QuitRequested, so key waits return sdl.EndLoop and End saves the data on
// this goroutine.
func (e *Experiment) PollEvents(handle func(ev sdl.Event) bool) EventState {
	// Reset transient state for this polling cycle.
	// QuitRequested is intentionally sticky: once ESC or window-close is
	// received, it stays true so the experiment can unwind gracefully.
	e.event.LastKey = 0
	e.event.LastKeyTimestamp = 0
	e.event.LastMouseButton = 0
	e.event.LastMouseTimestamp = 0
	e.event.LastKeyUp = 0
	e.event.LastKeyUpTimestamp = 0
	e.event.LastMouseButtonUp = 0
	e.event.LastMouseButtonUpTimestamp = 0
	e.event.TapSeen = false
	e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = 0, 0, 0

	if e.quitFlag.Load() != 0 {
		e.event.QuitRequested = true
	}

	var ev sdl.Event
	for pollEvent(&ev) {
		// Whether this event filled one of EventState's slots; the cycle ends
		// after it (see the doc comment). Each slot is empty when its event
		// arrives, because the cycle never runs past a filled one.
		filled := false
		switch ev.Type {
		case sdl.EVENT_QUIT:
			e.event.QuitRequested = true
		case sdl.EVENT_KEY_DOWN:
			ke := ev.KeyboardEvent()
			if ke.Key == sdl.K_ESCAPE {
				e.event.QuitRequested = true
			}
			e.event.LastKey = ke.Key
			e.event.LastKeyTimestamp = ke.Timestamp
			filled = true
		case sdl.EVENT_KEY_UP:
			ke := ev.KeyboardEvent()
			e.event.LastKeyUp = ke.Key
			e.event.LastKeyUpTimestamp = ke.Timestamp
			filled = true
		case sdl.EVENT_MOUSE_BUTTON_DOWN:
			me := ev.MouseButtonEvent()
			e.event.LastMouseButton = uint32(me.Button)
			e.event.LastMouseTimestamp = me.Timestamp
			if uint32(me.Button) == uint32(sdl.BUTTON_LEFT) && me.Which != apparatus.TouchMouseID {
				e.event.TapSeen = true
				e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = me.X, me.Y, me.Timestamp
			}
			filled = true
		case sdl.EVENT_FINGER_DOWN:
			fe := ev.TouchFingerEvent()
			x, y := e.fingerToWindow(fe.X, fe.Y)
			e.event.TapSeen = true
			e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = x, y, fe.Timestamp
			filled = true
		case sdl.EVENT_MOUSE_BUTTON_UP:
			me := ev.MouseButtonEvent()
			e.event.LastMouseButtonUp = uint32(me.Button)
			e.event.LastMouseButtonUpTimestamp = me.Timestamp
			filled = true
		}

		if handle != nil {
			if stop := handle(ev); stop {
				break
			}
		}
		if filled {
			break
		}
	}

	return e.event
}

// HandleEvents is a convenience wrapper around PollEvents.
// It processes pending SDL events and returns:
//   - the first key pressed since the last call (0 if none),
//   - the first mouse button pressed (0 if none),
//   - sdl.EndLoop if a quit or ESC key was detected.
//
// This mirrors the higher‑level event interface of the original Expyriment.
func (e *Experiment) HandleEvents() (sdl.Keycode, uint32, error) {
	state := e.PollEvents(nil)
	if state.QuitRequested {
		return 0, 0, sdl.EndLoop
	}
	// Note: HandleEvents from logic thread will return the sticky key,
	// but it won't clear it. Users should prefer Keyboard.Wait() or similar.
	return state.LastKey, state.LastMouseButton, nil
}
