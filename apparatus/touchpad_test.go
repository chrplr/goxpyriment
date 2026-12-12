// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package apparatus

import (
	"reflect"
	"testing"

	"github.com/Zyko0/go-sdl3/sdl"
)

func labelsOf(pk []padKey) []string {
	out := make([]string, len(pk))
	for i, k := range pk {
		out[i] = k.Label
	}
	return out
}

func TestPadKeysAnyKeyIsOneContinueButton(t *testing.T) {
	pk, skipped := padKeys(nil, nil)
	if len(pk) != 1 || pk[0].Label != continueLabel || pk[0].Code != "Space" || len(skipped) != 0 {
		t.Fatalf("padKeys(nil) = %+v, %v; want one Continue button sending Space", pk, skipped)
	}
	pk, _ = padKeys(nil, map[sdl.Keycode]string{sdl.K_SPACE: "Start"})
	if pk[0].Label != "Start" {
		t.Errorf("label for Space should replace Continue, got %q", pk[0].Label)
	}
}

func TestPadKeysEmptyIsNoButtons(t *testing.T) {
	if pk, _ := padKeys([]sdl.Keycode{}, nil); len(pk) != 0 {
		t.Errorf("an empty key set must show no buttons, got %v", labelsOf(pk))
	}
}

// Buttons follow the keyboard, left to right, whatever order the program
// listed the keys in: J before F still puts F under the left thumb.
func TestPadKeysKeyboardOrder(t *testing.T) {
	cases := []struct {
		keys []sdl.Keycode
		want []string
	}{
		{[]sdl.Keycode{sdl.K_J, sdl.K_F}, []string{"F", "J"}},
		{[]sdl.Keycode{sdl.K_RIGHT, sdl.K_LEFT}, []string{"←", "→"}},
		{[]sdl.Keycode{sdl.K_M, sdl.K_Z, sdl.K_P, sdl.K_Q}, []string{"Q", "Z", "M", "P"}},
		{[]sdl.Keycode{sdl.K_0, sdl.K_1, sdl.K_5}, []string{"1", "5", "0"}},
	}
	for _, c := range cases {
		pk, _ := padKeys(c.keys, nil)
		if got := labelsOf(pk); !reflect.DeepEqual(got, c.want) {
			t.Errorf("padKeys(%v) = %v, want %v", c.keys, got, c.want)
		}
	}
}

func TestPadKeysFields(t *testing.T) {
	pk, _ := padKeys([]sdl.Keycode{sdl.K_F, sdl.K_SPACE, sdl.K_7, sdl.K_LEFT}, nil)
	want := map[string]padKey{
		"F":     {Label: "F", Key: "f", Code: "KeyF", KeyCode: 70},
		"Space": {Label: "Space", Key: " ", Code: "Space", KeyCode: 32},
		"7":     {Label: "7", Key: "7", Code: "Digit7", KeyCode: 55},
		"←":     {Label: "←", Key: "ArrowLeft", Code: "ArrowLeft", KeyCode: 37},
	}
	for _, k := range pk {
		w, ok := want[k.Label]
		if !ok {
			t.Fatalf("unexpected button %q", k.Label)
		}
		k.x = 0
		if k != w {
			t.Errorf("button %q = %+v, want %+v", k.Label, k, w)
		}
	}
}

func TestPadKeysLabelsEscapeAndUnknown(t *testing.T) {
	const unknown = sdl.Keycode(0x40000100)
	pk, skipped := padKeys(
		[]sdl.Keycode{sdl.K_F, sdl.K_ESCAPE, sdl.K_J, sdl.K_F, unknown},
		map[sdl.Keycode]string{sdl.K_F: "odd", sdl.K_J: "even"})
	if got := labelsOf(pk); !reflect.DeepEqual(got, []string{"odd", "even"}) {
		t.Errorf("labels = %v, want [odd even] (ESC dropped, F once)", got)
	}
	if !reflect.DeepEqual(skipped, []sdl.Keycode{unknown}) {
		t.Errorf("skipped = %v, want [%#x]", skipped, uint32(unknown))
	}
}

func TestParseTouchMode(t *testing.T) {
	for in, want := range map[string]TouchMode{"": TouchAuto, "auto": TouchAuto, "ON": TouchOn, "off": TouchOff, "false": TouchOff} {
		got, err := ParseTouchMode(in)
		if err != nil || got != want {
			t.Errorf("ParseTouchMode(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseTouchMode("sometimes"); err == nil {
		t.Error("ParseTouchMode(sometimes) should fail")
	}
}
