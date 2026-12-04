// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"bytes"
	"encoding/csv"
	"strings"
	"sync"
	"testing"

	"github.com/chrplr/goxpyriment/stimuli"
)

// bufCloser is an in-memory event log file.
type bufCloser struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
}

func (b *bufCloser) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *bufCloser) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

func (b *bufCloser) rows(t *testing.T) [][]string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	rows, err := csv.NewReader(bytes.NewReader(b.buf.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("the event log is not valid CSV: %v\n%s", err, b.buf.String())
	}
	return rows
}

// TestEventStreamWritesRows checks the header, the order of the rows, an
// empty code for "none", and a detail that needs quoting.
func TestEventStreamWritesRows(t *testing.T) {
	out := &bufCloser{}
	s := newEventStream("mem", out)
	s.log(eventRecord{tNS: 10, kind: "flip", code: 0, hasCode: true, detail: "text: a, \"b\""})
	s.log(eventRecord{tNS: 20, kind: "key_down", detail: "space"})
	s.log(eventRecord{tNS: 30, kind: "fire", code: 64, hasCode: true})
	rows, dropped, err := s.close()
	if err != nil || rows != 3 || dropped != 0 {
		t.Fatalf("close = %d rows, %d dropped, %v; want 3, 0, nil", rows, dropped, err)
	}
	if !out.closed {
		t.Error("the file was not closed")
	}
	want := [][]string{
		{"t_ns", "kind", "code", "detail"},
		{"10", "flip", "0", "text: a, \"b\""},
		{"20", "key_down", "", "space"},
		{"30", "fire", "64", ""},
	}
	got := out.rows(t)
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if strings.Join(got[i], "|") != strings.Join(want[i], "|") {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// blockingCloser holds every Write until release is closed.
type blockingCloser struct {
	bufCloser
	release chan struct{}
}

func (b *blockingCloser) Write(p []byte) (int, error) {
	<-b.release
	return b.bufCloser.Write(p)
}

// TestEventStreamDropsWhenFull checks that a writer that falls behind costs
// events, counted, and never blocks the caller.
func TestEventStreamDropsWhenFull(t *testing.T) {
	out := &blockingCloser{release: make(chan struct{})}
	s := newEventStream("mem", out)
	const n = eventQueueLen + 1000
	for i := range n {
		s.log(eventRecord{tNS: uint64(i), kind: "flip"})
	}
	close(out.release)
	rows, dropped, err := s.close()
	if err != nil {
		t.Fatal(err)
	}
	if dropped == 0 {
		t.Errorf("nothing dropped with %d events queued behind a stuck writer", n)
	}
	if rows+dropped != n {
		t.Errorf("%d written + %d dropped != %d logged", rows, dropped, n)
	}
	if got := len(out.rows(t)) - 1; uint64(got) != rows {
		t.Errorf("%d rows in the file, close reported %d", got, rows)
	}
}

// TestEventStreamIgnoresLogAfterClose checks that a late event (a watch or a
// goroutine still running at the end) neither panics nor reaches the file.
func TestEventStreamIgnoresLogAfterClose(t *testing.T) {
	out := &bufCloser{}
	s := newEventStream("mem", out)
	s.close()
	s.log(eventRecord{tNS: 1, kind: "late"})
	if rows, _, _ := s.close(); rows != 0 {
		t.Errorf("rows = %d after a log on a closed stream, want 0", rows)
	}
	if got := len(out.rows(t)); got != 1 {
		t.Errorf("%d lines in the file, want the header alone", got)
	}
}

// TestLogEventWithoutLog checks that LogEvent is a no-op without an event log.
func TestLogEventWithoutLog(t *testing.T) {
	var nilExp *Experiment
	nilExp.LogEvent("t0", 1, -1, "")
	(&Experiment{}).LogEvent("t0", 1, -1, "")
	if p := (&Experiment{}).EventLogPath(); p != "" {
		t.Errorf("EventLogPath = %q without a log", p)
	}
}

// TestLogEventCode checks that a negative code is written as none and that a
// zero time is replaced by the time of the call.
func TestLogEventCode(t *testing.T) {
	out := &bufCloser{}
	e := &Experiment{events: newEventStream("mem", out)}
	e.LogEvent("t0", 5, -1, "origin")
	e.LogEvent("go_signal", 6, 128, "g")
	e.events.close()
	got := out.rows(t)
	if len(got) != 3 || got[1][2] != "" || got[2][2] != "128" || got[1][0] != "5" {
		t.Errorf("rows = %q", got)
	}
}

// TestStimulusLabel checks what a flip's row says it presented.
func TestStimulusLabel(t *testing.T) {
	long := strings.Repeat("x", 200)
	tests := []struct {
		v    stimuli.VisualStimulus
		want string
	}{
		{&stimuli.TextBox{Text: "Waiting for 'g' press..."}, "text: Waiting for 'g' press..."},
		{&stimuli.TextBox{Text: "Line one\n\n  Line   two  \n"}, "text: Line one / Line two"},
		{&stimuli.TextLine{Text: "+"}, "text: +"},
		{&stimuli.Picture{FilePath: "/a/b/face01.png"}, "picture: face01.png"},
		{&stimuli.FixCross{}, "FixCross"},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := stimulusLabel(tt.v); got != tt.want {
			t.Errorf("stimulusLabel(%T) = %q, want %q", tt.v, got, tt.want)
		}
	}
	got := []rune(stimulusLabel(&stimuli.TextBox{Text: long}))
	if len(got) != len("text: ")+eventLabelMax || got[len(got)-1] != '…' {
		t.Errorf("a long text gives %d runes ending %q, want %d ending with an ellipsis",
			len(got), got[len(got)-1], len("text: ")+eventLabelMax)
	}
}
