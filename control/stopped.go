// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

// The exit code of a run stopped before the end.
//
// ESC, a window close, Ctrl-C and SIGTERM all end a run through the sentinel
// sdl.EndLoop, and so does a run that went to the end: the Run callback returns
// EndLoop when it is done, since a nil would start it over. Both used to exit
// with 0, so a launcher (a session menu, a scheduler) could not tell a complete
// run from one the operator stopped.
//
// The library cannot work out which happened on its own. A quit is noticed in
// dozens of places (key, mouse and gamepad waits, menus, streams, video), and an
// ESC pressed on the closing "press any key" screen is a quit too, after a
// complete run. Only the program knows when its data is complete, so it says so
// with Done, and End reports a run that never got there.

import (
	"os"
	"runtime"
)

// ExitStopped is the exit code of a program run with ReportStopped that ended
// before it called Done. Go itself uses 1 (log.Fatal) and 2 (a panic, or a bad
// flag).
const ExitStopped = 3

// osExit is a test seam over os.Exit.
var osExit = os.Exit

// Done marks the run as complete: every trial has been run and recorded. Call
// it once the last trial is recorded and before any closing screen, so that an
// ESC pressed there does not count as a stop. It only matters with
// ReportStopped. It is safe to call from any goroutine, and more than once.
func (e *Experiment) Done() {
	e.done.Store(true)
}

// IsDone reports whether Done has been called.
func (e *Experiment) IsDone() bool {
	return e.done.Load()
}

// stoppedExitCode is the exit code End, and the signal handler, end the process
// with: ExitStopped for a run with ReportStopped that never reached Done, else
// 0. The browser has no exit code, so there it is always 0.
func (e *Experiment) stoppedExitCode() int {
	if runtime.GOOS == "js" || !e.ReportStopped || e.done.Load() {
		return 0
	}
	return ExitStopped
}
