// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

// The revised adult "Reading the Mind in the Eyes" test
// (Baron-Cohen, Wheelwright, Hill, Raste & Plumb, 2001).
package main

import (
	"bytes"
	"embed"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/chrplr/goxpyriment/control"
	"github.com/chrplr/goxpyriment/stimuli"
)

//go:embed assets/*.png
var assets embed.FS

//go:embed items.csv
var itemsCSV []byte

//go:embed glossary.csv
var glossaryCSV []byte

const (
	screenW, screenH = 1024, 768

	boxW, boxH = 300, 56
	wordX      = 320
	wordY      = 200
	buttonY    = -320
)

// Positions of the four words, in the order of items.csv: top left, top right,
// bottom left, bottom right, as in the printed booklet. Keys 1-4 follow it.
var wordPos = [4][2]float32{{-wordX, wordY}, {wordX, wordY}, {-wordX, -wordY}, {wordX, -wordY}}

// item is one pair of eyes. Number 0 is the practice item.
type item struct {
	number  int
	words   [4]string
	correct string
}

type definition struct{ meaning, example string }

func loadItems() ([]item, error) {
	rows, err := csv.NewReader(bytes.NewReader(itemsCSV)).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("items.csv: %w", err)
	}
	var items []item
	for _, r := range rows[1:] {
		n, err := strconv.Atoi(r[0])
		if err != nil {
			return nil, fmt.Errorf("items.csv: item number %q: %w", r[0], err)
		}
		items = append(items, item{number: n, words: [4]string{r[1], r[2], r[3], r[4]}, correct: r[5]})
	}
	return items, nil
}

func loadGlossary() (map[string]definition, error) {
	rows, err := csv.NewReader(bytes.NewReader(glossaryCSV)).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("glossary.csv: %w", err)
	}
	g := make(map[string]definition)
	for _, r := range rows[1:] {
		g[r[0]] = definition{meaning: r[1], example: r[2]}
	}
	return g, nil
}

func imagePath(number int) string { return fmt.Sprintf("assets/item%02d.png", number) }

func inBox(x, y, cx, cy float32) bool {
	return x >= cx-boxW/2 && x <= cx+boxW/2 && y >= cy-boxH/2 && y <= cy+boxH/2
}

// hit is what a key press or a tap designates on the trial screen.
const (
	hitNone     = -1
	hitGlossary = 4 // 0-3 are the four words
)

func keyHit(key control.Keycode) int {
	switch key {
	case control.K_1, control.K_KP_1:
		return 0
	case control.K_2, control.K_KP_2:
		return 1
	case control.K_3, control.K_KP_3:
		return 2
	case control.K_4, control.K_KP_4:
		return 3
	case control.K_D:
		return hitGlossary
	}
	return hitNone
}

func tapHit(x, y float32) int {
	for i, p := range wordPos {
		if inBox(x, y, p[0], p[1]) {
			return i
		}
	}
	if inBox(x, y, 0, buttonY) {
		return hitGlossary
	}
	return hitNone
}

// waitInput blocks until a key press, a left click or a touch. isTap tells
// which; x and y are only meaningful for a tap. The auto-repeats of a held key
// are ignored: it would otherwise answer the following items by itself.
func waitInput(exp *control.Experiment) (key control.Keycode, x, y float32, isTap bool, ts uint64, err error) {
	for {
		repeat := false
		state := exp.PollEvents(func(ev control.Event) bool {
			if ev.Type == control.EVENT_KEY_DOWN && ev.KeyboardEvent().Repeat {
				repeat = true
			}
			return false
		})
		if state.QuitRequested {
			return 0, 0, 0, false, 0, control.EndLoop
		}
		if state.LastKey != 0 && !repeat {
			return state.LastKey, 0, 0, false, state.LastKeyTimestamp, nil
		}
		if state.TapSeen {
			x, y = exp.Screen.WindowToCenter(state.LastTapX, state.LastTapY)
			return 0, x, y, true, state.LastTapTimestamp, nil
		}
		time.Sleep(time.Millisecond)
	}
}

// trialScreen holds the stimuli of one trial, so that it can be redrawn after
// a look at the glossary.
type trialScreen struct{ visuals []stimuli.VisualStimulus }

func newTrialScreen(it item, image []byte) *trialScreen {
	header := "Practice"
	if it.number > 0 {
		header = fmt.Sprintf("%d / 36", it.number)
	}
	// The image has a white margin that reaches behind the word boxes, so it
	// is drawn first.
	s := &trialScreen{visuals: []stimuli.VisualStimulus{
		stimuli.NewPictureFromMemory(image, 0, 0),
		stimuli.NewTextLine(header, 0, 330, control.Black),
	}}
	button := func(label string, x, y float32) {
		s.visuals = append(s.visuals,
			stimuli.NewRectangle(x, y, boxW, boxH, control.LightGray),
			stimuli.NewTextLine(label, x, y, control.Black))
	}
	for i, p := range wordPos {
		button(fmt.Sprintf("%d.  %s", i+1, it.words[i]), p[0], p[1])
	}
	button("Definitions (D)", 0, buttonY)
	return s
}

// show draws the trial and returns the time it appeared on the screen.
func (s *trialScreen) show(exp *control.Experiment) (uint64, error) {
	if err := exp.Screen.Clear(); err != nil {
		return 0, err
	}
	for _, v := range s.visuals {
		if err := v.Draw(exp.Screen); err != nil {
			return 0, err
		}
	}
	return exp.Screen.FlipTS()
}

func (s *trialScreen) unload() {
	for _, v := range s.visuals {
		if u, ok := v.(interface{ Unload() error }); ok {
			_ = u.Unload()
		}
	}
}

func glossaryText(words [4]string, glossary map[string]definition) string {
	var b strings.Builder
	for _, w := range words {
		d, ok := glossary[w]
		if !ok {
			fmt.Fprintf(&b, "%s: no entry in the definition handout\n\n", strings.ToUpper(w))
			continue
		}
		fmt.Fprintf(&b, "%s: %s\n%s\n\n", strings.ToUpper(w), d.meaning, d.example)
	}
	b.WriteString("Press any key or click to return.")
	return b.String()
}

type answer struct {
	position    int // 0-3
	rtMs        int64
	sawGlossary bool
}

// runTrial waits, without time limit, for one of the four words to be chosen.
// The response time runs from the first appearance of the eyes, so it includes
// any time spent reading definitions.
func runTrial(exp *control.Experiment, it item, glossary map[string]definition) (answer, error) {
	var a answer
	image, err := assets.ReadFile(imagePath(it.number))
	if err != nil {
		return a, err
	}
	screen := newTrialScreen(it, image)
	defer screen.unload()

	// The words are touched directly: no on-screen response buttons on phones
	// (ShowInstructions leaves a "Space" one behind).
	exp.SetResponseKeys()
	exp.Keyboard.Clear()
	onset, err := screen.show(exp)
	if err != nil {
		return a, err
	}
	for {
		key, x, y, isTap, ts, err := waitInput(exp)
		if err != nil {
			return a, err
		}
		// Input made while the trial was still being prepared cannot be a
		// response to it.
		if ts < onset {
			continue
		}
		hit := keyHit(key)
		if isTap {
			hit = tapHit(x, y)
		}
		switch hit {
		case hitNone:
		case hitGlossary:
			a.sawGlossary = true
			box := exp.FittedTextBox(glossaryText(it.words, glossary))
			exp.Keyboard.Clear()
			err := exp.Show(box)
			if err == nil {
				_, _, _, _, _, err = waitInput(exp)
			}
			_ = box.Unload()
			if err != nil {
				return a, err
			}
			exp.Keyboard.Clear()
			if _, err := screen.show(exp); err != nil {
				return a, err
			}
		default:
			a.position = hit
			a.rtMs = int64(ts-onset) / 1_000_000
			return a, nil
		}
	}
}

const instructions = `For each set of eyes, choose which word best describes what the person in the picture is thinking or feeling.

You may feel that more than one word is applicable but please choose just one word, the word which you consider to be most suitable. Before making your choice, make sure that you have read all 4 words.

You should try to do the task as quickly as possible but you will not be timed.

Click on a word, or press its number (1-4). If you really don't know what a word means you can look it up: click "Definitions" or press D.

We start with one practice item.

Press SPACE to start.`

func main() {
	exp := control.NewExperimentFromFlags("Reading the Mind in the Eyes", control.White, control.Black, 28)
	defer exp.End()

	items, err := loadItems()
	if err != nil {
		exp.Fatal("%v", err)
	}
	glossary, err := loadGlossary()
	if err != nil {
		exp.Fatal("%v", err)
	}
	if err := exp.SetLogicalSize(screenW, screenH); err != nil {
		exp.Fatal("logical size: %v", err)
	}
	exp.AddDataVariableNames([]string{
		"item", "is_practice", "word1", "word2", "word3", "word4", "correct_word",
		"response", "response_position", "correct", "rt_ms", "glossary_opened",
	})

	err = exp.Run(func() error {
		if err := exp.ShowCursor(); err != nil {
			return err
		}
		if err := exp.ShowInstructions(instructions); err != nil {
			return err
		}
		score, total := 0, 0
		for _, it := range items {
			if err := exp.Blank(500); err != nil {
				return err
			}
			a, err := runTrial(exp, it, glossary)
			if err != nil {
				return err
			}
			response := it.words[a.position]
			correct := response == it.correct
			practice := it.number == 0
			exp.Data.Add(it.number, practice, it.words[0], it.words[1], it.words[2], it.words[3],
				it.correct, response, a.position+1, correct, a.rtMs, a.sawGlossary)
			if practice {
				if err := exp.ShowInstructions("The test begins now.\n\nPress SPACE to continue."); err != nil {
					return err
				}
				continue
			}
			total++
			if correct {
				score++
			}
		}
		if err := exp.ShowInstructions(fmt.Sprintf("Thank you.\n\nYour score: %d / %d\n\nOriginal research from https://www.autismresearchcentre.com/research/tests/\n\nPress SPACE to quit.", score, total)); err != nil {
			return err
		}
		return control.EndLoop
	})
	if err != nil && !control.IsEndLoop(err) {
		exp.Fatal("experiment error: %v", err)
	}
}
