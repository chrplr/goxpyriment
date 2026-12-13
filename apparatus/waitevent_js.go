// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build js

package apparatus

import (
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
)

// WaitEvent blocks until an SDL event arrives and stores it in ev.
//
// In the browser SDL_WaitEvent cannot work: it blocks the page's only thread,
// and the page delivers input only when that thread returns to it, so the
// wait never sees an event. This version polls and sleeps 1 ms between polls;
// the sleep is what hands the thread back to the page. The event keeps the
// timestamp SDL gave it on arrival, so the polling adds nothing to an RT.
func WaitEvent(ev *sdl.Event) error {
	for !sdl.PollEvent(ev) {
		time.Sleep(time.Millisecond)
	}
	return nil
}

// WaitEventTimeout waits up to timeoutMS for an SDL event and reports whether
// one arrived; a negative timeout waits forever (as SDL_WaitEventTimeout).
func WaitEventTimeout(ev *sdl.Event, timeoutMS int32) bool {
	if timeoutMS < 0 {
		return WaitEvent(ev) == nil
	}
	deadline := sdl.Ticks() + uint64(timeoutMS)
	for {
		if sdl.PollEvent(ev) {
			return true
		}
		if sdl.Ticks() >= deadline {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}
