// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build !js

package control

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zyko0/go-sdl3/sdl"
)

// eventLogSupported reports whether this build writes an event log: the
// desktop does, the browser (eventstream_js.go) has no file to write it to.
const eventLogSupported = true

// The SDL event watch is called for every event as SDL adds it to its queue,
// whoever reads it afterwards, and whether or not it is ever read:
// Keyboard.Clear flushing the queue, a response wait skipping a key it does
// not want, a video player polling SDL itself — the watch has already seen the
// event. The callback is made once per process (purego callbacks are never
// freed) and points at the stream of the current session.
var (
	watchOnce   sync.Once
	watchFilter sdl.EventFilter
	watchTarget atomic.Pointer[eventStream]
	watchAdded  atomic.Bool
)

// startInputWatch makes the SDL event watch log the input events to s. The
// watch is added once per SDL session; removeInputWatch takes it away.
func startInputWatch(s *eventStream) error {
	watchOnce.Do(func() { watchFilter = sdl.NewEventFilter(inputWatch) })
	if watchAdded.Load() {
		watchTarget.Store(s)
		return nil
	}
	watchTarget.Store(s)
	if err := sdl.AddEventWatch(watchFilter); err != nil {
		watchTarget.Store(nil)
		return fmt.Errorf("control: watching the input events: %w", err)
	}
	watchAdded.Store(true)
	return nil
}

// detachInputWatch stops the watch writing to s. It calls nothing in SDL, so
// it is safe on any goroutine (finalizeData may run on the signal handler's).
func detachInputWatch(s *eventStream) { watchTarget.CompareAndSwap(s, nil) }

// removeInputWatch takes the watch away from SDL. Call it on the main thread,
// before SDL quits.
func removeInputWatch() {
	if watchAdded.Load() {
		sdl.RemoveEventWatch(watchFilter)
		watchAdded.Store(false)
	}
	watchTarget.Store(nil)
}

// inputWatch is the event watch. It may run on any thread SDL adds events
// from, so it calls nothing in SDL and only queues a record. Its result is
// ignored for a watch.
func inputWatch(ev *sdl.Event) bool {
	if s := watchTarget.Load(); s != nil {
		if r, ok := inputRecord(ev); ok {
			s.log(r)
		}
	}
	return true
}

// inputRecord turns an input event into a row, with the event's own
// timestamp; ok is false for the events the log does not keep (motion, axes,
// text, devices...).
func inputRecord(ev *sdl.Event) (r eventRecord, ok bool) {
	switch ev.Type {
	case sdl.EVENT_KEY_DOWN, sdl.EVENT_KEY_UP:
		k := ev.KeyboardEvent()
		r = eventRecord{tNS: k.Timestamp, kind: "key_up", detail: keyName(k.Key)}
		if k.Down {
			r.kind = "key_down"
		}
		if k.Repeat {
			r.detail += " repeat"
		}
	case sdl.EVENT_GAMEPAD_BUTTON_DOWN, sdl.EVENT_GAMEPAD_BUTTON_UP:
		b := ev.GamepadButtonEvent()
		r = eventRecord{tNS: b.Timestamp, kind: "pad_up",
			detail: fmt.Sprintf("%s pad=%d", padButtonName(b.Button), b.Which)}
		if b.Down {
			r.kind = "pad_down"
		}
	case sdl.EVENT_JOYSTICK_BUTTON_DOWN, sdl.EVENT_JOYSTICK_BUTTON_UP:
		b := ev.JoyButtonEvent()
		r = eventRecord{tNS: b.Timestamp, kind: "joy_up",
			detail: fmt.Sprintf("button=%d joystick=%d", b.Button, b.Which)}
		if b.Down {
			r.kind = "joy_down"
		}
	case sdl.EVENT_MOUSE_BUTTON_DOWN, sdl.EVENT_MOUSE_BUTTON_UP:
		b := ev.MouseButtonEvent()
		r = eventRecord{tNS: b.Timestamp, kind: "mouse_up",
			detail: fmt.Sprintf("button=%d x=%.0f y=%.0f", b.Button, b.X, b.Y)}
		if b.Down {
			r.kind = "mouse_down"
		}
	case sdl.EVENT_WINDOW_FOCUS_LOST:
		r = eventRecord{tNS: ev.CommonEvent().Timestamp, kind: "focus_lost"}
	case sdl.EVENT_WINDOW_FOCUS_GAINED:
		r = eventRecord{tNS: ev.CommonEvent().Timestamp, kind: "focus_gained"}
	case sdl.EVENT_QUIT:
		r = eventRecord{tNS: ev.CommonEvent().Timestamp, kind: "quit"}
	default:
		return eventRecord{}, false
	}
	return r, true
}

// keyNames names the keys that are not a printable character. SDL's own
// SDL_GetKeyName is not thread-safe, and the watch can run off the main
// thread, hence this table.
var keyNames = map[sdl.Keycode]string{
	sdl.K_SPACE: "space", sdl.K_RETURN: "return", sdl.K_ESCAPE: "escape",
	sdl.K_BACKSPACE: "backspace", sdl.K_TAB: "tab", sdl.K_DELETE: "delete",
	sdl.K_CAPSLOCK: "capslock", sdl.K_INSERT: "insert", sdl.K_HOME: "home",
	sdl.K_END: "end", sdl.K_PAGEUP: "pageup", sdl.K_PAGEDOWN: "pagedown",
	sdl.K_RIGHT: "right", sdl.K_LEFT: "left", sdl.K_DOWN: "down", sdl.K_UP: "up",
	sdl.K_LCTRL: "lctrl", sdl.K_LSHIFT: "lshift", sdl.K_LALT: "lalt", sdl.K_LGUI: "lgui",
	sdl.K_RCTRL: "rctrl", sdl.K_RSHIFT: "rshift", sdl.K_RALT: "ralt", sdl.K_RGUI: "rgui",
	sdl.K_KP_DIVIDE: "kp_divide", sdl.K_KP_MULTIPLY: "kp_multiply", sdl.K_KP_MINUS: "kp_minus",
	sdl.K_KP_PLUS: "kp_plus", sdl.K_KP_ENTER: "kp_enter", sdl.K_KP_PERIOD: "kp_period",
	sdl.K_KP_0: "kp_0", sdl.K_KP_1: "kp_1", sdl.K_KP_2: "kp_2", sdl.K_KP_3: "kp_3",
	sdl.K_KP_4: "kp_4", sdl.K_KP_5: "kp_5", sdl.K_KP_6: "kp_6", sdl.K_KP_7: "kp_7",
	sdl.K_KP_8: "kp_8", sdl.K_KP_9: "kp_9",
	sdl.K_F1: "f1", sdl.K_F2: "f2", sdl.K_F3: "f3", sdl.K_F4: "f4", sdl.K_F5: "f5",
	sdl.K_F6: "f6", sdl.K_F7: "f7", sdl.K_F8: "f8", sdl.K_F9: "f9", sdl.K_F10: "f10",
	sdl.K_F11: "f11", sdl.K_F12: "f12",
}

// keyName is the name of a key in the event log: the character for a
// printable key ("a", "1", "/"), a name from keyNames, else its keycode in hex.
func keyName(k sdl.Keycode) string {
	if n, ok := keyNames[k]; ok {
		return n
	}
	if k > 0x20 && k < 0x7f {
		return string(rune(k))
	}
	if k < 0x110000 && k&sdl.K_SCANCODE_MASK == 0 && k >= 0xa0 {
		return string(rune(k)) // a printable non-ASCII character (é, ü)
	}
	return fmt.Sprintf("key_0x%x", uint32(k))
}

// padButtonNames are SDL's gamepad buttons, in the order of SDL_GamepadButton.
var padButtonNames = strings.Fields("south east west north back guide start left_stick right_stick " +
	"left_shoulder right_shoulder dpad_up dpad_down dpad_left dpad_right misc1 " +
	"right_paddle1 left_paddle1 right_paddle2 left_paddle2 touchpad misc2 misc3 misc4 misc5 misc6")

// padButtonName names a gamepad button, or gives its number.
func padButtonName(b uint8) string {
	if int(b) < len(padButtonNames) {
		return padButtonNames[b]
	}
	return fmt.Sprintf("button%d", b)
}
