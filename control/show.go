// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"fmt"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/Zyko0/go-sdl3/ttf"
	"github.com/chrplr/goxpyriment/assets_embed"
	"github.com/chrplr/goxpyriment/results"
	"github.com/chrplr/goxpyriment/stimuli"
)

// Show presents a visual stimulus on the experiment screen, clearing it first
// and flipping the backbuffer afterwards. It is a convenience wrapper around
// ShowTS for the common case where the onset timestamp is not needed:
//
//	exp.Show(stim)   // clear + draw + flip, no timing
//
// If the user requests to exit during presentation, this method will panic
// with an internal sentinel to abort the experiment loop gracefully.
func (e *Experiment) Show(v stimuli.VisualStimulus) error {
	_, err := e.ShowTS(v)
	return err
}

// ShowTS presents a visual stimulus (clear + draw + flip) and returns the
// SDL3 nanosecond timestamp captured immediately after the flip.
//
// The flip holds to the frame boundary (see Screen.Update), so consecutive
// ShowTS calls occupy exactly one display frame each even on drivers where
// SDL_RenderPresent does not block — unless an onset marker is armed (below).
//
// The timestamp is on the same clock as SDL3 event timestamps, so the
// reaction time from this stimulus onset is simply:
//
//	onset, _ := exp.ShowTS(stim)
//	key, keyTS, _ := exp.Keyboard.GetKeyEventTS(keys, -1)
//	rtNS := int64(keyTS - onset)
//
// When an onset marker with a photodiode square is armed (exp.Marker.Arm),
// ShowTS keeps v on screen, redrawing it, until the square has been white for
// its frames and black once (Frames+1 flips; 4 by default), so that a wait
// after ShowTS — which does not flip — cannot leave the square white. It still
// returns the timestamp of the first flip. Use ShowFrames for an exact number
// of frames.
func (e *Experiment) ShowTS(v stimuli.VisualStimulus) (uint64, error) {
	ts, err := e.showOnce(v)
	if err != nil {
		return 0, err
	}
	if err := e.completeMarker(func() error { return e.presentNoFlip(v) }); err != nil {
		return 0, fmt.Errorf("control.Experiment.ShowTS: %w", err)
	}
	return ts, nil
}

// presentNoFlip clears and draws v, turning the quit sentinel into the panic
// Run recovers, as ShowTS does.
//
// A quit already requested (ESC, window close, Ctrl-C) stops it before it
// draws; see quitPending.
func (e *Experiment) presentNoFlip(v stimuli.VisualStimulus) error {
	if e.quitPending() {
		panic(exitPanic{err: sdl.EndLoop})
	}
	if err := v.Present(e.Screen, true, false); err != nil {
		if IsEndLoop(err) {
			panic(exitPanic{err: err})
		}
		return fmt.Errorf("presenting stimulus: %w", err)
	}
	return nil
}

// showOnce is one clear + draw + flip: ShowTS without the marker hold.
func (e *Experiment) showOnce(v stimuli.VisualStimulus) (uint64, error) {
	return e.showFrame(v, true)
}

// showFrame is showOnce; label says whether the flip's row in the event log
// names v (the first frame of a presentation) or stays empty (the frames
// that hold it).
func (e *Experiment) showFrame(v stimuli.VisualStimulus, label bool) (uint64, error) {
	if err := e.presentNoFlip(v); err != nil {
		return 0, fmt.Errorf("control.Experiment.ShowTS: %w", err)
	}
	if label && e.events != nil {
		e.labelNextFlip(stimulusLabel(v))
	}
	ts, err := e.Screen.FlipTS()
	if err != nil {
		return 0, fmt.Errorf("control.Experiment.ShowTS: flipping display: %w", err)
	}
	return ts, nil
}

// ShowFrames presents a visual stimulus and holds it for exactly n display
// frames, returning the SDL3 nanosecond timestamp of the first flip — the
// stimulus onset.
//
// The stimulus is redrawn before every flip. That is not an optimisation
// detail but a requirement: SDL exposes no way to wait for a retrace without
// presenting, and a frame carrying no draw calls is not reliably scanned out
// under a compositor (see apparatus.Screen.fillWholeTarget). Redrawing also
// keeps the renderer's draw color consistent, which a "re-clear and flip" hold
// does not.
//
// Use it when the duration must be an exact number of frames:
//
//	onset, _ := exp.ShowFrames(stim, 10)   // 10 frames ≈ 166.5 ms at 60 Hz
//	exp.Screen.Clear()
//	offset, _ := exp.Screen.FlipTS()
//
// For a duration in milliseconds, use ShowTimed instead.
func (e *Experiment) ShowFrames(v stimuli.VisualStimulus, n int) (uint64, error) {
	if n < 1 {
		return 0, fmt.Errorf("control.Experiment.ShowFrames: n must be >= 1, got %d", n)
	}
	var onsetNS uint64
	for i := 0; i < n; i++ {
		// showFrame, not ShowTS: exactly n frames, marker or not. The event
		// log names v on the first frame only.
		ts, err := e.showFrame(v, i == 0)
		if err != nil {
			return 0, fmt.Errorf("control.Experiment.ShowFrames: frame %d: %w", i, err)
		}
		if i == 0 {
			onsetNS = ts
		}
	}
	return onsetNS, nil
}

// BlankFrames clears the screen and holds it blank for exactly n display
// frames, returning the SDL3 nanosecond timestamp of the first flip — the
// stimulus offset when it follows a ShowFrames.
//
// It is the frame-locked counterpart of Blank(ms), for inter-stimulus
// intervals that must be an exact number of frames. Every frame goes through
// Screen.Clear, so each one carries a real draw call (see ShowFrames).
func (e *Experiment) BlankFrames(n int) (uint64, error) {
	if n < 1 {
		return 0, fmt.Errorf("control.Experiment.BlankFrames: n must be >= 1, got %d", n)
	}
	if e.quitPending() {
		panic(exitPanic{err: sdl.EndLoop})
	}
	var offsetNS uint64
	for i := 0; i < n; i++ {
		if err := e.Screen.Clear(); err != nil {
			return 0, fmt.Errorf("control.Experiment.BlankFrames: frame %d: %w", i, err)
		}
		if i == 0 {
			e.labelNextFlip("blank")
		}
		ts, err := e.Screen.FlipTS()
		if err != nil {
			return 0, fmt.Errorf("control.Experiment.BlankFrames: frame %d: %w", i, err)
		}
		if i == 0 {
			offsetNS = ts
		}
	}
	return offsetNS, nil
}

// ShowTimed presents a visual stimulus (clear + draw + flip) and then waits
// for the given duration. It replaces the common two-line pattern:
//
//	exp.Show(stim)
//	exp.Wait(durationMs)
//
// The duration counts from the onset flip, so the frames an onset marker holds
// the stimulus for (see ShowTS) are part of it, not added to it.
func (e *Experiment) ShowTimed(v stimuli.VisualStimulus, durationMs int) error {
	onset, err := e.ShowTS(v)
	if err != nil {
		return fmt.Errorf("control.Experiment.ShowTimed: %w", err)
	}
	return e.Wait(remainingMs(durationMs, onset))
}

// remainingMs is what is left of durationMs since the flip at onsetNS.
func remainingMs(durationMs int, onsetNS uint64) int {
	elapsed := int((sdl.TicksNS() - onsetNS) / 1_000_000)
	if r := durationMs - elapsed; r > 0 {
		return r
	}
	return 0
}

// ShowAndGetRT presents a visual stimulus with hardware-precise onset timing,
// clears stale keyboard events, then waits for one of the given keys.
// It returns the keycode and the reaction time in milliseconds computed from
// the VSYNC flip timestamp.
//
// It replaces the common three-line pattern:
//
//	onset, _ := exp.ShowTS(stim)
//	key, eventTS, _ := exp.Keyboard.GetKeyEventTS(keys, timeoutMs)
//	rt := int64(eventTS-onset) / 1_000_000
//
// Pass timeoutMs = -1 for no timeout. On timeout, returns (0, 0, nil).
// On ESC or window-close, returns sdl.EndLoop.
func (e *Experiment) ShowAndGetRT(v stimuli.VisualStimulus, keys []Keycode, timeoutMs int) (Keycode, int64, error) {
	e.Keyboard.Clear()
	onsetNS, err := e.ShowTS(v)
	if err != nil {
		return 0, 0, fmt.Errorf("control.Experiment.ShowAndGetRT: %w", err)
	}
	key, eventTS, err := e.Keyboard.GetKeyEventTS(keys, timeoutMs)
	if err != nil {
		return key, 0, fmt.Errorf("control.Experiment.ShowAndGetRT: waiting for key: %w", err)
	}
	if key == 0 { // timeout
		return 0, 0, nil
	}
	return key, int64(eventTS-onsetNS) / 1_000_000, nil
}

// ShowEndMessage displays a centered completion message and waits for any key.
// It replaces the common end-of-experiment pattern:
//
//	box := stimuli.NewTextBox(message, width, control.Origin(), exp.ForegroundColor)
//	exp.Show(box)
//	exp.Keyboard.Wait()
func (e *Experiment) ShowEndMessage(message string) error {
	tb := e.FittedTextBox(message)
	defer tb.Unload()
	if err := e.Show(tb); err != nil {
		return fmt.Errorf("control.Experiment.ShowEndMessage: %w", err)
	}
	_, err := e.Keyboard.Wait()
	return err
}

// ShowInstructions displays a centered text block and waits for the
// participant to press the spacebar before returning. This replaces the
// common three-line pattern:
//
//	tb := stimuli.NewTextBox(text, width, control.Origin(), exp.ForegroundColor)
//	exp.Show(tb)
//	exp.Keyboard.WaitKey(control.K_SPACE)
//
// The block is laid out by FittedTextBox: wrapped to the drawing area and shrunk
// until it fits, so the line breaks written in the source survive on displays of
// any size and a long screen does not run off the bottom.
func (e *Experiment) ShowInstructions(text string) error {
	tb := e.FittedTextBox(text)
	defer tb.Unload()
	if err := e.Show(tb); err != nil {
		return fmt.Errorf("control.Experiment.ShowInstructions: %w", err)
	}
	return e.Keyboard.WaitKey(K_SPACE)
}

// Blank clears the screen and keeps it blank for the given number of
// milliseconds. It replaces the common three-line pattern:
//
//	exp.Screen.Clear()
//	exp.Screen.Update()
//	exp.Wait(ms)
//
// An armed onset marker is completed as in ShowTS, inside the ms.
func (e *Experiment) Blank(ms int) error {
	if err := e.Screen.Clear(); err != nil {
		return fmt.Errorf("control.Experiment.Blank: %w", err)
	}
	e.labelNextFlip("blank")
	onset, err := e.Screen.FlipTS()
	if err != nil {
		return fmt.Errorf("control.Experiment.Blank: %w", err)
	}
	if err := e.completeMarker(e.Screen.Clear); err != nil {
		return fmt.Errorf("control.Experiment.Blank: %w", err)
	}
	return e.Wait(remainingMs(ms, onset))
}

// ShowSplash displays a brief splash screen with the experiment name in the
// default font and "Goxpyriment <version>" in a smaller font below.
// When waitForKey is true, the screen stays up until any key is pressed.
// When waitForKey is false, it dismisses automatically after 5 seconds (or on
// any key). Non-fatal: errors during splash rendering are silently ignored so
// the experiment can continue.
func (e *Experiment) ShowSplash(waitForKey bool) error {
	if e.Screen == nil || e.DefaultFont == nil {
		return nil
	}
	smallSize := e.DefaultFontSize * 0.55
	if smallSize < 10 {
		smallSize = 10
	}
	ioStream, err := sdl.IOFromBytes(assets_embed.InconsolataFont)
	if err != nil {
		return nil
	}
	smallFont, err := ttf.OpenFontIO(ioStream, true, smallSize)
	if err != nil {
		return nil
	}
	defer smallFont.Close()
	subtitle := "Goxpyriment " + results.Version
	timeoutSec := 5.0
	if waitForKey {
		timeoutSec = 0
	}
	return stimuli.TwoLineSplash(e.Screen, assets_embed.IconPNG, e.DefaultFont, e.Name, smallFont, subtitle, timeoutSec, true)
}
