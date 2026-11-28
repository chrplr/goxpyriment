// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"testing"

	"github.com/Zyko0/go-sdl3/sdl"
)

// endExitCode runs a deferred End the way a program's main does, after body,
// and returns the code End exited with (-1: it did not exit). A panic that
// escapes End is returned as well.
func endExitCode(t *testing.T, exp *Experiment, body func()) (code int, escaped any) {
	t.Helper()
	defer stubQuit()()
	oldExit := osExit
	defer func() { osExit = oldExit }()
	code = -1
	osExit = func(c int) { code = c }
	func() {
		defer func() { escaped = recover() }()
		defer exp.End()
		body()
	}()
	return code, escaped
}

func TestEndExitCode(t *testing.T) {
	stop := func() { panic(exitPanic{err: sdl.EndLoop}) }
	finish := func(exp *Experiment) func() { return func() { exp.Done() } }
	for _, tc := range []struct {
		name          string
		reportStopped bool
		body          func(exp *Experiment) func()
		want          int
	}{
		// Without ReportStopped nothing changes: End never exits.
		{"off, stopped", false, func(*Experiment) func() { return stop }, -1},
		{"off, returned", false, func(*Experiment) func() { return func() {} }, -1},
		// A stop before Done, through the sentinel or a plain return.
		{"stopped by the sentinel", true, func(*Experiment) func() { return stop }, ExitStopped},
		{"returned before Done", true, func(*Experiment) func() { return func() {} }, ExitStopped},
		// Done, then the run ended: complete, even if the closing screen was
		// left with ESC (the sentinel after Done).
		{"done", true, finish, -1},
		{"ESC after Done", true, func(exp *Experiment) func() {
			return func() { exp.Done(); stop() }
		}, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exp := &Experiment{ReportStopped: tc.reportStopped}
			code, escaped := endExitCode(t, exp, tc.body(exp))
			if escaped != nil {
				t.Fatalf("panic escaped End: %v", escaped)
			}
			if code != tc.want {
				t.Errorf("End exited with %d, want %d (-1: no exit)", code, tc.want)
			}
		})
	}
}

// TestEndExitCodeLeavesCrashes checks that a crash still reaches the top of
// the program, to exit with 2 and its stack trace, instead of being turned into
// ExitStopped.
func TestEndExitCodeLeavesCrashes(t *testing.T) {
	exp := &Experiment{ReportStopped: true}
	code, escaped := endExitCode(t, exp, func() { panic("boom") })
	if escaped != "boom" {
		t.Errorf("panic = %v, want boom", escaped)
	}
	if code != -1 {
		t.Errorf("End exited with %d on a crash", code)
	}
}

// TestEndExitCodeLeavesFatal checks that End called by Fatal does not exit, so
// that log.Fatalf prints its message and exits with 1.
func TestEndExitCodeLeavesFatal(t *testing.T) {
	exp := &Experiment{ReportStopped: true, fatal: true}
	if code, _ := endExitCode(t, exp, func() {}); code != -1 {
		t.Errorf("End exited with %d when called by Fatal", code)
	}
}

func TestStoppedExitCode(t *testing.T) {
	exp := &Experiment{ReportStopped: true}
	if got := exp.stoppedExitCode(); got != ExitStopped {
		t.Errorf("before Done: %d, want %d", got, ExitStopped)
	}
	exp.Done()
	if !exp.IsDone() {
		t.Error("IsDone false after Done")
	}
	if got := exp.stoppedExitCode(); got != 0 {
		t.Errorf("after Done: %d, want 0", got)
	}
}
