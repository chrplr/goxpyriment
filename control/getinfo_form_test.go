// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"slices"
	"testing"

	"github.com/Zyko0/go-sdl3/sdl"
)

// testForm has one widget of each kind, declared out of drawing order so the
// tab order (text, then selects, then checkboxes) is visible in the tests.
func testForm() *infoForm {
	fields := []InfoField{
		{Name: "fullscreen", Label: "Fullscreen", Type: FieldCheckbox},
		{Name: "subject_id", Label: "Subject", Type: FieldText},
		{Name: "hand", Label: "Hand", Type: FieldSelect, Options: []string{"left", "right"}},
		{Name: "age", Label: "Age", Type: FieldNumber},
	}
	values := map[string]string{"fullscreen": "false", "subject_id": "", "hand": "bogus", "age": ""}
	return newInfoForm(fields, values)
}

func center(r sdl.FRect) (float32, float32) { return r.X + r.W/2, r.Y + r.H/2 }

func TestNewInfoForm(t *testing.T) {
	f := testForm()
	if got, want := f.tabOrder, []int{1, 3, 2, 0, 4, 5}; !slices.Equal(got, want) {
		t.Errorf("tab order = %v, want %v (text, number, select, checkbox, Go!, Cancel)", got, want)
	}
	if f.focus != 1 {
		t.Errorf("initial focus = %d, want 1 (the first text field)", f.focus)
	}
	if f.values["hand"] != "left" {
		t.Errorf("select not normalised: hand = %q, want %q", f.values["hand"], "left")
	}
	if got, want := f.height(), infoHeaderH+2*infoRowH+infoSelectRowH+infoCheckRowH+infoFooterH; got != want {
		t.Errorf("height = %d, want %d", got, want)
	}
}

func TestInfoFormNoFields(t *testing.T) {
	f := newInfoForm(nil, map[string]string{})
	if f.focus != f.focusOK() {
		t.Errorf("focus = %d, want Go! (%d)", f.focus, f.focusOK())
	}
	f.key(sdl.K_TAB, 0) // → Cancel
	f.key(sdl.K_TAB, 0) // → Go!
	f.typeText("x")
	f.key(sdl.K_BACKSPACE, 0) // must not panic on a button
	f.key(sdl.K_RIGHT, 0)     // → Cancel
	f.key(sdl.K_LEFT, 0)      // → Go!
	if out := f.key(sdl.K_RETURN, 0); out != formSubmit {
		t.Errorf("Enter on an empty form = %v, want formSubmit", out)
	}
}

func TestInfoFormKeys(t *testing.T) {
	f := testForm()
	f.typeText("S")
	f.typeText("é")
	f.key(sdl.K_BACKSPACE, 0) // removes the whole two-byte rune
	if got := f.values["subject_id"]; got != "S" {
		t.Errorf("after typing and backspace: %q, want %q", got, "S")
	}
	f.key(sdl.K_SPACE, 0) // in a text field, space is left to EVENT_TEXT_INPUT
	if got := f.values["subject_id"]; got != "S" {
		t.Errorf("space key changed the text field: %q", got)
	}

	f.key(sdl.K_TAB, 0) // → age
	f.key(sdl.K_TAB, 0) // → hand
	if f.focus != 2 {
		t.Fatalf("focus after two tabs = %d, want 2 (hand)", f.focus)
	}
	f.key(sdl.K_RIGHT, 0)
	if got := f.values["hand"]; got != "right" {
		t.Errorf("right arrow on select: %q, want right", got)
	}
	f.key(sdl.K_DOWN, 0) // → fullscreen
	f.key(sdl.K_SPACE, 0)
	if got := f.values["fullscreen"]; got != "true" {
		t.Errorf("space on checkbox: %q, want true", got)
	}
	f.key(sdl.K_TAB, sdl.KMOD_SHIFT) // back to hand
	if f.focus != 2 {
		t.Errorf("shift-tab: focus = %d, want 2", f.focus)
	}
	f.typeText("x") // not a text field: ignored
	if got := f.values["hand"]; got != "right" {
		t.Errorf("typing on a select changed it: %q", got)
	}
	if out := f.key(sdl.K_ESCAPE, 0); out != formCancel {
		t.Errorf("Escape = %v, want formCancel", out)
	}
}

func TestInfoFormValidation(t *testing.T) {
	f := testForm()
	if out := f.key(sdl.K_RETURN, 0); out != formContinue {
		t.Fatalf("Enter with an empty number field = %v, want formContinue", out)
	}
	if !f.invalid["age"] {
		t.Fatal("age not marked invalid")
	}
	f.key(sdl.K_TAB, 0) // → age
	f.typeText("2")
	if f.invalid["age"] {
		t.Error("editing the field did not clear its invalid mark")
	}
	f.values["age"] = "-3"
	if out := f.key(sdl.K_KP_ENTER, 0); out != formContinue {
		t.Errorf("negative number accepted: %v", out)
	}
	f.values["age"] = " 21 "
	if out := f.key(sdl.K_RETURN, 0); out != formSubmit {
		t.Errorf("valid form = %v, want formSubmit", out)
	}
}

func TestInfoFormClicks(t *testing.T) {
	f := testForm()

	f.click(center(f.textBox(1))) // the age box
	if f.focus != 3 {
		t.Errorf("click on second text box: focus = %d, want 3", f.focus)
	}
	f.click(5, 5) // the title area: nothing
	if f.focus != -1 {
		t.Errorf("click on nothing: focus = %d, want -1", f.focus)
	}
	f.click(center(optionRect(f.selY(0), 2, 1)))
	if f.focus != 2 || f.values["hand"] != "right" {
		t.Errorf("click on option 2: focus %d, hand %q; want 2, right", f.focus, f.values["hand"])
	}
	f.click(infoMargin+5, f.cbY(0)+5)
	if f.focus != 0 || f.values["fullscreen"] != "true" {
		t.Errorf("click on checkbox: focus %d, fullscreen %q; want 0, true", f.focus, f.values["fullscreen"])
	}
	f.click(infoMargin+5, f.cbY(0)+5)
	if f.values["fullscreen"] != "false" {
		t.Errorf("second click did not untick: %q", f.values["fullscreen"])
	}

	if out := f.click(center(f.okButton())); out != formContinue || !f.invalid["age"] {
		t.Errorf("OK with an invalid number: %v, invalid=%v; want formContinue, true", out, f.invalid["age"])
	}
	f.values["age"] = "30"
	if out := f.click(center(f.okButton())); out != formSubmit {
		t.Errorf("OK with valid values = %v, want formSubmit", out)
	}
	if out := f.click(center(f.cancelButton())); out != formCancel {
		t.Errorf("Cancel = %v, want formCancel", out)
	}
}

func TestOptionRectsTileTheRow(t *testing.T) {
	for _, n := range []int{1, 2, 3, 7} {
		first, last := optionRect(100, n, 0), optionRect(100, n, n-1)
		if first.X != infoMargin {
			t.Errorf("n=%d: first option starts at %v, want %v", n, first.X, infoMargin)
		}
		if end := last.X + last.W; end < infoMargin+infoBoxW-0.01 || end > infoMargin+infoBoxW+0.01 {
			t.Errorf("n=%d: last option ends at %v, want %v", n, end, infoMargin+infoBoxW)
		}
	}
}

func TestCaretVisible(t *testing.T) {
	for _, c := range []struct {
		ms   uint64
		want bool
	}{
		{0, true}, {caretBlinkMS - 1, true}, // solid right after a key press
		{caretBlinkMS, false}, {2*caretBlinkMS - 1, false},
		{2 * caretBlinkMS, true},
	} {
		if got := caretVisible(c.ms); got != c.want {
			t.Errorf("caretVisible(%d) = %v, want %v", c.ms, got, c.want)
		}
	}
}

// TestInfoFormButtonsByKeyboard: on a console there is no pointer, so Tab must
// reach Go! and Cancel, and Enter or Space must press the focused one.
func TestInfoFormButtonsByKeyboard(t *testing.T) {
	f := testForm() // 4 fields: subject_id, age, hand, fullscreen, then the buttons
	for i := 0; i < 4; i++ {
		f.key(sdl.K_TAB, 0)
	}
	if f.focus != f.focusOK() {
		t.Fatalf("4 tabs from the first field: focus = %d, want Go! (%d)", f.focus, f.focusOK())
	}
	f.key(sdl.K_TAB, 0)
	if f.focus != f.focusCancel() {
		t.Fatalf("5 tabs: focus = %d, want Cancel (%d)", f.focus, f.focusCancel())
	}
	f.key(sdl.K_TAB, 0)
	if f.focus != 1 {
		t.Errorf("6 tabs: focus = %d, want back to the first field (1, subject_id)", f.focus)
	}
	f.key(sdl.K_TAB, sdl.KMOD_SHIFT)
	if f.focus != f.focusCancel() {
		t.Errorf("shift-tab from the first field: focus = %d, want Cancel", f.focus)
	}

	// Cancel: Enter and Space both cancel.
	if out := f.key(sdl.K_RETURN, 0); out != formCancel {
		t.Errorf("Enter on Cancel = %v, want formCancel", out)
	}
	if out := f.key(sdl.K_SPACE, 0); out != formCancel {
		t.Errorf("Space on Cancel = %v, want formCancel", out)
	}

	// Left/Right move between the buttons and change no value.
	f.key(sdl.K_LEFT, 0)
	if f.focus != f.focusOK() {
		t.Fatalf("Left from Cancel: focus = %d, want Go!", f.focus)
	}
	if got := f.values["hand"]; got != "left" {
		t.Errorf("arrows on a button changed a select: hand = %q", got)
	}

	// Go!: validates like Enter anywhere else.
	if out := f.key(sdl.K_SPACE, 0); out != formContinue || !f.invalid["age"] {
		t.Errorf("Space on Go! with an empty age = %v (invalid=%v), want formContinue and age marked", out, f.invalid)
	}
	f.values["age"] = "30"
	if out := f.key(sdl.K_RETURN, 0); out != formSubmit {
		t.Errorf("Enter on Go! with a valid form = %v, want formSubmit", out)
	}
}
