// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/chrplr/goxpyriment/stimuli"
)

// The event log: a <data file>-events.csv written next to the data file while
// the session runs, one row per event, so that the whole sequence of a session
// — every frame presented, every TTL code, every key and button pressed or
// released — can be rebuilt afterwards, and survives a crash.
//
// The data file and the -info.txt are kept in memory and written when the
// session ends. They hold what a program chose to record: typically one row per
// trial, the first response of each, the onsets it measured. The event log
// records what happened, whether or not the program looked at it: a press
// thrown away by Keyboard.Clear, a key no response window accepted, the
// instruction screen, the fixation between trials. Its rows go to the file as
// they come (no fsync), so a killed process leaves every row up to its last
// event.
//
// Columns: t_ns,kind,code,detail.
//
//   - t_ns: SDL clock (sdl.TicksNS), in ns: the clock of ShowTS, FlipTS,
//     response timestamps and Marker.Fire, so a program's onsets and the
//     rows of the log compare directly.
//   - kind: flip, fire, key_down, key_up, pad_down, pad_up, joy_down, joy_up,
//     mouse_down, mouse_up, focus_lost, focus_gained, quit, or a kind a
//     program logs with LogEvent.
//   - code: for a flip, the code of the Marker.Arm that marked it (0: the
//     square only); empty when the flip was not marked. For a fire, the code.
//     Empty for input events. The code the program asked for: whether it was
//     written depends on the TTL output, which the -info.txt describes.
//   - detail: for a flip, what Show/ShowTS/ShowFrames presented ("text: ...",
//     "picture: file.png", the stimulus type) on its first frame, "blank" for
//     Blank and BlankFrames, or what the program named with LabelNextFlip;
//     empty for the frames that follow. For keys, the key name ("a", "space",
//     "kp_1") and "repeat" for an auto-repeat. For buttons, the button and
//     the device.
//
// The rows are in the order the log received them, not sorted by t_ns. An
// input event carries its own timestamp, taken when the system saw the press,
// but SDL queues it — and the log sees it — only at the next event pump,
// typically once per frame: its row can follow a flip that came up to a frame
// after it. Sort by t_ns to read the session in time order. The resolution of
// input timestamps is the platform's: 1 ms under Wayland, whose compositor
// stamps events in ms.

// EventLogFlagName is the name of the flag NewExperimentFromFlags registers to
// turn the event log off (-event-log=false).
const EventLogFlagName = "event-log"

// eventQueueLen is the number of events that can wait for the writer. At 60
// frames a second plus input, the writer is never that far behind unless the
// disk stops; a full queue drops the event and counts it rather than block the
// thread that presents.
const eventQueueLen = 1 << 16

// eventLabelMax is the longest stimulus label written, in runes.
const eventLabelMax = 80

// eventRecord is one row of the event log.
type eventRecord struct {
	tNS     uint64
	kind    string
	code    int
	hasCode bool
	detail  string
}

// eventStream writes the event log. log may be called from any goroutine and
// from SDL's event watch; the flip fields are touched only by the thread that
// presents.
type eventStream struct {
	path string

	mu     sync.RWMutex // guards closed against a send on a closed ch
	closed bool
	ch     chan eventRecord
	done   chan struct{}
	out    io.WriteCloser

	rows     atomic.Uint64 // written
	dropped  atomic.Uint64 // lost to a full queue
	writeErr error         // the writer's first error; read after done

	// Flip thread only.
	label    string
	hasLabel bool
}

// openEventStream creates the file at path and starts writing to it.
func openEventStream(path string) (*eventStream, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("control: creating the event log: %w", err)
	}
	return newEventStream(path, f), nil
}

// newEventStream writes the header to out and starts the writer.
func newEventStream(path string, out io.WriteCloser) *eventStream {
	s := &eventStream{
		path: path,
		ch:   make(chan eventRecord, eventQueueLen),
		done: make(chan struct{}),
		out:  out,
	}
	go s.write()
	return s
}

// write is the writer goroutine: it writes each record as a CSV row, and
// flushes whenever the queue is empty, so that a row reaches the file at once
// unless more are already waiting.
func (s *eventStream) write() {
	defer close(s.done)
	cw := csv.NewWriter(bufio.NewWriter(s.out))
	fail := func(err error) {
		if err != nil && s.writeErr == nil {
			s.writeErr = err
		}
	}
	fail(cw.Write([]string{"t_ns", "kind", "code", "detail"}))
	cw.Flush()
	fail(cw.Error())
	row := make([]string, 4)
	for r := range s.ch {
		row[0] = strconv.FormatUint(r.tNS, 10)
		row[1] = r.kind
		row[2] = ""
		if r.hasCode {
			row[2] = strconv.Itoa(r.code)
		}
		row[3] = r.detail
		if err := cw.Write(row); err != nil {
			fail(err)
			continue
		}
		s.rows.Add(1)
		if len(s.ch) == 0 {
			cw.Flush()
			fail(cw.Error())
		}
	}
	cw.Flush()
	fail(cw.Error())
}

// log queues r, or counts it as dropped when the queue is full. It never
// blocks, and does nothing once the stream is closed. Safe on any goroutine.
func (s *eventStream) log(r eventRecord) {
	if s == nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- r:
	default:
		s.dropped.Add(1)
	}
}

// close stops the stream, waits for the writer to write what is queued, and
// closes the file. It returns the rows written, the events dropped and the
// first error. Calling it again returns the same counts.
func (s *eventStream) close() (rows, dropped uint64, err error) {
	s.mu.Lock()
	first := !s.closed
	s.closed = true
	if first {
		close(s.ch)
	}
	s.mu.Unlock()
	<-s.done
	if first {
		if cerr := s.out.Close(); cerr != nil && s.writeErr == nil {
			s.writeErr = cerr
		}
	}
	return s.rows.Load(), s.dropped.Load(), s.writeErr
}

// setLabel sets the detail of the next flip's row. Flip thread only.
func (s *eventStream) setLabel(label string) {
	if s == nil {
		return
	}
	s.label, s.hasLabel = label, true
}

// flip logs a presented frame: its onset, the code it was marked with (when
// ok), and the label set since the last flip.
func (s *eventStream) flip(flipNS uint64, code byte, marked bool) {
	if s == nil {
		return
	}
	label := ""
	if s.hasLabel {
		label, s.label, s.hasLabel = s.label, "", false
	}
	s.log(eventRecord{tNS: flipNS, kind: "flip", code: int(code), hasCode: marked, detail: label})
}

// LogEvent writes a row to the session's event log (see EventLogFlagName):
// kind names the event ("t0", "trial_start", "go_signal", ...), tNS is its time
// on the SDL clock (TicksNS, the clock of ShowTS and of response timestamps; 0
// stands for now), code a TTL code or other number, or a negative value for
// none, and detail free text. It never blocks and is safe on any goroutine; it
// does nothing without an event log (-event-log=false, the browser build, or
// before Initialize). Use it for what the log cannot see by itself: the origin
// of a program's own time columns, a code written by another device, a phase
// that presents nothing.
func (e *Experiment) LogEvent(kind string, tNS uint64, code int, detail string) {
	if e == nil || e.events == nil {
		return
	}
	if tNS == 0 {
		tNS = TicksNS()
	}
	e.events.log(eventRecord{tNS: tNS, kind: kind, code: code, hasCode: code >= 0, detail: detail})
}

// EventLogPath returns the path of the session's event log, "" when there is
// none.
func (e *Experiment) EventLogPath() string {
	if e == nil || e.events == nil {
		return ""
	}
	return e.events.path
}

// LabelNextFlip sets the detail of the next flip's row in the event log, for
// a program that draws its frames itself (Screen.Clear, Draw, Screen.FlipTS)
// rather than with Show, which labels its flips on its own. Call it before
// the flip, on the thread that presents, when what is drawn changes: the
// onset of a cue ("arrow_left") and its end ("fixation"), so that the frames
// that only hold a picture stay unlabelled. A later call before the same flip
// replaces the label. A no-op without an event log.
func (e *Experiment) LabelNextFlip(label string) {
	if e == nil {
		return
	}
	e.labelNextFlip(label)
}

// labelNextFlip gives the next flip's row the label.
func (e *Experiment) labelNextFlip(label string) {
	if e.events != nil {
		e.events.setLabel(label)
	}
}

// stimulusLabel describes v for the event log: the text of a text stimulus,
// the file of a picture, else its String method, else its type name.
func stimulusLabel(v stimuli.VisualStimulus) string {
	switch s := v.(type) {
	case nil:
		return ""
	case *stimuli.TextBox:
		return "text: " + oneLine(s.Text)
	case *stimuli.TextLine:
		return "text: " + oneLine(s.Text)
	case *stimuli.Picture:
		if s.FilePath != "" {
			return "picture: " + filepath.Base(s.FilePath)
		}
		return "picture"
	case fmt.Stringer:
		return oneLine(s.String())
	}
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Name()
}

// oneLine joins the lines of text with " / ", drops blank ones, and cuts the
// result to eventLabelMax runes.
func oneLine(text string) string {
	var parts []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			parts = append(parts, l)
		}
	}
	s := strings.Join(parts, " / ")
	if utf8.RuneCountInString(s) > eventLabelMax {
		r := []rune(s)
		s = string(r[:eventLabelMax-1]) + "…"
	}
	return s
}

// startEventLog opens the event log next to the data file and hooks it to the
// screen's flips, the marker's fires and SDL's input events. It does nothing
// with NoEventLog, in the browser, or without a data file.
func (e *Experiment) startEventLog() error {
	if e.NoEventLog || !eventLogSupported || e.Data == nil || e.Data.FullPath == "" {
		return nil
	}
	path := strings.TrimSuffix(e.Data.FullPath, ".csv") + "-events.csv"
	s, err := openEventStream(path)
	if err != nil {
		return err
	}
	if err := startInputWatch(s); err != nil {
		s.close()
		return err
	}
	e.events = s
	if e.Screen != nil {
		m := e.Marker
		e.Screen.SetFlipHook(func(flipNS uint64) {
			code, marked := m.TakeNote()
			s.flip(flipNS, code, marked)
		})
	}
	e.Marker.SetFireHook(func(code byte, ns uint64, written bool) {
		detail := ""
		if !written {
			detail = "not written"
		}
		s.log(eventRecord{tNS: ns, kind: "fire", code: int(code), hasCode: true, detail: detail})
	})
	e.AddExperimentInfo("event log: " + path)
	e.AddExperimentInfo("event log: one row per frame presented (kind flip; code = the code it was marked with), " +
		"TTL code written outside a flip (fire), key, gamepad, joystick and mouse button press and release, " +
		"focus change and quit, and LogEvent call; t_ns on the SDL clock (TicksNS), the clock of ShowTS, " +
		"response timestamps and the *_ns values of this file")
	return nil
}

// stopEventLog unhooks and closes the event log, and returns the line for the
// -info.txt ("" without a log). It calls nothing in SDL, so finalizeData may
// call it from the signal handler's goroutine; End removes the watch itself.
func (e *Experiment) stopEventLog() string {
	s := e.events
	if s == nil {
		return ""
	}
	// The flip hook stays: it belongs to the thread that presents, and a
	// closed stream ignores what it sends.
	detachInputWatch(s)
	e.Marker.SetFireHook(nil)
	rows, dropped, err := s.close()
	line := fmt.Sprintf("event log stats: rows=%d dropped=%d", rows, dropped)
	if err != nil {
		line += fmt.Sprintf(" error=%v", err)
		log.Printf("event log %s: %v", s.path, err)
	}
	if dropped > 0 {
		log.Printf("WARNING: event log: %d events dropped (the writer fell behind)", dropped)
	}
	return line
}
