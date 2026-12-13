// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/Zyko0/go-sdl3/ttf"
)

// Painting of the participant-info dialog (state and geometry are in
// getinfo_form.go).

var (
	dlgColBg       = sdl.Color{R: 245, G: 245, B: 245, A: 255}
	dlgColBlack    = sdl.Color{R: 0, G: 0, B: 0, A: 255}
	dlgColWhite    = sdl.Color{R: 255, G: 255, B: 255, A: 255}
	dlgColFocus    = sdl.Color{R: 0, G: 100, B: 220, A: 255}
	dlgColBorder   = sdl.Color{R: 180, G: 180, B: 180, A: 255}
	dlgColBackdrop = sdl.Color{R: 60, G: 60, B: 65, A: 255} // around the dialog on a larger screen
	dlgColGreen    = sdl.Color{R: 0, G: 140, B: 0, A: 255}
	dlgColRed      = sdl.Color{R: 180, G: 0, B: 0, A: 255}
	dlgColCheck    = sdl.Color{R: 0, G: 150, B: 0, A: 255}
)

// infoPainter draws the dialog with one renderer and one font.
type infoPainter struct {
	r    *sdl.Renderer
	font *ttf.Font
}

func (p infoPainter) setColor(c sdl.Color) { p.r.SetDrawColor(c.R, c.G, c.B, c.A) }

func (p infoPainter) text(text string, x, y float32, color sdl.Color) {
	if text == "" {
		return
	}
	surf, err := p.font.RenderTextBlended(text, color)
	if err != nil || surf == nil {
		return
	}
	defer surf.Destroy()
	tex, err := p.r.CreateTextureFromSurface(surf)
	if err != nil {
		return
	}
	defer tex.Destroy()
	p.r.RenderTexture(tex, nil, &sdl.FRect{
		X: x, Y: y, W: float32(surf.W), H: float32(surf.H),
	})
}

// centered centres text in rect, shortening it with an ellipsis when it would
// not fit. A select row divides its width evenly among ALL its options (there
// is no wrapping), so a caller with many options, or long ones, used to get
// labels drawn straight over each other — unreadable, with no hint of what
// went wrong. Truncating makes the overflow visible instead.
func (p infoPainter) centered(text string, rect sdl.FRect, color sdl.Color) {
	tw, th, err := p.font.StringSize(text)
	if err != nil {
		return
	}
	if float32(tw) > rect.W {
		if text, tw, th = ellipsize(p.font, text, rect.W); text == "" {
			return
		}
	}
	p.text(text,
		rect.X+(rect.W-float32(tw))/2,
		rect.Y+(rect.H-float32(th))/2,
		color)
}

// caretBlinkMS is the caret's on (and off) time, as in most text boxes.
const caretBlinkMS = 530

// caretVisible reports whether the blinking caret is on, msSinceInput after
// the last key press: solid while typing, blinking once the typing stops.
func caretVisible(msSinceInput uint64) bool { return (msSinceInput/caretBlinkMS)%2 == 0 }

// draw paints one frame of the dialog and presents it. fillsOutput is false
// when the dialog is smaller than the output, which then gets a backdrop.
// caretOn draws the caret after the text of the focused text field: on a
// console with no pointer (KMS/DRM), it is how the participant sees where
// typing goes.
func (p infoPainter) draw(title string, f *infoForm, fillsOutput, caretOn bool) {
	r := p.r
	winH := f.height()

	// Clear ignores the viewport, so this paints the whole output: the
	// backdrop when the dialog is smaller than the screen, and the dialog's
	// own background when it is not.
	if fillsOutput {
		p.setColor(dlgColBg)
	} else {
		p.setColor(dlgColBackdrop)
	}
	r.Clear()
	if !fillsOutput {
		panel := sdl.FRect{X: 0, Y: 0, W: infoWinW, H: float32(winH)}
		p.setColor(dlgColBg)
		r.RenderFillRect(&panel)
		p.setColor(dlgColBorder)
		r.RenderRect(&panel)
	}

	// Title
	p.text(title, float32(infoMargin), 18, dlgColBlack)

	// Separator below title
	p.setColor(dlgColBorder)
	r.RenderLine(
		float32(infoMargin), float32(infoHeaderH-5),
		float32(infoWinW-infoMargin), float32(infoHeaderH-5),
	)

	// Text input fields
	for ti, fi := range f.textIdx {
		fl := f.fields[fi]
		box := f.textBox(ti)
		val := f.values[fl.Name]

		p.text(fl.Label+":", float32(infoMargin), box.Y-float32(infoLabelH)-2, dlgColBlack)

		p.setColor(dlgColWhite)
		r.RenderFillRect(&box)
		switch {
		case f.invalid[fl.Name]:
			p.setColor(dlgColRed)
		case f.focus == fi:
			p.setColor(dlgColFocus)
		default:
			p.setColor(dlgColBorder)
		}
		r.RenderRect(&box)

		// Truncate display if the value is very long.
		display := val
		if len(display) > 60 {
			display = "…" + display[len(display)-59:]
		}
		p.text(display, float32(infoMargin)+6, box.Y+4, dlgColBlack)

		if caretOn && f.focus == fi {
			x := float32(infoMargin) + 6
			if display != "" {
				if tw, _, err := p.font.StringSize(display); err == nil {
					x += float32(tw) + 1
				}
			}
			caret := sdl.FRect{X: x, Y: box.Y + 5, W: 2, H: infoBoxH - 10}
			p.setColor(dlgColBlack)
			r.RenderFillRect(&caret)
		}
	}

	// Select fields
	for si, fi := range f.selectIdx {
		fl := f.fields[fi]
		y := f.selY(si)
		nOpts := len(fl.Options)
		p.text(fl.Label+":", float32(infoMargin), y-float32(infoLabelH)-2, dlgColBlack)
		if f.focus == fi {
			// The row has the focus; the filled button inside it is the
			// current choice. Two different things, so two different marks.
			ring := sdl.FRect{X: float32(infoMargin) - 4, Y: y - 4,
				W: float32(infoBoxW) + 8, H: infoBoxH + 8}
			p.setColor(dlgColFocus)
			r.RenderRect(&ring)
		}
		for oi, opt := range fl.Options {
			btn := optionRect(y, nOpts, oi)
			selected := f.values[fl.Name] == opt
			if selected {
				p.setColor(dlgColFocus)
			} else {
				p.setColor(dlgColWhite)
			}
			r.RenderFillRect(&btn)
			p.setColor(dlgColBorder)
			r.RenderRect(&btn)
			tc := dlgColBlack
			if selected {
				tc = dlgColWhite
			}
			p.centered(opt, btn, tc)
		}
	}

	// Checkbox fields
	const cs float32 = 20 // checkbox square side length
	for ci, fi := range f.checkIdx {
		fl := f.fields[fi]
		y := f.cbY(ci)
		checked := f.values[fl.Name] == "true"

		box := sdl.FRect{X: float32(infoMargin), Y: y, W: cs, H: cs}
		p.setColor(dlgColWhite)
		r.RenderFillRect(&box)
		p.setColor(dlgColBlack)
		r.RenderRect(&box)
		if f.focus == fi {
			ring := sdl.FRect{X: float32(infoMargin) - 4, Y: y - 4, W: cs + 8, H: cs + 8}
			p.setColor(dlgColFocus)
			r.RenderRect(&ring)
		}
		if checked {
			mark := sdl.FRect{X: float32(infoMargin) + 4, Y: y + 4, W: cs - 8, H: cs - 8}
			p.setColor(dlgColCheck)
			r.RenderFillRect(&mark)
		}
		p.text(fl.Label, float32(infoMargin)+cs+10, y+1, dlgColBlack)
	}

	// Separator above buttons
	p.setColor(dlgColBorder)
	r.RenderLine(
		float32(infoMargin), float32(winH-infoFooterH+5),
		float32(infoWinW-infoMargin), float32(winH-infoFooterH+5),
	)

	// OK button (green)
	ok, cancel := f.okButton(), f.cancelButton()
	p.setColor(dlgColGreen)
	r.RenderFillRect(&ok)
	p.centered("Go!", ok, dlgColWhite)

	// Cancel button (red)
	p.setColor(dlgColRed)
	r.RenderFillRect(&cancel)
	p.centered("Cancel", cancel, dlgColWhite)

	// Focus outline around a button reached with Tab, as around the fields.
	for _, b := range []struct {
		focus int
		rect  sdl.FRect
	}{{f.focusOK(), ok}, {f.focusCancel(), cancel}} {
		if f.focus == b.focus {
			ring := sdl.FRect{X: b.rect.X - 4, Y: b.rect.Y - 4, W: b.rect.W + 8, H: b.rect.H + 8}
			p.setColor(dlgColFocus)
			r.RenderRect(&ring)
		}
	}

	r.Present()
}
