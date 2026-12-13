// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Zyko0/go-sdl3/sdl"
)

// The participant-info dialog in three parts: this file holds its state, its
// geometry and what each input does to it, with no SDL calls, so all of it is
// unit-tested; getinfo_draw.go paints it; GetParticipantInfo (getinfo.go) owns
// the SDL window and the loop that joins the two.

// Dialog geometry, in the logical coordinates the dialog is drawn and
// hit-tested in (see dialogPresentation for how they reach the screen).
const (
	infoWinW       = 620
	infoMargin     = 30
	infoBoxW       = infoWinW - 2*infoMargin
	infoBoxH       = 28
	infoRowH       = 58 // label + box + gap per text field
	infoSelectRowH = 58 // label + button row + gap per select field
	infoLabelH     = 20 // approximate text height at 18 pt
	infoCheckRowH  = 32 // height per checkbox row
	infoHeaderH    = 58 // title + separator
	infoFooterH    = 65 // OK / Cancel strip
	infoCheckHitW  = 300
	infoOptionGap  = 4
)

// formOutcome is what an input did to the dialog as a whole.
type formOutcome int

const (
	formContinue formOutcome = iota // keep the dialog open
	formSubmit                      // the values are valid and confirmed
	formCancel                      // Escape, Cancel or the window closed
)

// infoForm is the dialog's state: the fields, the values being edited, which
// widget has the focus, and which number fields failed validation.
type infoForm struct {
	fields []InfoField
	values map[string]string

	// Positions in fields, by widget type, in the order they are drawn.
	textIdx   []int // FieldText and FieldNumber
	selectIdx []int // FieldSelect
	checkIdx  []int // FieldCheckbox

	// Every widget is reachable from the keyboard, in the order it is drawn,
	// the Go! and Cancel buttons last. A console has no pointer -- a KMSDRM
	// tty, a testing rig without a mouse on it -- and a dialog whose
	// checkboxes and option rows can only be clicked cannot be filled in at
	// all there.
	tabOrder []int

	// focus indexes fields, not one of the per-type slices, so it can name any
	// widget; focusOK() and focusCancel(), just past the fields, are the two
	// buttons. -1 is nothing focused.
	focus int

	// invalid tracks FieldNumber fields whose current value is not a positive
	// number. Populated on submit; cleared when the field is edited.
	invalid map[string]bool
}

// newInfoForm sorts the fields by widget type, forces every select onto one
// of its options (normaliseSelects) and focuses the first widget. values is
// edited in place and is what GetParticipantInfo returns.
func newInfoForm(fields []InfoField, values map[string]string) *infoForm {
	f := &infoForm{fields: fields, values: values, focus: -1, invalid: map[string]bool{}}
	for i, fl := range fields {
		switch fl.Type {
		case FieldCheckbox:
			f.checkIdx = append(f.checkIdx, i)
		case FieldSelect:
			f.selectIdx = append(f.selectIdx, i)
		default:
			f.textIdx = append(f.textIdx, i)
		}
	}
	normaliseSelects(fields, values)

	f.tabOrder = make([]int, 0, len(fields))
	f.tabOrder = append(f.tabOrder, f.textIdx...)
	f.tabOrder = append(f.tabOrder, f.selectIdx...)
	f.tabOrder = append(f.tabOrder, f.checkIdx...)
	f.tabOrder = append(f.tabOrder, f.focusOK(), f.focusCancel())
	f.focus = f.tabOrder[0]
	return f
}

// focusOK and focusCancel are the focus values of the two buttons.
func (f *infoForm) focusOK() int     { return len(f.fields) }
func (f *infoForm) focusCancel() int { return len(f.fields) + 1 }

// onField reports whether the focus is on a field (not a button, not nothing).
func (f *infoForm) onField() bool { return f.focus >= 0 && f.focus < len(f.fields) }

// onButton reports whether the focus is on Go! or Cancel.
func (f *infoForm) onButton() bool {
	return f.focus == f.focusOK() || f.focus == f.focusCancel()
}

// ── Geometry ─────────────────────────────────────────────────────────────────

// height is the dialog's logical height for its fields.
func (f *infoForm) height() int {
	return infoHeaderH + len(f.textIdx)*infoRowH + len(f.selectIdx)*infoSelectRowH +
		len(f.checkIdx)*infoCheckRowH + infoFooterH
}

// boxY returns the Y of the input box for the ti-th text field.
func (f *infoForm) boxY(ti int) float32 {
	return float32(infoHeaderH + ti*infoRowH + infoLabelH + 4)
}

// selY returns the Y of the button row for the si-th select field.
func (f *infoForm) selY(si int) float32 {
	return float32(infoHeaderH + len(f.textIdx)*infoRowH + si*infoSelectRowH + infoLabelH + 4)
}

// cbY returns the Y of the checkbox for the ci-th checkbox field.
func (f *infoForm) cbY(ci int) float32 {
	return float32(infoHeaderH + len(f.textIdx)*infoRowH + len(f.selectIdx)*infoSelectRowH +
		ci*infoCheckRowH + 6)
}

// textBox is the input box of the ti-th text field.
func (f *infoForm) textBox(ti int) sdl.FRect {
	return sdl.FRect{X: infoMargin, Y: f.boxY(ti), W: infoBoxW, H: infoBoxH}
}

// optionRect is the button of option oi in a select row at y with nOpts
// options. The row's width is divided evenly among all its options.
func optionRect(y float32, nOpts, oi int) sdl.FRect {
	btnW := float32(infoBoxW-(nOpts-1)*infoOptionGap) / float32(nOpts)
	return sdl.FRect{X: float32(infoMargin) + float32(oi)*(btnW+infoOptionGap), Y: y, W: btnW, H: infoBoxH}
}

// okButton and cancelButton are the footer buttons.
func (f *infoForm) okButton() sdl.FRect {
	return sdl.FRect{X: infoWinW/2 - 120, Y: float32(f.height() - infoFooterH + 15), W: 100, H: 36}
}

func (f *infoForm) cancelButton() sdl.FRect {
	return sdl.FRect{X: infoWinW/2 + 20, Y: float32(f.height() - infoFooterH + 15), W: 100, H: 36}
}

// inRect reports whether (x, y) is inside r, edges included.
func inRect(x, y float32, r sdl.FRect) bool {
	return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

// ── Inputs ───────────────────────────────────────────────────────────────────

// editingText reports whether typing goes into the focused widget.
func (f *infoForm) editingText() bool {
	return f.onField() &&
		(f.fields[f.focus].Type == FieldText || f.fields[f.focus].Type == FieldNumber)
}

func (f *infoForm) moveFocus(delta int) { f.focus = stepFocus(f.tabOrder, f.focus, delta) }

// operate applies the keyboard to the focused widget: the next or previous
// option of a select, the other state of a checkbox.
func (f *infoForm) operate(delta int) {
	if f.onField() {
		fl := f.fields[f.focus]
		f.values[fl.Name] = cycleValue(fl, f.values[fl.Name], delta)
	}
}

// validate checks all FieldNumber fields and reports whether all pass.
func (f *infoForm) validate() bool {
	f.invalid = map[string]bool{}
	for _, fl := range f.fields {
		if fl.Type == FieldNumber {
			v := strings.TrimSpace(f.values[fl.Name])
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || n <= 0 {
				f.invalid[fl.Name] = true
			}
		}
	}
	return len(f.invalid) == 0
}

// submit is formSubmit when the values validate, formContinue otherwise (the
// invalid fields are then outlined in red).
func (f *infoForm) submit() formOutcome {
	if f.validate() {
		return formSubmit
	}
	return formContinue
}

// typeText appends text the user typed to the focused text field.
func (f *infoForm) typeText(text string) {
	if f.editingText() {
		name := f.fields[f.focus].Name
		f.values[name] += text
		delete(f.invalid, name)
	}
}

// key applies a key press.
func (f *infoForm) key(k sdl.Keycode, mod sdl.Keymod) formOutcome {
	switch k {
	case sdl.K_ESCAPE:
		return formCancel

	case sdl.K_RETURN, sdl.K_KP_ENTER:
		// Enter confirms from anywhere, except on a focused Cancel.
		if f.focus == f.focusCancel() {
			return formCancel
		}
		return f.submit()

	case sdl.K_BACKSPACE:
		if f.editingText() {
			name := f.fields[f.focus].Name
			s := f.values[name]
			if len(s) > 0 {
				_, size := utf8.DecodeLastRuneInString(s)
				f.values[name] = s[:len(s)-size]
			}
		}

	case sdl.K_TAB:
		if mod&sdl.KMOD_SHIFT != 0 {
			f.moveFocus(-1)
		} else {
			f.moveFocus(1)
		}

	case sdl.K_DOWN:
		f.moveFocus(1)

	case sdl.K_UP:
		f.moveFocus(-1)

	case sdl.K_RIGHT, sdl.K_LEFT:
		if f.onButton() { // the buttons sit side by side
			if f.focus == f.focusOK() {
				f.focus = f.focusCancel()
			} else {
				f.focus = f.focusOK()
			}
		} else if k == sdl.K_RIGHT {
			f.operate(1)
		} else {
			f.operate(-1)
		}

	case sdl.K_SPACE:
		// A space belongs to the text being typed; anywhere else it is the
		// usual "operate this widget" key. EVENT_TEXT_INPUT delivers the
		// character itself, so this only has to keep out of the way.
		switch {
		case f.focus == f.focusOK():
			return f.submit()
		case f.focus == f.focusCancel():
			return formCancel
		case !f.editingText():
			f.operate(1)
		}
	}
	return formContinue
}

// click applies a mouse click at (mx, my) in logical coordinates. A click
// anywhere moves the focus: to the widget hit, or to nothing.
func (f *infoForm) click(mx, my float32) formOutcome {
	// Click on a text field → focus it.
	f.focus = -1
	for ti, fi := range f.textIdx {
		if inRect(mx, my, f.textBox(ti)) {
			f.focus = fi
			break
		}
	}

	// Click on a checkbox → toggle it.
	for ci, fi := range f.checkIdx {
		hit := sdl.FRect{X: infoMargin, Y: f.cbY(ci), W: infoCheckHitW, H: infoCheckRowH}
		if inRect(mx, my, hit) {
			f.focus = fi
			name := f.fields[fi].Name
			if f.values[name] == "true" {
				f.values[name] = "false"
			} else {
				f.values[name] = "true"
			}
		}
	}

	// Click on a select option → select it.
	for si, fi := range f.selectIdx {
		fl := f.fields[fi]
		nOpts := len(fl.Options)
		if nOpts == 0 {
			continue
		}
		for oi, opt := range fl.Options {
			if inRect(mx, my, optionRect(f.selY(si), nOpts, oi)) {
				f.focus = fi
				f.values[fl.Name] = opt
			}
		}
	}

	if inRect(mx, my, f.okButton()) {
		if out := f.submit(); out == formSubmit {
			return out
		}
	}
	if inRect(mx, my, f.cancelButton()) {
		return formCancel
	}
	return formContinue
}

// event applies one SDL event. toLogical maps window coordinates to the
// logical ones the widgets are laid out in: they differ as soon as the output
// size differs from the dialog size (a KMSDRM console, a HiDPI panel), and the
// renderer knows the logical presentation, scale and viewport.
func (f *infoForm) event(ev *sdl.Event, toLogical func(x, y float32) (float32, float32)) formOutcome {
	switch ev.Type {
	case sdl.EVENT_QUIT:
		return formCancel
	case sdl.EVENT_MOUSE_BUTTON_DOWN:
		me := ev.MouseButtonEvent()
		mx, my := toLogical(me.X, me.Y)
		return f.click(mx, my)
	case sdl.EVENT_TEXT_INPUT:
		f.typeText(ev.TextInputEvent().Text)
	case sdl.EVENT_KEY_DOWN:
		ke := ev.KeyboardEvent()
		return f.key(ke.Key, ke.Mod)
	}
	return formContinue
}
