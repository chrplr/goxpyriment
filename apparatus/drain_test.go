// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package apparatus

import (
	"testing"
	"unsafe"

	"github.com/Zyko0/go-sdl3/sdl"
)

func pushUserEvent(t *testing.T, code int32) {
	t.Helper()
	var ev sdl.Event
	*(*sdl.UserEvent)(unsafe.Pointer(&ev)) = sdl.UserEvent{Type: uint32(sdl.EVENT_USER), Code: code}
	if err := sdl.PushEvent(&ev); err != nil {
		t.Fatalf("PushEvent: %v", err)
	}
}

// An event queued behind the poll sentinel of an unfinished poll cycle must
// still be drained.
//
// SDL_PollEvent appends a sentinel when it pumps and returns false when it
// reaches it. A loop that stops after its first event (PollEvents does, one
// key per cycle) leaves that sentinel queued, and an event that arrives after
// it sits behind it: in the browser every input event does, being pushed from
// a JS handler between polls; on the desktop, any event pumped by pumpFrame
// while the sentinel waits. A drain that stopped at the first false then left
// the event in the queue, and ShowAndGetRT returned a key pressed during the
// inter-trial interval as the response, with a negative RT (measured in
// headless Chrome: -0.7 to -2.0 s on most trials).
func TestDrainEventsPassesStaleSentinel(t *testing.T) {
	newOffscreenScreen(t, 64, 48)
	DrainEvents()

	pushUserEvent(t, 1)
	var ev sdl.Event
	if !sdl.PollEvent(&ev) || ev.Type != sdl.EVENT_USER {
		t.Fatalf("setup: first poll should return the pushed event, got type %d", ev.Type)
	}
	// The poll cycle above is unfinished: its sentinel is still queued.
	pushUserEvent(t, 2)

	DrainEvents()
	for sdl.PollEvent(&ev) {
		if ev.Type == sdl.EVENT_USER {
			t.Fatalf("event %d survived the drain", ev.UserEvent().Code)
		}
	}
}

// The bug DrainEvents works around is real: a single PollEvent loop stops at
// the stale sentinel. If this test starts skipping, SDL changed its sentinel
// handling and the second pass in DrainEvents can go.
func TestSinglePollLoopStopsAtStaleSentinel(t *testing.T) {
	newOffscreenScreen(t, 64, 48)
	DrainEvents()

	pushUserEvent(t, 1)
	var ev sdl.Event
	sdl.PollEvent(&ev)
	pushUserEvent(t, 2)

	for sdl.PollEvent(&ev) {
	}
	found := false
	for sdl.PollEvent(&ev) {
		if ev.Type == sdl.EVENT_USER {
			found = true
		}
	}
	if !found {
		t.Skip("SDL no longer leaves an event behind a stale sentinel")
	}
}
