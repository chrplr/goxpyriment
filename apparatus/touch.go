// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package apparatus

import (
	"context"
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
)

// TouchMouseID is the mouse ID SDL gives the mouse events it synthesises from
// a finger (SDL_TOUCH_MOUSEID). A tap reaches the program twice, as a finger
// event and as a left click carrying this ID; Touch counts it once.
const TouchMouseID = sdl.MouseID(0xFFFFFFFF)

// Tap is one touch of the screen, in stimulus coordinates: (0,0) is the centre
// of the drawing space and +Y points up, as for every stimulus position.
type Tap struct {
	X, Y        float32
	TimestampNS uint64 // SDL event timestamp, same clock as Screen.FlipTS
}

// Touch reads taps for paradigms answered by touching the stimulus itself:
// tap the target, tap where the dot was. A tap is a finger touching the
// screen, or a left click that did not come from a finger, so that a touch
// paradigm runs, and can be tested, with a mouse.
//
// In the browser on a phone this is the way to answer a paradigm that has no
// keys at all; run such an experiment with the response pad off
// (?touchpad=off), so the canvas has the whole screen.
type Touch struct {
	// PollTaps is injected by the control layer, like Keyboard.PollKeys. It
	// returns the first tap of the current polling cycle in window
	// coordinates (ok false when there was none) and whether quit was asked.
	PollTaps func() (x, y float32, ts uint64, ok, quit bool)

	// Screen converts window coordinates into stimulus coordinates.
	Screen *Screen
}

// GetTapTS waits for a tap and returns it, in stimulus coordinates, with its
// SDL event timestamp, so that an RT is tap.TimestampNS minus the onset from
// Screen.FlipTS. Pass timeoutMS = -1 to wait indefinitely; on timeout it
// returns a zero Tap (TimestampNS 0) and a nil error. ESC or quit returns
// sdl.EndLoop.
func (t *Touch) GetTapTS(timeoutMS int) (Tap, error) {
	if t.PollTaps == nil {
		return Tap{}, nil
	}
	start := sdl.Ticks()
	for {
		if timeoutMS >= 0 && int(sdl.Ticks()-start) >= timeoutMS {
			return Tap{}, nil
		}
		x, y, ts, ok, quit := t.PollTaps()
		if quit {
			return Tap{}, sdl.EndLoop
		}
		if ok {
			cx, cy := x, y
			if t.Screen != nil {
				cx, cy = t.Screen.WindowToCenter(x, y)
			}
			return Tap{X: cx, Y: cy, TimestampNS: ts}, nil
		}
		time.Sleep(time.Millisecond)
	}
}

// TouchResponseDevice wraps a [Touch] as a [ResponseDevice]. Every tap has
// Code 1; use Touch.GetTapTS when the position matters.
type TouchResponseDevice struct {
	T *Touch
}

// WaitResponse blocks until a tap or until ctx is cancelled.
func (d *TouchResponseDevice) WaitResponse(ctx context.Context) (Response, error) {
	return waitSDLResponse(ctx, DeviceTouch, func(sliceMS int) (uint32, uint64, error) {
		tap, err := d.T.GetTapTS(sliceMS)
		if err != nil || tap.TimestampNS == 0 {
			return 0, 0, err
		}
		return 1, tap.TimestampNS, nil
	})
}

// DrainResponses clears pending SDL events.
func (d *TouchResponseDevice) DrainResponses(_ context.Context) error {
	drainSDLEvents()
	return nil
}

// Close is a no-op.
func (d *TouchResponseDevice) Close() error { return nil }
