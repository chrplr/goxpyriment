// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package apparatus

import (
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"

	"github.com/Zyko0/go-sdl3/sdl"
)

// TouchMode says whether a browser build shows the on-screen response pad: a
// row (portrait) or two columns (landscape) of buttons beside the stimulus
// area, one per key the experiment is waiting for, so that a keyboard
// experiment can be answered on a phone. The desktop build ignores it.
type TouchMode int

const (
	// TouchAuto shows the pad when the browser's primary pointer is coarse
	// (a finger), i.e. on phones and tablets.
	TouchAuto TouchMode = iota
	// TouchOn always shows the pad, and fits the canvas to the viewport.
	TouchOn
	// TouchOff never shows the pad. On a touch device the canvas still fills
	// the viewport: that is for paradigms answered by tapping the stimulus
	// itself (see Touch).
	TouchOff
)

func (m TouchMode) String() string {
	switch m {
	case TouchOn:
		return "on"
	case TouchOff:
		return "off"
	default:
		return "auto"
	}
}

// ParseTouchMode reads the -touchpad flag: auto, on or off.
func ParseTouchMode(s string) (TouchMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return TouchAuto, nil
	case "on", "true", "1", "yes":
		return TouchOn, nil
	case "off", "false", "0", "no":
		return TouchOff, nil
	}
	return TouchAuto, fmt.Errorf("%q is not auto, on or off", s)
}

// touchState holds the pad settings shared by both platforms. The browser
// build reads it; on the desktop it is set and never used.
var touchState struct {
	sync.Mutex
	mode   TouchMode
	labels map[sdl.Keycode]string
}

// SetTouchMode chooses whether the browser build shows the response pad. It
// must be called before the screen is created (control's -touchpad flag does
// this); later calls only change what is reported.
func SetTouchMode(m TouchMode) {
	touchState.Lock()
	touchState.mode = m
	touchState.Unlock()
}

// SetResponseLabels replaces the text shown on the response pad's buttons for
// the given keys ({K_F: "odd", K_J: "even"}). Keys without a label show their
// own name. A nil map restores the key names. Takes effect at the next key
// wait.
func SetResponseLabels(labels map[sdl.Keycode]string) {
	touchState.Lock()
	touchState.labels = make(map[sdl.Keycode]string, len(labels))
	maps.Copy(touchState.labels, labels)
	touchState.Unlock()
}

// padKey is what the browser needs to synthesise a key press that SDL reads
// as the keycode: the DOM KeyboardEvent fields, plus the button's label.
type padKey struct {
	Label   string `json:"label"`
	Key     string `json:"key"`     // KeyboardEvent.key
	Code    string `json:"code"`    // KeyboardEvent.code, from which SDL takes the scancode
	KeyCode int    `json:"keyCode"` // legacy KeyboardEvent.keyCode
	x       float64
}

// continueLabel is the single button shown when any key is accepted.
const continueLabel = "Continue"

// namedPadKeys are the non-character keys the pad can produce. x is the key's
// horizontal position on a US keyboard, in key widths, so buttons come out in
// the order the keys have on the keyboard.
var namedPadKeys = map[sdl.Keycode]padKey{
	sdl.K_SPACE:     {Label: "Space", Key: " ", Code: "Space", KeyCode: 32, x: 6},
	sdl.K_RETURN:    {Label: "Enter", Key: "Enter", Code: "Enter", KeyCode: 13, x: 13},
	sdl.K_BACKSPACE: {Label: "⌫", Key: "Backspace", Code: "Backspace", KeyCode: 8, x: 13.5},
	sdl.K_TAB:       {Label: "Tab", Key: "Tab", Code: "Tab", KeyCode: 9, x: 0},
	sdl.K_ESCAPE:    {Label: "Esc", Key: "Escape", Code: "Escape", KeyCode: 27, x: -1},
	sdl.K_LEFT:      {Label: "←", Key: "ArrowLeft", Code: "ArrowLeft", KeyCode: 37, x: 15},
	sdl.K_UP:        {Label: "↑", Key: "ArrowUp", Code: "ArrowUp", KeyCode: 38, x: 16},
	sdl.K_DOWN:      {Label: "↓", Key: "ArrowDown", Code: "ArrowDown", KeyCode: 40, x: 16.1},
	sdl.K_RIGHT:     {Label: "→", Key: "ArrowRight", Code: "ArrowRight", KeyCode: 39, x: 17},
	sdl.K_COMMA:     {Label: ",", Key: ",", Code: "Comma", KeyCode: 188, x: 8.75},
	sdl.K_PERIOD:    {Label: ".", Key: ".", Code: "Period", KeyCode: 190, x: 9.75},
	sdl.K_SLASH:     {Label: "/", Key: "/", Code: "Slash", KeyCode: 191, x: 10.75},
	sdl.K_SEMICOLON: {Label: ";", Key: ";", Code: "Semicolon", KeyCode: 186, x: 10.25},
	sdl.K_MINUS:     {Label: "-", Key: "-", Code: "Minus", KeyCode: 189, x: 10.5},
	sdl.K_EQUALS:    {Label: "=", Key: "=", Code: "Equal", KeyCode: 187, x: 11.5},
}

// letterRows gives each letter's position on a US keyboard: the rows are
// staggered by a quarter and a half key.
var letterRows = []struct {
	keys   string
	offset float64
}{
	{"qwertyuiop", 0.5},
	{"asdfghjkl", 0.75},
	{"zxcvbnm", 1.25},
}

// lookupPadKey describes key k for the pad, or reports false for a key the pad
// cannot produce.
func lookupPadKey(k sdl.Keycode) (padKey, bool) {
	if pk, ok := namedPadKeys[k]; ok {
		return pk, true
	}
	switch {
	case k >= 'a' && k <= 'z':
		c := rune(k)
		pk := padKey{
			Label:   strings.ToUpper(string(c)),
			Key:     string(c),
			Code:    "Key" + strings.ToUpper(string(c)),
			KeyCode: int(c - 'a' + 'A'),
		}
		for _, row := range letterRows {
			if i := strings.IndexRune(row.keys, c); i >= 0 {
				pk.x = row.offset + float64(i)
			}
		}
		return pk, true
	case k >= '0' && k <= '9':
		c := rune(k)
		x := float64(c - '1') // the top row runs 1 … 9, 0
		if c == '0' {
			x = 9
		}
		return padKey{Label: string(c), Key: string(c), Code: "Digit" + string(c), KeyCode: int(c), x: x}, true
	}
	return padKey{}, false
}

// padKeys lists the buttons for a wait on keys, ordered left to right as the
// keys sit on a keyboard, so that F and J keep their hands. A nil key set
// (any key) is one Continue button that sends Space. ESC is left out: the pad
// has its own Quit button. Keys the pad cannot produce are returned in skipped.
func padKeys(keys []sdl.Keycode, labels map[sdl.Keycode]string) (out []padKey, skipped []sdl.Keycode) {
	if keys == nil {
		pk := namedPadKeys[sdl.K_SPACE]
		pk.Label = continueLabel
		if l, ok := labels[sdl.K_SPACE]; ok && l != "" {
			pk.Label = l
		}
		return []padKey{pk}, nil
	}
	seen := map[sdl.Keycode]bool{}
	for _, k := range keys {
		if k == sdl.K_ESCAPE || seen[k] {
			continue
		}
		seen[k] = true
		pk, ok := lookupPadKey(k)
		if !ok {
			skipped = append(skipped, k)
			continue
		}
		if l, ok := labels[k]; ok && l != "" {
			pk.Label = l
		}
		out = append(out, pk)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].x < out[j].x })
	return out, skipped
}
