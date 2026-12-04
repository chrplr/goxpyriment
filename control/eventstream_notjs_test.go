// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

//go:build !js

package control

import (
	"encoding/csv"
	"os"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/chrplr/goxpyriment/apparatus"
	"github.com/chrplr/goxpyriment/design"
	"github.com/chrplr/goxpyriment/results"
	"github.com/chrplr/goxpyriment/stimuli"
)

// sdlKeyEvent builds an SDL key event.
func sdlKeyEvent(down, repeat bool, k sdl.Keycode, ts uint64) sdl.Event {
	ev := sdl.Event{}
	typ := sdl.EVENT_KEY_UP
	if down {
		typ = sdl.EVENT_KEY_DOWN
	}
	*(*sdl.KeyboardEvent)(unsafe.Pointer(&ev)) = sdl.KeyboardEvent{
		Type: typ, Timestamp: ts, Key: k, Down: down, Repeat: repeat}
	return ev
}

func TestKeyName(t *testing.T) {
	for k, want := range map[sdl.Keycode]string{
		sdl.Keycode('a'): "a", sdl.Keycode('1'): "1", sdl.Keycode('/'): "/",
		sdl.K_SPACE: "space", sdl.K_ESCAPE: "escape", sdl.K_KP_1: "kp_1",
		sdl.K_F12: "f12", sdl.K_LSHIFT: "lshift", sdl.Keycode('é'): "é",
		sdl.K_SCANCODE_MASK | 0x1ff: "key_0x400001ff",
	} {
		if got := keyName(k); got != want {
			t.Errorf("keyName(%#x) = %q, want %q", uint32(k), got, want)
		}
	}
}

func TestInputRecord(t *testing.T) {
	ev := sdlKeyEvent(true, true, sdl.Keycode('b'), 42)
	r, ok := inputRecord(&ev)
	if !ok || r.kind != "key_down" || r.detail != "b repeat" || r.tNS != 42 || r.hasCode {
		t.Errorf("key down = %+v, %v", r, ok)
	}
	ev = sdlKeyEvent(false, false, sdl.K_SPACE, 43)
	if r, ok = inputRecord(&ev); !ok || r.kind != "key_up" || r.detail != "space" {
		t.Errorf("key up = %+v, %v", r, ok)
	}

	pad := sdl.Event{}
	*(*sdl.GamepadButtonEvent)(unsafe.Pointer(&pad)) = sdl.GamepadButtonEvent{
		Type: sdl.EVENT_GAMEPAD_BUTTON_DOWN, Timestamp: 7, Which: 3, Button: uint8(sdl.GAMEPAD_BUTTON_EAST), Down: true}
	if r, ok = inputRecord(&pad); !ok || r.kind != "pad_down" || r.detail != "east pad=3" || r.tNS != 7 {
		t.Errorf("pad = %+v, %v", r, ok)
	}

	motion := sdl.Event{Type: sdl.EVENT_MOUSE_MOTION}
	if _, ok = inputRecord(&motion); ok {
		t.Error("mouse motion is logged; only buttons should be")
	}
}

// initEventsSDL starts SDL's offscreen video and events for a test, or skips.
func initEventsSDL(t *testing.T) {
	t.Helper()
	t.Setenv("SDL_VIDEO_DRIVER", "offscreen")
	lib := loadSDL()
	if err := sdl.Init(sdl.INIT_VIDEO | sdl.INIT_EVENTS); err != nil {
		lib.Unload()
		t.Skipf("SDL offscreen video unavailable: %v", err)
	}
	t.Cleanup(func() {
		removeInputWatch()
		sdl.Quit()
		lib.Unload()
	})
}

// TestInputWatchSeesFlushedKeys checks the point of the watch: a press that
// nobody reads — thrown away by Keyboard.Clear's drain, or by FlushEvents — is
// still in the log, with its own timestamp.
func TestInputWatchSeesFlushedKeys(t *testing.T) {
	initEventsSDL(t)
	out := &bufCloser{}
	s := newEventStream("mem", out)
	if err := startInputWatch(s); err != nil {
		t.Fatal(err)
	}
	a := sdlKeyEvent(true, false, sdl.Keycode('a'), 1_000_000)
	b := sdlKeyEvent(true, false, sdl.Keycode('b'), 2_000_000)
	if err := sdl.PushEvent(&a); err != nil {
		t.Fatal(err)
	}
	if err := sdl.PushEvent(&b); err != nil {
		t.Fatal(err)
	}
	(&apparatus.Keyboard{}).Clear() // drains the queue unread
	c := sdlKeyEvent(true, false, sdl.Keycode('c'), 3_000_000)
	if err := sdl.PushEvent(&c); err != nil {
		t.Fatal(err)
	}
	sdl.FlushEvents(sdl.EVENT_FIRST, sdl.EVENT_LAST)
	detachInputWatch(s)
	s.close()

	var got []string
	for _, row := range out.rows(t)[1:] {
		if row[1] == "key_down" {
			got = append(got, row[0]+" "+row[3])
		}
	}
	want := []string{"1000000 a", "2000000 b", "3000000 c"}
	if len(got) != len(want) {
		t.Fatalf("key_down rows %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestEventLogRecordsFlipsAndFires runs the log as Initialize sets it up, on
// an offscreen window, and checks that a flip's row carries exactly the onset
// ShowTS returned, the code it was armed with and what was shown; that a Fire
// without a TTL output is logged as not written; and that LogEvent rows land.
func TestEventLogRecordsFlipsAndFires(t *testing.T) {
	initEventsSDL(t)
	screen, err := apparatus.NewScreen("eventlog-test", 320, 200, Black, false, 0)
	if err != nil {
		t.Skipf("no offscreen screen: %v", err)
	}
	defer screen.Destroy()
	subj, _ := results.ParseSubject("1")
	data, err := results.NewDataFile(t.TempDir(), subj, "eventlog-test")
	if err != nil {
		t.Fatal(err)
	}
	e := &Experiment{Screen: screen, Data: data, Design: design.NewExperiment("eventlog-test"),
		Marker: apparatus.NewMarker(apparatus.MarkerOptions{})}
	if err := e.startEventLog(); err != nil {
		t.Fatal(err)
	}
	path := e.EventLogPath()
	if path == "" {
		t.Fatal("no event log")
	}

	e.Marker.Arm(7)
	onset, err := e.ShowTS(stimuli.NewRectangle(0, 0, 50, 50, White))
	if err != nil {
		t.Fatal(err)
	}
	unmarked, err := e.ShowTS(stimuli.NewRectangle(0, 0, 20, 20, White))
	if err != nil {
		t.Fatal(err)
	}
	e.Marker.Fire(9)
	e.LogEvent("t0", onset, -1, "origin")
	if line := e.stopEventLog(); line != "event log stats: rows=4 dropped=0" {
		t.Errorf("stats line %q", line)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	u := func(n uint64) string { return strconv.FormatUint(n, 10) }
	want := [][]string{
		{"t_ns", "kind", "code", "detail"},
		{u(onset), "flip", "7", "Rectangle"},
		{u(unmarked), "flip", "", "Rectangle"},
		{"", "fire", "9", "not written"}, // t_ns checked apart: the time of the call
		{u(onset), "t0", "", "origin"},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows %q, want %d", rows, len(want))
	}
	for i := range want {
		for j := range want[i] {
			if want[i][j] == "" && i == 3 && j == 0 {
				if ts, err := strconv.ParseUint(rows[i][j], 10, 64); err != nil || ts < unmarked {
					t.Errorf("fire t_ns %q, want a time after the last flip %d", rows[i][j], unmarked)
				}
				continue
			}
			if rows[i][j] != want[i][j] {
				t.Errorf("row %d col %d = %q, want %q (row %q)", i, j, rows[i][j], want[i][j], rows[i])
			}
		}
	}
}

// TestEventLogLabels checks the labels of the flip rows: LabelNextFlip names
// exactly the next flip of a program that draws its frames itself, and
// ShowFrames and BlankFrames name their first frame only.
func TestEventLogLabels(t *testing.T) {
	initEventsSDL(t)
	screen, err := apparatus.NewScreen("eventlog-labels", 320, 200, Black, false, 0)
	if err != nil {
		t.Skipf("no offscreen screen: %v", err)
	}
	defer screen.Destroy()
	subj, _ := results.ParseSubject("1")
	data, err := results.NewDataFile(t.TempDir(), subj, "eventlog-labels")
	if err != nil {
		t.Fatal(err)
	}
	e := &Experiment{Screen: screen, Data: data, Design: design.NewExperiment("eventlog-labels"),
		Marker: apparatus.NewMarker(apparatus.MarkerOptions{})}
	if err := e.startEventLog(); err != nil {
		t.Fatal(err)
	}
	path := e.EventLogPath()

	// A frame loop, as MEG-left-right draws its cues.
	for i := range 3 {
		if i == 0 {
			e.LabelNextFlip("replaced")
			e.LabelNextFlip("arrow_left")
		}
		if err := screen.Clear(); err != nil {
			t.Fatal(err)
		}
		if _, err := screen.FlipTS(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ShowFrames(stimuli.NewRectangle(0, 0, 50, 50, White), 3); err != nil {
		t.Fatal(err)
	}
	if _, err := e.BlankFrames(2); err != nil {
		t.Fatal(err)
	}
	e.stopEventLog()

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows[1:] {
		if r[1] == "flip" {
			got = append(got, r[3])
		}
	}
	want := []string{"arrow_left", "", "", "Rectangle", "", "", "blank", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("flip labels %q, want %q", got, want)
	}
	// Without an event log, LabelNextFlip does nothing.
	(&Experiment{}).LabelNextFlip("x")
	var nilExp *Experiment
	nilExp.LabelNextFlip("x")
}
