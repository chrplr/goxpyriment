// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"log"
	"strings"

	"github.com/chrplr/goxpyriment/apparatus"
	"github.com/chrplr/goxpyriment/design"
)

// finalizeData writes the end-time footer and flushes the data file exactly
// once, whether the experiment ends normally (End) or via the Ctrl-C/SIGTERM
// signal handler. The sync.Once guard prevents duplicate footer lines and a
// concurrent append to the output buffer from the two goroutines.
func (e *Experiment) finalizeData() {
	e.endOnce.Do(func() {
		if e.Data != nil {
			// On a browser crash (see platformHandleCrash), the buffered data is
			// partial and the participant has already been shown an error
			// overlay; skip the download so they are not handed a broken file.
			if e.crashed {
				return
			}
			if line := e.markerStatsLine(); line != "" {
				e.writeExperimentInfo(line)
			}
			if line := e.stopEventLog(); line != "" {
				e.writeExperimentInfo(line)
			}
			if line := apparatus.InputLagInfo(); line != "" {
				e.writeExperimentInfo(line)
			}
			e.Data.WriteEndTime()
			if err := e.Data.Finalize(); err != nil {
				log.Printf("Saving the results failed: %v", err)
				platformReportOutcome(false, "The results could not be sent to the server. "+
					"Your browser has downloaded them as a .zip file instead: please send that file to the experimenter.")
				return
			}
			log.Printf("Results saved in %s", platformDataDestination(e.Data))
			platformReportOutcome(true, "")
		}
	})
}

// ---------------------------------------------------------------------------
// Design delegation — thin wrappers forwarding to design.Experiment
// ---------------------------------------------------------------------------

// AddDataVariableNames registers column names for the experiment data file.
// It updates both the design metadata and the live DataFile (if already open).
func (e *Experiment) AddDataVariableNames(names []string) {
	e.Design.AddDataVariableNames(names)
	if e.Data != nil {
		e.Data.AddVariableNames(names)
	}
}

// AddBlock appends a trial block to the experiment design, optionally
// duplicating it `copies` times (useful for repeated-measures designs).
func (e *Experiment) AddBlock(b *design.Block, copies int) {
	e.Design.AddBlock(b, copies)
}

// AddExperimentInfo records a line of free-form session metadata (e.g. a
// protocol name, a parameter, a measured clock offset) in the session's
// -info.txt, as an "e <text>" comment line; "key: value" text then reads like
// the rest of the header. A line added before the data file exists is held
// and written by Initialize; one added later is written at once, so a line
// recorded mid-session (how far a run got, a drift measured at the end) sits
// where it happened, before the end time. The line is also kept in
// Design.ExperimentInfo.
func (e *Experiment) AddExperimentInfo(text string) {
	e.Design.AddExperimentInfo(text)
	if e.Data != nil {
		e.writeExperimentInfo(text)
	}
}

// writeExperimentInfo writes one AddExperimentInfo entry to the info file,
// one comment line per line of text so an embedded newline cannot produce an
// unprefixed line.
func (e *Experiment) writeExperimentInfo(text string) {
	for _, line := range strings.Split(text, "\n") {
		e.Data.WriteComment("e " + line)
	}
}

// writePendingExperimentInfo writes the AddExperimentInfo calls made before
// the data file existed. Called by Initialize once e.Data is set.
func (e *Experiment) writePendingExperimentInfo() {
	for _, text := range e.Design.ExperimentInfo {
		e.writeExperimentInfo(text)
	}
}

// ShuffleBlocks randomizes the presentation order of blocks.
func (e *Experiment) ShuffleBlocks() {
	e.Design.ShuffleBlocks()
}

// AddBWSFactor registers a between-subjects factor with the given condition levels.
// Use GetPermutedBWSFactorCondition to retrieve the condition assigned to the
// current subject (determined by the subject number via Latin-square permutation).
func (e *Experiment) AddBWSFactor(name string, conditions []interface{}) {
	e.Design.AddBWSFactor(name, conditions)
}

// GetPermutedBWSFactorCondition returns the condition assigned to the current
// subject for the named between-subjects factor, using the subject number to
// index into a Latin-square permutation of conditions. The subject ID must be a
// number: an ID such as "AB12" has no rank, and the program stops with an error
// rather than assign the conditions out of balance.
func (e *Experiment) GetPermutedBWSFactorCondition(name string) interface{} {
	return e.Design.GetPermutedBWSFactorCondition(name, e.SubjectNumber())
}

// Summary returns a human-readable summary of the experiment design,
// including block structure, trial counts, and factor definitions.
func (e *Experiment) Summary() string {
	return e.Design.Summary()
}
