// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

// demo_touch: tap the disc as fast as you can.
//
// A paradigm answered by touching the stimulus itself, for phones and tablets
// in the browser. It reads taps with exp.Touch, which hands back positions in
// stimulus coordinates and SDL event timestamps (the clock of ShowTS), and it
// turns the browser's response pad off so that the canvas gets the whole
// screen. On the desktop a left click counts as a tap.
package main

import (
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/chrplr/goxpyriment/control"
	"github.com/chrplr/goxpyriment/stimuli"
)

const (
	nTrials = 12
	radius  = 60 // drawing-space pixels
)

func main() {
	// No response buttons: the answer is a tap on the disc. ?touchpad=on in
	// the URL (or -touchpad on) still brings them back.
	control.SetTouchpadDefault("off")
	exp := control.NewExperimentFromFlags("Touch demo", control.Black, control.White, 32)
	defer exp.End()

	exp.AddDataVariableNames([]string{"trial", "target_x", "target_y", "tap_x", "tap_y", "distance", "hit", "rt"})
	rng := rand.New(rand.NewPCG(exp.Subject.Seed(), 1))

	w, h := exp.DrawArea()
	fix := stimuli.NewFixCross(30, 3, control.White)
	disc := stimuli.NewCircle(radius, control.RGB(250, 200, 40))

	err := exp.Run(func() error {
		intro := exp.FittedTextBox(fmt.Sprintf(
			"A yellow disc will appear somewhere on the screen.\n\n"+
				"Tap it (or click it) as fast as you can.\n\n%d trials.\n\nTap anywhere to start.", nTrials))
		if err := exp.Show(intro); err != nil {
			return err
		}
		if _, err := exp.Touch.GetTapTS(-1); err != nil {
			return err
		}

		for i := range nTrials {
			exp.Blank(500)
			exp.ShowTimed(fix, 400+rng.IntN(600))

			// Anywhere that keeps the whole disc on screen.
			x := (rng.Float32() - 0.5) * (w - 3*radius)
			y := (rng.Float32() - 0.5) * (h - 3*radius)
			disc.SetPosition(control.FPoint{X: x, Y: y})

			exp.Keyboard.Clear() // taps made before the disc are not answers
			onset, err := exp.ShowTS(disc)
			if err != nil {
				return err
			}
			tap, err := exp.Touch.GetTapTS(5000)
			if err != nil {
				return err
			}
			if tap.TimestampNS == 0 { // timeout
				exp.Data.Add(i, x, y, "", "", "", false, "")
				continue
			}
			dist := math.Hypot(float64(tap.X-x), float64(tap.Y-y))
			hit := dist <= radius*1.2
			rt := float64(int64(tap.TimestampNS-onset)) / 1e6
			exp.Data.Add(i, x, y, tap.X, tap.Y, fmt.Sprintf("%.1f", dist), hit, fmt.Sprintf("%.1f", rt))

			msg, col := fmt.Sprintf("%.0f ms", rt), control.White
			if !hit {
				msg, col = "missed", control.RGB(240, 90, 90)
			}
			exp.ShowTimed(stimuli.NewTextLine(msg, 0, 0, col), 600)
		}
		return control.EndLoop
	})
	if err != nil && !control.IsEndLoop(err) {
		exp.Fatal("experiment error: %v", err)
	}
}
