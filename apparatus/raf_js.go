// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build js

package apparatus

import "syscall/js"

// waitAnimationFrame parks the calling goroutine until the browser's next
// requestAnimationFrame callback fires, and returns that callback's
// DOMHighResTimeStamp (milliseconds on the performance.now clock — the time
// the browser started producing the upcoming frame).
//
// This is the browser's VSYNC equivalent: RAF callbacks run once per display
// refresh, right before the compositor paints. Presenting to the canvas and
// then waiting here (a) paces the presentation loop to the display refresh
// rate and (b) yields to the browser event loop, without which the canvas is
// never composited at all.
//
// The JS callbacks only send on a channel; the blocking happens on the
// calling goroutine. Blocking inside a js.FuncOf callback would wedge the
// tab's main thread.
//
// Browsers throttle or suspend RAF in background tabs; to avoid blocking
// forever there, a 250 ms setTimeout acts as a fallback tick (returning the
// current performance.now instead of a frame timestamp).
//
// Moved here from the go-sdl3 fork (sdl.WaitAnimationFrame): it needs nothing
// from SDL.
func waitAnimationFrame() float64 {
	ch := make(chan float64, 1)
	var rafID, timerID js.Value
	raf := js.FuncOf(func(this js.Value, args []js.Value) any {
		js.Global().Call("clearTimeout", timerID)
		ts := 0.0
		if len(args) > 0 {
			ts = args[0].Float()
		}
		ch <- ts
		return nil
	})
	timer := js.FuncOf(func(this js.Value, args []js.Value) any {
		js.Global().Call("cancelAnimationFrame", rafID)
		ch <- js.Global().Get("performance").Call("now").Float()
		return nil
	})
	rafID = js.Global().Call("requestAnimationFrame", raf)
	timerID = js.Global().Call("setTimeout", timer, 250)
	ts := <-ch
	raf.Release()
	timer.Release()
	return ts
}
