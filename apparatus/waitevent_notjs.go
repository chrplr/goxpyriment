// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build !js

package apparatus

import "github.com/Zyko0/go-sdl3/sdl"

// WaitEvent blocks until an SDL event arrives and stores it in ev (SDL's own
// SDL_WaitEvent on the desktop). Library code calls this rather than
// sdl.WaitEvent, which never returns in the browser: see waitevent_js.go.
func WaitEvent(ev *sdl.Event) error { return sdl.WaitEvent(ev) }

// WaitEventTimeout waits up to timeoutMS for an SDL event, like
// sdl.WaitEventTimeout: it reports whether one arrived; a negative timeout
// waits forever.
func WaitEventTimeout(ev *sdl.Event, timeoutMS int32) bool {
	return sdl.WaitEventTimeout(ev, timeoutMS)
}
