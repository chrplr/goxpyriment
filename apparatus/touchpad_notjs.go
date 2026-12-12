// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build !js

package apparatus

import "github.com/Zyko0/go-sdl3/sdl"

// The response pad exists only in the browser build (touchpad_js.go). On the
// desktop a participant has a keyboard, and these are no-ops.

// ShowResponsePad does nothing on the desktop.
func ShowResponsePad(keys []sdl.Keycode) {}

// ResponsePadShown is always false on the desktop.
func ResponsePadShown() bool { return false }

// TouchDevice is always false on the desktop: the pad is a browser feature.
// Touch events from a desktop touchscreen still reach Touch.
func TouchDevice() bool { return false }

// RemoveResponsePad does nothing on the desktop.
func RemoveResponsePad() {}

// BrowserLayoutInfo has nothing to report on the desktop.
func BrowserLayoutInfo() []string { return nil }

// InputLagInfo has nothing to report on the desktop.
func InputLagInfo() string { return "" }
