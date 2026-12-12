// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package control

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/Zyko0/go-sdl3/ttf"
	"github.com/chrplr/goxpyriment/apparatus"
	"github.com/chrplr/goxpyriment/assets_embed"
	"github.com/chrplr/goxpyriment/clock"
	"github.com/chrplr/goxpyriment/config"
	"github.com/chrplr/goxpyriment/design"
	"github.com/chrplr/goxpyriment/results"
	"github.com/chrplr/goxpyriment/stimuli"
	"github.com/chrplr/goxpyriment/sysinfo"
)

// calibrationFrames is how many frames Initialize presents to measure the
// actual refresh rate. Enough for a stable median without a visible delay:
// 60 frames is one second at 60 Hz, half of that at 120 Hz.
const calibrationFrames = 60

// EventState provides a convenient summary of the last processed input events.
// It is updated by Experiment.PollEvents.
type EventState struct {
	LastKey                    sdl.Keycode
	LastMouseButton            uint32
	LastKeyTimestamp           uint64 // SDL3 event timestamp in nanoseconds (same clock as TicksNS)
	LastMouseTimestamp         uint64 // SDL3 event timestamp in nanoseconds
	LastKeyUp                  sdl.Keycode
	LastKeyUpTimestamp         uint64 // SDL3 event timestamp in nanoseconds for KEY_UP
	LastMouseButtonUp          uint32
	LastMouseButtonUpTimestamp uint64 // SDL3 event timestamp in nanoseconds for MOUSE_BUTTON_UP
	// The first tap of the cycle: a finger touching the screen, or a left
	// click that SDL did not synthesise from a finger. LastTapX/Y are window
	// coordinates (Screen.WindowToCenter converts them). Read by exp.Touch.
	TapSeen          bool
	LastTapX         float32
	LastTapY         float32
	LastTapTimestamp uint64 // SDL3 event timestamp in nanoseconds
	QuitRequested    bool
}

// ---------------------------------------------------------------------------
// Experiment — facade that ties together the subsystems of a running experiment
// ---------------------------------------------------------------------------

// Experiment manages the global state of a behavioral or psychophysics experiment.
// It owns the SDL window/renderer (`Screen`), input devices (`Keyboard`, `Mouse`),
// audio device/manager, and the `DataFile` used for logging responses.
//
// It acts as a **facade**: most of its methods are thin delegations to the
// focused subsystem packages (apparatus.Screen, apparatus.Keyboard, design.Experiment, etc.).
// This keeps the user-facing API simple while the real logic lives in each
// subsystem.
//
// Typical usage:
//
//	exp := control.NewExperiment("My Experiment", 1368, 1024, false)
//	if err := exp.Initialize(); err != nil { log.Fatal(err) }
//	defer exp.End()
//
//	err := exp.Run(func() error {
//		// draw stimuli using exp.Screen / stimuli package
//		// collect input via exp.Keyboard / exp.HandleEvents
//		// log responses via exp.Data.Add(...)
//		// return control.EndLoop to terminate the run loop
//		return control.EndLoop
//	})
//	if err != nil && !control.IsEndLoop(err) { log.Fatal(err) }
type Experiment struct {
	Name            string
	Design          *design.Experiment
	Screen          *apparatus.Screen
	Keyboard        *apparatus.Keyboard
	Mouse           *apparatus.Mouse
	Touch           *apparatus.Touch // taps on the screen, in stimulus coordinates
	Data            *results.DataFile
	Subject         results.Subject // participant ID: letters and digits (see results.ParseSubject)
	BackgroundColor sdl.Color
	ForegroundColor sdl.Color
	DefaultFontSize float32
	DefaultFont     *ttf.Font
	AudioDevice     sdl.AudioDeviceID
	Audio           *AudioManager
	WindowWidth     int
	WindowHeight    int
	Fullscreen      bool
	// ScreenNumber selects the target monitor (0 = primary display).
	// Set before calling Initialize(). Use control.ListDisplays() to
	// enumerate available displays.
	ScreenNumber    int
	OutputDirectory string
	// Info holds the key→value map returned by GetParticipantInfo, if called.
	Info map[string]string
	// CursorVisible controls whether the mouse pointer is shown over the
	// experiment window. The zero value is false, so Initialize() hides the
	// cursor: an experiment window is a stimulus surface and a stray pointer on
	// it is an unintended distractor.
	//
	// Set it to true before Initialize(), or call ShowCursor() after it, for
	// mouse-driven paradigms. ShowCursor and HideCursor keep this field in sync,
	// so it always reflects the current state.
	CursorVisible bool
	// GammaCorrector, when non-nil, is applied by CorrectColor.
	// Set via SetGamma or by assigning apparatus.NewGammaCorrector(...) directly.
	GammaCorrector *apparatus.GammaCorrector
	// Microphone, when non-nil, is the audio recording device opened by
	// OpenMicrophone. Closed automatically by End().
	Microphone *apparatus.Microphone
	// RealTimePriority is the SCHED_FIFO priority Initialize() asks the OS for,
	// or 0 to not ask at all. NewExperiment sets it to DefaultRealTimePriority.
	// It is only acted on under Linux; elsewhere it is ignored (see Initialize).
	//
	// It lives on the Experiment rather than inside NewExperimentFromFlags
	// because the elevation is not a property of how the program was launched.
	// It used to be requested only on the flag path, so a program built with
	// NewExperiment + Initialize ran at SCHED_OTHER while an otherwise identical
	// one built with NewExperimentFromFlags ran at SCHED_FIFO 50 — a difference
	// worth milliseconds on a loaded host, decided by which constructor the
	// author happened to pick, and invisible in the source. tests/Timing-Tests,
	// this project's own timing benchmark, was on the wrong side of it.
	//
	// Set it to 0 before Initialize() to decline — the escape hatch that
	// -no-realtime provides on the flag path, for programs that have no flags.
	// Under a debugger that matters: a breakpoint hit on a real-time thread can
	// leave the desktop unresponsive until the process is killed (see
	// docs/SettingPriorityUnderLinux.md).
	RealTimePriority int
	// CenterShiftX, CenterShiftY and Magnification are the display transform
	// Initialize sets (see apparatus.Screen.SetDisplayTransform): everything
	// drawn is magnified about the centre of the screen, then shifted by
	// (CenterShiftX, CenterShiftY) screen pixels, +Y up — for a display whose
	// centre is not where the participant looks. Magnification 0 means 1.
	// NewExperimentFromFlags fills them from -center-shift-x, -center-shift-y
	// and -magnification; otherwise set them before Initialize.
	CenterShiftX  float32
	CenterShiftY  float32
	Magnification float32
	// MarkerConfig chooses the onset marker Initialize sets up (photodiode
	// square, TTL output). NewExperimentFromFlags fills it from the flags
	// MarkerFlags registered; otherwise set it before Initialize.
	MarkerConfig MarkerConfig
	// ReportStopped makes End exit the process with ExitStopped (3) when the
	// program never called Done: the run was stopped before the end (ESC,
	// window close, Ctrl-C, SIGTERM), so a launcher can tell it from a run
	// that went to the end, which exits with 0. Off by default. See stopped.go.
	ReportStopped bool
	// Marker marks onsets for a recording: Arm(code) before a flip, Fire(code)
	// for an event with no flip. Never nil after Initialize — a marker that
	// does nothing when no photodiode or TTL was configured. See marker.go.
	Marker *apparatus.Marker
	// NoEventLog turns off the event log, the <data file>-events.csv that
	// Initialize opens next to the data file and that records every frame
	// presented, TTL code and key or button event of the session as it
	// happens (see eventstream.go). NewExperimentFromFlags sets it from
	// -event-log=false; otherwise set it before Initialize.
	NoEventLog bool

	events *eventStream // the event log; nil when there is none

	sdlLoader interface{ Unload() }
	imgLoader interface{ Unload() }
	ttfLoader interface{ Unload() }

	// fittedFonts holds the extra font sizes FittedTextBox has opened, keyed by
	// point size, so that fitting the same screen twice costs no new handles
	// and the caller never has to own a font. Closed by End().
	fittedFonts map[float32]*ttf.Font

	event    EventState
	quitFlag atomic.Int32 // set to 1 by signal handler goroutine; checked by pumpFrame
	endOnce  sync.Once    // guards finalizeData so the footer is written exactly once
	endDone  atomic.Bool  // End has run to completion; the signal handler then stands down
	crashed  bool         // set by platformHandleCrash (js) on an unrecovered panic; suppresses the partial-data download
	done     atomic.Bool  // set by Done: the run went to the end (see stopped.go)
	fatal    bool         // End was called by Fatal, which exits with its own code
}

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

// Do executes the given function on the current goroutine (which is the
// main SDL thread when called from inside exp.Run). It exists as a named
// wrapper so that code can be annotated as "this must run on the render
// thread" without needing a separate dispatch mechanism.
func (e *Experiment) Do(f func() error) error {
	return f()
}

// exitPanic is a internal sentinel used to abort the experiment loop
// gracefully (e.g. on ESC or window close) without requiring manual
// error propagation in every line of user code.
type exitPanic struct {
	err error
}

// NewExperiment creates a new Experiment instance with the requested logical
// window size, fullscreen flag, background/foreground colors, and default font size.
//
// If width and height are non‑zero, they define the logical coordinate space
// used for drawing (even if the physical window is scaled).
//
// If width == 0 and height == 0, the experiment will automatically switch to
// exclusive fullscreen at the current desktop resolution during Initialize().
func NewExperiment(name string, width, height int, fullscreen bool, bg, fg sdl.Color, defaultFontSize float32) *Experiment {
	return &Experiment{
		Name:            name,
		Design:          design.NewExperiment(name),
		BackgroundColor: bg,
		ForegroundColor: fg,
		DefaultFontSize: defaultFontSize,
		Subject:         results.NoSubject,
		WindowWidth:     width,
		WindowHeight:    height,
		Fullscreen:      fullscreen,
		OutputDirectory: "",
		// Requested by Initialize, not here: this is a constructor and filling a
		// struct should not change the calling thread's scheduling policy. See
		// the field's own comment.
		RealTimePriority: DefaultRealTimePriority,
	}
}

// DefaultRealTimePriority is the SCHED_FIFO priority requested at startup.
//
// 50 is the middle of the 1-99 range and matches the rtprio grant the setup in
// docs/SettingPriorityUnderLinux.md installs. Asking for more than the granted
// limit fails with the same error as having no grant at all, so the two numbers
// are kept equal deliberately.
const DefaultRealTimePriority = 50

// NewExperimentFromFlags creates and initializes an experiment using the
// standard command-line flags accepted by every goxpyriment program:
//
//   - `-w`    windowed mode: opens a 1024×768 window (or -resolution) instead of fullscreen
//   - `-resolution WxH`  fullscreen: switch the display to that mode (see
//     SetFullscreenResolution; fatal if the display has none); with -w: the
//     size of the window. Empty (the default): the display's current mode.
//   - `-d N`  display ID: open the window / fullscreen on monitor N (0 = primary; default -1 = primary)
//   - `-s N`  subject ID (default 0)
//   - `-config FILE`  TOML file setting the defaults of the flags (see below)
//
// Any extra flags the caller registered with the flag package before calling
// this function are parsed at the same time, so register experiment-specific
// flags first, then call NewExperimentFromFlags.
//
// # Configuration file
//
// -config names a TOML file whose keys set the flags not given on the command
// line, so that the settings of a lab (monitor, TTL device, response keys) are
// written once (see package config):
//
//	d = 1
//	ttl = "parallel:/dev/parport1"
//
//	[MEG-localizer]         # a table named after the program's executable
//	left-key = "b"          # (without .exe) applies to it alone, and
//	                        # overrides the top-level keys
//
// A top-level key that the program does not define is ignored, since it may be
// meant for another program; an unknown key in the program's own table, a
// subject ID (s), or a missing file is fatal. SetDefaultConfigFile sets the
// default of -config. The file and every value taken from it are recorded in
// the -info.txt ("config: ..." and "config flag: name=value") and printed on
// stderr. -h shows the built-in defaults, not those of the file.
//
// # Automatic session-setup dialog
//
// When -s is NOT given on the command line — for example when the binary is
// launched by double-clicking its icon — a small setup dialog opens so the
// experimenter can enter the subject code and confirm the monitor, windowed/
// fullscreen mode, and results folder. It seeds its defaults from any -w/-d
// that were passed and remembers the display/fullscreen/folder choices across
// sessions (the subject code is always asked fresh). The dialog is skipped when:
//
//   - -s N is passed (that value is used, no dialog — the historical behaviour);
//   - -headless is passed (field defaults are used with no window, for batch runs);
//   - the program already called GetParticipantInfo itself (no double dialog);
//   - running in a browser (GOOS=js), where flags come from the page URL's
//     query string instead (?s=3&w) and no dialog is possible.
//
// Cancelling or closing the dialog exits the program cleanly.
//
// Extra fields may be appended to that dialog, for a setting the experiment
// needs before it starts -- which protocol table to run, which response box is
// plugged in. They are collected with the rest and read back from exp.Info:
//
//	exp := control.NewExperimentFromFlags("MEG-localizer", bg, fg, 50,
//		control.InfoField{Name: "protocol", Label: "Protocol",
//			Type: control.FieldSelect, Options: names, Default: "demo"})
//	which := exp.Info["protocol"]   // "" when the dialog did not open
//
// An extra field whose Name matches one of the four built-in fields replaces
// it rather than adding a second row. Like every other value except the
// subject code, the choice is remembered across sessions. exp.Info is nil
// whenever the dialog is skipped (-s given, or a browser build), so a program
// still needs its own default -- normally a flag.
//
// The experiment is fully initialized (SDL, audio, font, data file) before
// being returned. If initialization fails the program exits via log.Fatal.
// The caller should defer exp.End() immediately after this call.
func NewExperimentFromFlags(name string, bg, fg sdl.Color, fontSize float32, extra ...InfoField) *Experiment {
	windowed := flag.Bool("w", false, "Windowed mode (1024×768 window, or -resolution, instead of fullscreen)")
	resolution := flag.String("resolution", "",
		"WIDTHxHEIGHT, e.g. 1920x1080: in fullscreen, switch the display to that mode (exclusive fullscreen; fatal if the display has no such mode); with -w, the window size. Empty = the display's current mode")
	display := flag.Int("d", -1, "Display ID: monitor index where the window/fullscreen will open (-1 = primary)")
	exclusive := flag.String("exclusive-fullscreen", "auto",
		"Fullscreen presentation: auto | on (exclusive, bypasses the compositor where possible) | off (fullscreen-desktop)")
	subject := flag.String("s", "", "Subject ID: "+results.SubjectRule+"; a number loses its leading zeros (007 is 7)")
	noRealtime := flag.Bool("no-realtime", false,
		"Do not request real-time scheduling priority (see -realtime-priority)")
	realtimePrio := flag.Int("realtime-priority", 50,
		"Real-time scheduling priority to request at startup (1-99); must not exceed the RLIMIT_RTPRIO granted to this user")
	shiftX := flag.Float64("center-shift-x", 0,
		"Shift everything drawn by this many screen pixels to the right (negative = left), for a display whose centre is off; the photodiode square stays put")
	shiftY := flag.Float64("center-shift-y", 0,
		"Shift everything drawn by this many screen pixels up (negative = down)")
	magnification := flag.Float64("magnification", 1,
		"Scale everything drawn about the centre of the screen by this factor (> 0), before -center-shift-x/-y")
	eventLog := flag.Bool(EventLogFlagName, true,
		"Write the event log, <data file>-events.csv: every frame presented, TTL code and key or button event, with its SDL time, as it happens; =false: none")
	touchpad := flag.String("touchpad", touchpadDefault,
		"Browser only: on-screen response buttons beside the stimulus, for phones and tablets: auto (on a touch device) | on | off")
	flag.String(config.FlagName, defaultConfigFile,
		"TOML file setting the defaults of these flags: keys are flag names, a [table] named after the program overrides the top-level keys; the command line wins")
	// In the browser (GOOS=js) there is no command line: synthesize os.Args
	// from the page URL's query string (?s=3&w) now that all flags exist.
	platformPrepareFlags()
	configInfo := parseFlags()

	// Detect whether -s was set explicitly: without it, the setup dialog asks
	// for the subject.
	sProvided := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "s" {
			sProvided = true
		}
	})
	subjectID := results.NoSubject
	if sProvided {
		id, err := results.ParseSubject(*subject)
		if err != nil {
			log.Fatalf("-s: %v", err)
		}
		subjectID = id
	}

	// Applies to the window created inside Initialize below, so it must be set
	// before then. A bad value is fatal rather than ignored: silently falling
	// back to "auto" would change what the session measures without saying so.
	policy, policyErr := ParseFullscreenPolicy(*exclusive)
	if policyErr != nil {
		log.Fatalf("-exclusive-fullscreen: %v", policyErr)
	}
	SetFullscreenPolicy(policy)
	if !(*magnification > 0) {
		log.Fatalf("-magnification: %v is not a positive number", *magnification)
	}
	touchMode, touchErr := apparatus.ParseTouchMode(*touchpad)
	if touchErr != nil {
		log.Fatalf("-touchpad: %v", touchErr)
	}
	apparatus.SetTouchMode(touchMode)
	resW, resH, resErr := ParseResolution(*resolution)
	if resErr != nil {
		log.Fatalf("-resolution: %v", resErr)
	}

	// Session settings, seeded from the command-line flags.
	windowedMode := *windowed
	screenNumber := 0
	if *display >= 0 {
		screenNumber = *display
	}
	outputDir := ""
	var info map[string]string

	// No subject ID on the command line (e.g. launched by clicking the icon):
	// pop the setup dialog. GetParticipantInfo handles its own SDL lifecycle and
	// self-skips under -headless (returning field defaults with no window), which
	// yields subject 0 exactly as before. In the browser the dialog cannot run
	// (platformInteractiveSetup is false there); URL parameters take its place.
	if !sProvided && !participantInfoCollected && platformInteractiveSetup() {
		fullscreenDefault := "true"
		if windowedMode {
			fullscreenDefault = "false"
		}
		fields := []InfoField{
			{Name: "subject_id", Label: "Subject ID"},
			{Name: "display_id", Label: "Display ID (0 = primary monitor)", Default: fmt.Sprintf("%d", screenNumber)},
			{Name: "fullscreen", Label: "Fullscreen mode", Default: fullscreenDefault, Type: FieldCheckbox},
			{Name: "output_dir", Label: "Results folder", Default: results.DefaultDataDir()},
		}
		// A caller's field replaces the built-in of the same name; anything
		// else is appended. Two rows keyed alike would both be drawn and the
		// last one silently win the value.
		for _, f := range extra {
			replaced := false
			for i := range fields {
				if fields[i].Name == f.Name {
					fields[i], replaced = f, true
					break
				}
			}
			if !replaced {
				fields = append(fields, f)
			}
		}
		gathered, err := GetParticipantInfo(name, fields)
		if errors.Is(err, ErrCancelled) {
			os.Exit(0)
		}
		if err != nil {
			log.Fatalf("session-setup dialog: %v", err)
		}
		info = gathered
		// An empty field (or -headless, which returns the defaults) is
		// subject 0, as before; anything else must be a valid ID, rather
		// than silently becoming subject 0.
		id, err := SubjectFromInfo(info)
		if err != nil {
			log.Fatalf("session-setup dialog: %v", err)
		}
		subjectID = id
		screenNumber = DisplayIDFromInfo(info)
		windowedMode = info["fullscreen"] != "true"
		outputDir = strings.TrimSpace(info["output_dir"])
	}
	// Still no subject ID, and no dialog to ask for one: a browser page served
	// by JATOS numbers the participant after its study result instead of
	// leaving everyone subject 0 (see platformDefaultSubjectID).
	if !sProvided && info == nil {
		if id, ok := platformDefaultSubjectID(); ok {
			subjectID = id
		}
	}

	// The dialog may have changed windowedMode, so the resolution is applied
	// only now: the window size when windowed, the display mode otherwise.
	width, height, fullscreen := 0, 0, true
	if windowedMode {
		width, height, fullscreen = 1024, 768, false
		if resW > 0 {
			width, height = resW, resH
		}
		SetFullscreenResolution(0, 0)
	} else {
		SetFullscreenResolution(resW, resH)
	}

	exp := NewExperiment(name, width, height, fullscreen, bg, fg, fontSize)
	exp.Subject = subjectID
	exp.ScreenNumber = screenNumber
	exp.CenterShiftX, exp.CenterShiftY = float32(*shiftX), float32(*shiftY)
	exp.Magnification = float32(*magnification)
	exp.NoEventLog = !*eventLog
	// The flags now only choose what Initialize asks for; the request itself is
	// made there, so both constructors take the same path.
	if *noRealtime {
		exp.RealTimePriority = 0
	} else {
		exp.RealTimePriority = *realtimePrio
	}
	if outputDir != "" {
		exp.SetOutputDirectory(outputDir)
	}
	if info != nil {
		exp.Info = info
	}
	if mc, ok := markerConfigFromFlags(); ok {
		exp.MarkerConfig = mc
	}
	for _, line := range configInfo {
		exp.AddExperimentInfo(line)
	}
	if err := exp.Initialize(); err != nil {
		log.Fatalf("failed to initialize experiment: %v", err)
	}
	// _ = exp.ShowSplash(true)
	return exp
}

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

// WaitAnyEventTS blocks until a matching input event arrives from any device
// and returns an InputEvent carrying the SDL3 hardware nanosecond timestamp.
//
// keys filters keyboard events: pass nil to accept any key.
// catchMouse controls whether mouse button presses are accepted.
// timeoutMS is the maximum wait in milliseconds; pass -1 for no timeout.
//
// On timeout, returns a zero InputEvent and nil error.
// On ESC or window-close, returns sdl.EndLoop.
//
// Because TimestampNS is on the same SDL3 nanosecond clock as ShowTS, reaction
// time is simply:
//
//	onset, _ := exp.ShowTS(stim)
//	ev, _ := exp.WaitAnyEventTS(keys, true, -1)
//	rtNS := int64(ev.TimestampNS - onset)
func (e *Experiment) WaitAnyEventTS(keys []sdl.Keycode, catchMouse bool, timeoutMS int) (apparatus.InputEvent, error) {
	start := sdl.Ticks()
	for {
		if timeoutMS >= 0 {
			if int(sdl.Ticks()-start) >= timeoutMS {
				return apparatus.InputEvent{}, nil
			}
		}

		state := e.PollEvents(nil)
		if state.QuitRequested {
			return apparatus.InputEvent{}, sdl.EndLoop
		}

		if state.LastKey != 0 {
			key := state.LastKey
			if key == sdl.K_ESCAPE {
				return apparatus.InputEvent{
					Device:      apparatus.DeviceKeyboard,
					Key:         sdl.K_ESCAPE,
					TimestampNS: state.LastKeyTimestamp,
				}, sdl.EndLoop
			}
			matched := keys == nil
			if !matched {
				for _, kc := range keys {
					if key == kc {
						matched = true
						break
					}
				}
			}
			if matched {
				return apparatus.InputEvent{
					Device:      apparatus.DeviceKeyboard,
					Key:         key,
					TimestampNS: state.LastKeyTimestamp,
				}, nil
			}
		}

		if catchMouse && state.LastMouseButton != 0 {
			return apparatus.InputEvent{
				Device:      apparatus.DeviceMouse,
				Button:      state.LastMouseButton,
				TimestampNS: state.LastMouseTimestamp,
			}, nil
		}

		time.Sleep(1 * time.Millisecond)
	}
}

// SetGamma installs a uniform inverse-gamma corrector on the experiment.
// Call once after Initialize(), before the trial loop.
// A gamma of 2.2 is typical for sRGB monitors.
//
// After calling SetGamma, pass all stimulus colors through CorrectColor so
// that linear luminance values are mapped to the physical digital values
// required by the monitor.
func (e *Experiment) SetGamma(gamma float64) {
	e.GammaCorrector = apparatus.NewGammaCorrectorUniform(gamma)
}

// CorrectColor applies the experiment's GammaCorrector (if set) to c and
// returns the corrected color. When GammaCorrector is nil (the default),
// c is returned unchanged, so callers can always call CorrectColor without
// first checking whether gamma correction is enabled.
func (e *Experiment) CorrectColor(c sdl.Color) sdl.Color {
	if e.GammaCorrector == nil {
		return c
	}
	return e.GammaCorrector.CorrectColor(c)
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

// ---------------------------------------------------------------------------
// Text blocks
// ---------------------------------------------------------------------------

// Layout of a full-screen block of text.
//
// textWrapFraction and textHeightFraction are the share of the drawing area a
// block may occupy; the remainder is the margin. MinTextFontSize is the point
// size below which text stops being readable across a testing room, and so the
// point at which a block that still does not fit is too long rather than too
// big.
const (
	textWrapFraction   = 0.92
	textHeightFraction = 0.90

	// MinTextFontSize is the floor FittedTextBox will not shrink past.
	MinTextFontSize = 11
)

// DrawArea returns the size of the coordinate space stimuli are drawn in.
//
// This is the logical resolution, which is what layout code wants: a position
// or a width computed against anything else lands somewhere other than where
// CenterToSDL puts it. For physical pixels — a degrees-of-visual-angle
// denominator, say — use Screen.Renderer.CurrentOutputSize().
func (e *Experiment) DrawArea() (w, h float32) {
	if e.Screen == nil {
		return 0, 0
	}
	if ls := e.Screen.LogicalSize; ls != nil {
		return ls.X, ls.Y
	}
	return float32(e.Screen.Width), float32(e.Screen.Height)
}

// fontAt returns the embedded font at the given point size, opening it once and
// keeping it for the life of the experiment. The handles are closed by End().
func (e *Experiment) fontAt(size float32) *ttf.Font {
	if font, ok := e.fittedFonts[size]; ok {
		return font
	}
	stream, err := sdl.IOFromBytes(assets_embed.InconsolataFont)
	if err != nil {
		return nil
	}
	font, err := ttf.OpenFontIO(stream, true, size)
	if err != nil {
		return nil
	}
	if e.fittedFonts == nil {
		e.fittedFonts = map[float32]*ttf.Font{}
	}
	e.fittedFonts[size] = font
	return font
}

// FittedTextBox returns a centered TextBox holding text, wrapped to the width
// of the drawing area and rendered at the largest point size — never above the
// experiment's default — at which the whole block fits on screen.
//
// It exists because the obvious formula does not work. Wrapping at a fixed
// fraction of the screen width converts a pixel width into a *column count*
// that depends on the display: at 28 pt in the default monospace font, 80 % of
// a 1024-pixel-wide screen is 48 characters and 80 % of a 1920-pixel one is 90.
// Instruction text hand-wrapped in the source at the usual 55–70 columns
// therefore survives on the author's screen and is re-broken on a narrower one,
// each over-long line becoming a full line plus a short orphan. Fitting the
// font to the text instead keeps the author's own line breaks on any display,
// and keeps a long block from running off the bottom edge unannounced.
//
// The font is owned by the experiment and closed by End(); the caller only has
// to Unload the box.
func (e *Experiment) FittedTextBox(text string) *stimuli.TextBox {
	areaW, areaH := e.DrawArea()
	wrap := int32(areaW * textWrapFraction)
	if wrap < 400 {
		wrap = 400
	}
	box := stimuli.NewTextBox(text, wrap, sdl.FPoint{}, e.ForegroundColor)
	if font := e.fitFont(text, areaW, areaH, wrap); font != nil {
		box.Font = font
	}
	return box
}

// keepBreaksFloor is how much smaller than the largest fitting size fitFont is
// willing to go in order to keep the line breaks the author wrote. A quarter
// covers the ordinary case — text hand-wrapped at 60-odd columns that a 28 pt
// font would re-break at 55 — while refusing the pathological one, a paragraph
// written as a single long line, where honouring "the author's breaks" would
// mean shrinking to nothing to avoid a wrap that was always intended.
const keepBreaksFloor = 0.75

// longestLine returns the width of the widest line of text as f would render
// it, ignoring wrapping. A block whose longest line fits the wrap width comes
// out with exactly the lines its author wrote.
func longestLine(f *ttf.Font, text string) float32 {
	var widest float32
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		w, _, err := f.StringSize(line)
		if err == nil && float32(w) > widest {
			widest = float32(w)
		}
	}
	return widest
}

// largestFitting returns the biggest point size between MinTextFontSize and the
// experiment's default at which ok holds, or 0 when it holds at none of them.
//
// ok has to be monotone — true at a size implies true at every smaller one —
// which both of fitFont's tests are: shrinking a font can only shrink what it
// draws.
func (e *Experiment) largestFitting(ok func(*ttf.Font) bool) float32 {
	lo, hi := float32(MinTextFontSize), e.DefaultFontSize
	if !ok(e.fontAt(lo)) {
		return 0
	}
	best := lo
	for hi-lo > 0.5 {
		mid := (lo + hi) / 2
		font := e.fontAt(mid)
		if font == nil {
			break
		}
		if ok(font) {
			best, lo = mid, mid
		} else {
			hi = mid
		}
	}
	return best
}

// fitFont picks the point size a block of text is rendered at. It returns nil
// when the experiment's default font is already the right answer, which leaves
// the TextBox to pick it up in the ordinary way.
//
// Two things have to be true of the result. The block must fit inside
// maxW x maxH — otherwise it runs off the screen, which nothing else checks.
// And, where the price is reasonable, every line the author wrote should still
// be one line: a font too large for the text turns each over-long line into a
// full line plus a short orphan, which is what makes a re-wrapped instruction
// screen look ragged.
func (e *Experiment) fitFont(text string, areaW, areaH float32, wrapWidth int32) *ttf.Font {
	// The extent is established by rendering and reading the surface back —
	// the same call the TextBox will make, so what is measured is what will be
	// drawn. ttf.StringSizeWrapped would be the cheaper way to ask, but the
	// go-sdl3 binding for it returns 0x0 with a nil error, which reads as "it
	// fits". Counting newlines and multiplying by a line height is no
	// substitute either: the rendered line height is not the point size, and a
	// line that wraps becomes two, so the block is taller than the text says.
	within := func(f *ttf.Font, maxH float32) bool {
		if f == nil {
			return false
		}
		f.SetWrapAlignment(ttf.HORIZONTAL_ALIGN_CENTER)
		surface, err := f.RenderTextBlendedWrapped(text, e.ForegroundColor, wrapWidth)
		if err != nil || surface == nil {
			return false
		}
		defer surface.Destroy()
		return float32(surface.W) <= areaW && float32(surface.H) <= maxH
	}

	// The block is fitted to a height that leaves a margin, but only failing to
	// fit the screen *itself* is worth telling the experimenter about.
	fits := func(f *ttf.Font) bool { return within(f, areaH*textHeightFraction) }
	keepsBreaks := func(f *ttf.Font) bool {
		return f != nil && fits(f) && longestLine(f, text) <= float32(wrapWidth)
	}

	if e.DefaultFont == nil {
		return nil
	}
	if keepsBreaks(e.DefaultFont) {
		return nil // the default font both fits and needs no re-wrapping
	}

	// Binary search rather than one guess scaled from the default size: a guess
	// undershoots badly, because shrinking the font also unwraps the long lines,
	// so the block shortens faster than the point size does. Halving the
	// interval converges in about five renders — a cost paid on the two or three
	// text screens of a session, never inside a trial loop.
	biggest := e.largestFitting(fits)
	if biggest == 0 {
		// No size leaves a margin. Give up the margin rather than the text, and
		// complain only if even that is not enough.
		floor := e.fontAt(MinTextFontSize)
		if !within(floor, areaH) {
			log.Printf("Warning: a text screen does not fit at %d pt and will be clipped; shorten it", MinTextFontSize)
		}
		return floor
	}
	if keep := e.largestFitting(keepsBreaks); keep >= biggest*keepBreaksFloor {
		return e.fontAt(keep)
	}

	// Re-wrapping is sometimes exactly what the author meant: a paragraph
	// written as one long line has no breaks worth keeping. If the default size
	// fits the screen, leave it be rather than shave it to whichever size the
	// search happened to stop at.
	if fits(e.DefaultFont) {
		return nil
	}
	return e.fontAt(biggest)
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

// quitPending reports whether a quit has already been requested: by the signal
// handler (Ctrl-C, SIGTERM), or by an ESC or window close that some earlier
// poll saw. QuitRequested is sticky — nothing resets it — so once it is set
// every key wait returns sdl.EndLoop at once.
//
// pumpFrame and every presentation helper consult it, so that the next Wait,
// Blank or Show ends the run. They used to look only for an ESC still held or
// a QUIT event still queued. An experiment that discarded a key wait's error —
// `key, rt, _ := exp.ShowAndGetRT(...)`, the documented skeleton — therefore
// carried on after ESC, every later wait returning at once, and wrote a junk
// row for every remaining trial.
func (e *Experiment) quitPending() bool {
	return e.quitFlag.Load() != 0 || e.event.QuitRequested
}

// pumpFrame pumps OS events for one frame: keeps the window responsive on all
// platforms (including Wayland), updates input-device state (mouse position,
// keyboard state), and checks for quit/ESC — all without dequeuing events, so
// keyboard/mouse events remain in the SDL queue for GetKeyEventTS to consume
// with their original hardware timestamps.
//
// Returns sdl.EndLoop if quit or ESC was detected, nil otherwise.
func (e *Experiment) pumpFrame() error {
	// Honor a quit already requested — by the signal handler, or by an ESC or
	// window close an earlier poll consumed — before issuing any SDL calls, so
	// a pending shutdown is detected even while SDL is mid-teardown (and so this
	// is checkable without a live SDL context).
	if e.quitPending() {
		return sdl.EndLoop
	}
	pumpEvents()
	if hasEvent(sdl.EVENT_QUIT) {
		return sdl.EndLoop
	}
	kbState := getKeyboardState()
	if len(kbState) > int(sdl.SCANCODE_ESCAPE) && kbState[sdl.SCANCODE_ESCAPE] {
		return sdl.EndLoop
	}
	return nil
}

// SDL seams for pumpFrame, swappable in unit tests that run Experiment.Run
// without a live SDL context (same pattern as pollEvent below).
var (
	pumpEvents       = sdl.PumpEvents
	hasEvent         = sdl.HasEvent
	getKeyboardState = sdl.GetKeyboardState
)

// SDL seams for End, so unit tests can exercise its panic backstop without a
// loaded SDL library (same pattern as the pump seams above).
var (
	ttfQuit = ttf.Quit
	sdlQuit = sdl.Quit
)

// Wait blocks for the given number of milliseconds while keeping the OS
// responsive by pumping SDL events each frame (see pumpFrame). If a quit
// request, quit event, or ESC key is detected during the wait, it panics with
// an internal sentinel so the run loop exits gracefully.
func (e *Experiment) Wait(ms int) error {
	start := getTicks()
	for {
		if elapsed := int(getTicks() - start); elapsed >= ms {
			return nil
		}
		if err := e.pumpFrame(); err != nil {
			panic(exitPanic{err: err})
		}
		clock.Wait(1)
	}
}

// SetOutputDirectory overrides the default folder used to store .csv result
// files. If not called, Initialize uses results.DefaultDataDir: the folder
// named by the environment variable GOXPY_DATA if it is set, else the folder
// results.DataFileDirectory ("goxpy_data") in the user's home directory.
func (e *Experiment) SetOutputDirectory(dir string) {
	e.OutputDirectory = dir
}

// Initialize loads the embedded SDL/TTF binaries, initializes SDL (video,
// events and audio), opens the default playback audio device, creates the
// main window/renderer (`apparatus.Screen`), and creates the default `DataFile`.
//
// It must be called exactly once before using the experiment, and `End`
// should be deferred immediately after successful initialization.
func (e *Experiment) Initialize() error {
	// Ask for real-time scheduling before anything timing-critical starts.
	//
	// Attempted by default rather than on request. There is no cost to trying:
	// if the privilege was never granted this fails and the run continues at
	// normal priority, exactly as it would have. Making it opt-in would mean the
	// common case -- launching by clicking the icon, where no chrt prefix is
	// possible -- silently gets the worse timing, which is the case that most
	// needs the help.
	//
	// Failure is reported and never fatal. An experiment that refused to run
	// because it could not get real-time priority would be worse than one that
	// runs slightly less precisely and says so. What it must not do is fail
	// silently: on a loaded host this is worth milliseconds, and the run's own
	// system report records what it ended up with (sysinfo.SchedulingInfo).
	//
	// It is here, and not in NewExperimentFromFlags where it used to live,
	// because every program reaches Initialize while only some are built from
	// flags. RealTimePriority carries the decision so the flag path keeps its
	// -no-realtime escape hatch and the plain path stops being a second, quieter
	// policy.
	//
	// The elevation is deliberately Linux-only (sysinfo/realtime_other.go),
	// because Windows priority classes and Darwin thread policies are not the
	// same guarantee. On those platforms the request is not made at all: it
	// would fail on every run, whatever the machine, so the failure message
	// carried no information -- and on Windows it was the only line printed to
	// a console window that otherwise had no reason to appear next to the
	// fullscreen experiment. The run's system report still records the
	// scheduling class actually obtained (sysinfo.SchedulingInfo).
	//
	// This runs on the main goroutine, which init() has locked to its OS thread,
	// so the elevation lands on the thread the experiment loop will use.
	//
	// Start collecting the host facts BEFORE elevating, and in the background.
	// sysinfo shells out to lspci, whose first call after boot takes ~2 s; run
	// here it overlaps SDL start-up and costs nothing by the time WriteHostInfo
	// reads it. Starting it before the elevation also keeps the fork off the
	// real-time policy, which Linux applies to the calling thread alone.
	sysinfo.PrimeHost()
	if e.RealTimePriority > 0 && runtime.GOOS == "linux" {
		if err := sysinfo.RaiseToRealTime(e.RealTimePriority); err != nil {
			log.Printf("real-time scheduling not obtained, continuing at normal priority: %v", err)
		}
	}

	// The onset marker's TTL device is opened before any window exists, so a
	// bad -ttl stops the program without a fullscreen window flashing up.
	markerOut, markerDesc, err := e.openMarkerOutput()
	if err != nil {
		return err
	}
	markerAttached := false
	defer func() {
		// Initialize failed after opening the device: release it, lines low.
		if !markerAttached && markerOut != nil {
			_ = markerOut.AllLow()
			_ = markerOut.Close()
		}
	}()

	// Reuse loaders cached by GetParticipantInfo (if it was called first) to
	// avoid loading a second copy of the SDL dylib on macOS, which triggers
	// duplicate Objective-C class registrations and a silent crash.
	cachedSDL, cachedTTF := consumeSharedLoaders()
	if cachedSDL != nil {
		e.sdlLoader = cachedSDL
	} else {
		e.sdlLoader = loadSDL()
	}
	// imgLoader has no shared counterpart: GetParticipantInfo does not use images.
	e.imgLoader = loadIMG()
	if cachedTTF != nil {
		e.ttfLoader = cachedTTF
	} else {
		e.ttfLoader = loadTTF()
	}

	if err := sdl.Init(platformSDLInitFlags()); err != nil {
		return fmt.Errorf("sdl.Init: %w", err)
	}

	if err := ttf.Init(); err != nil {
		return fmt.Errorf("ttf.Init: %w", err)
	}

	// If no explicit window size was provided, we use the autodetect mode (0,0)
	// which apparatus.NewScreen handles by using native resolution and high pixel density.
	if e.WindowWidth == 0 && e.WindowHeight == 0 {
		e.Fullscreen = true
	}

	// Apply audio buffer hint before opening the audio device.
	if pendingAudioSampleFrames > 0 {
		sdl.SetHint(sdl.HINT_AUDIO_DEVICE_SAMPLE_FRAMES, fmt.Sprintf("%d", pendingAudioSampleFrames))
	}

	if err := e.platformInitAudio(); err != nil {
		return fmt.Errorf("platformInitAudio: %w", err)
	}

	screen, err := apparatus.NewScreen(e.Name, e.WindowWidth, e.WindowHeight, e.BackgroundColor, e.Fullscreen, e.ScreenNumber)
	if err != nil {
		return fmt.Errorf("NewScreen: %w", err)
	}
	e.Screen = screen
	for _, line := range apparatus.BrowserLayoutInfo() {
		e.AddExperimentInfo(line)
	}
	if e.CenterShiftX != 0 || e.CenterShiftY != 0 || (e.Magnification != 0 && e.Magnification != 1) {
		mag := e.Magnification
		if mag == 0 {
			mag = 1
		}
		if err := screen.SetDisplayTransform(e.CenterShiftX, e.CenterShiftY, mag); err != nil {
			return fmt.Errorf("display transform: %w", err)
		}
	}
	e.Keyboard = &apparatus.Keyboard{
		PollKeys: func() (sdl.Keycode, bool) {
			state := e.PollEvents(nil)
			return state.LastKey, state.QuitRequested
		},
		PollKeysWithTS: func() (sdl.Keycode, uint64, bool) {
			state := e.PollEvents(nil)
			return state.LastKey, state.LastKeyTimestamp, state.QuitRequested
		},
		PollKeyUps: func() (sdl.Keycode, uint64, bool) {
			state := e.PollEvents(nil)
			return state.LastKeyUp, state.LastKeyUpTimestamp, state.QuitRequested
		},
	}
	// Hide the pointer by default: an experiment window is a stimulus surface,
	// and a stray cursor sitting on it is a distractor the experimenter did not
	// put there. apparatus.NewScreen deliberately shows the cursor (it also has
	// to install a cursor *shape*, which SDL does not supply on the KMS/DRM
	// backend), so this must come after the screen exists.
	//
	// Mouse-driven experiments opt back in with exp.ShowCursor() right after
	// Initialize. GetParticipantInfo is unaffected — it shows the cursor for the
	// lifetime of its own dialog window, whether it runs before or after this.
	if !e.CursorVisible {
		if err := e.HideCursor(); err != nil {
			// Non-fatal: a visible cursor is cosmetic, not a reason to abort a
			// session that is otherwise ready to run.
			log.Printf("Warning: could not hide the mouse cursor: %v", err)
		}
	}

	e.Mouse = &apparatus.Mouse{
		PollButtons: func() (uint32, bool) {
			state := e.PollEvents(nil)
			return state.LastMouseButton, state.QuitRequested
		},
		PollButtonsWithTS: func() (uint32, uint64, bool) {
			state := e.PollEvents(nil)
			return state.LastMouseButton, state.LastMouseTimestamp, state.QuitRequested
		},
		PollButtonUps: func() (uint32, uint64, bool) {
			state := e.PollEvents(nil)
			return state.LastMouseButtonUp, state.LastMouseButtonUpTimestamp, state.QuitRequested
		},
	}

	e.Touch = &apparatus.Touch{
		Screen: e.Screen,
		PollTaps: func() (float32, float32, uint64, bool, bool) {
			state := e.PollEvents(nil)
			return state.LastTapX, state.LastTapY, state.LastTapTimestamp, state.TapSeen, state.QuitRequested
		},
	}

	// Load default font if not already set
	if e.DefaultFont == nil {
		size := e.DefaultFontSize
		if size <= 0 {
			size = 32 // sensible library default
		}
		if err := e.LoadFontFromMemory(assets_embed.InconsolataFont, size); err != nil {
			// Non-fatal error, just warn
			log.Printf("Warning: failed to load default embedded font: %v", err)
		}
	}

	// Initialize DataFile
	outDir := e.OutputDirectory
	dataFile, err := results.NewDataFile(outDir, e.Subject, e.Name)
	if err != nil {
		return fmt.Errorf("control.Experiment: creating data file: %w", err)
	}
	e.Data = dataFile

	// Capture system metadata automatically so every data file has a complete
	// record of SDL, renderer, display, and audio configuration.
	sysInfo := e.Screen.GatherSystemInfo()

	// Measure the display before the experiment starts, and record it beside
	// the nominal rate. The two disagreeing is the single most useful signal
	// that a session's timing is not what the analysis will assume. The
	// calibration presents without pacing, so above nominal means the driver
	// is not blocking on VSYNC (presents return faster than the panel
	// refreshes), and below means frames are being dropped on the way to the
	// panel (a compositor throttling an unfocused window, typically). Costs
	// calibrationFrames refresh periods, on a screen that is still blank.
	if measured, err := e.Screen.CalibrateRefresh(calibrationFrames); err == nil && measured > 0 {
		sysInfo.MeasuredHz = float64(time.Second) / float64(measured)
		if sysInfo.NominalHz > 0 {
			if ratio := sysInfo.MeasuredHz / sysInfo.NominalHz; ratio < 0.9 || ratio > 1.1 {
				log.Printf("WARNING: measured refresh %.2f Hz differs from nominal %.2f Hz — "+
					"stimulus durations may not be what you asked for",
					sysInfo.MeasuredHz, sysInfo.NominalHz)
			}
		}
	}

	sysInfo.AudioDriver = sdl.GetCurrentAudioDriver()
	if e.AudioDevice != 0 {
		// WHICH device, not just which driver. The default playback device
		// follows the desktop's current selection, so two runs an hour apart can
		// go to different hardware with nothing in the data to say so — and the
		// difference is worth tens of milliseconds of audio latency. Diagnosed
		// 2026-08-17 on a machine whose USB interface was connected while the
		// desktop was still routing to the motherboard codec. Name() resolves a
		// logical device to the physical one behind it.
		if name, err := platformAudioDeviceName(e.AudioDevice); err == nil {
			sysInfo.AudioDevice = name
		}
		if spec, frames, err := e.AudioDevice.Format(); err == nil && spec != nil {
			sysInfo.AudioFreq = spec.Freq
			sysInfo.AudioChannels = spec.Channels
			sysInfo.AudioFrames = frames
			sysInfo.AudioFormat = spec.Format.Name()
		}
	}
	e.Data.WriteSystemInfo(sysInfo)
	e.Data.WriteHostInfo(sysinfo.Host())
	e.Data.WriteDisplayInfo(e.Screen.DisplayInfo())

	if len(e.Info) > 0 {
		e.Data.WriteParticipantInfo(e.Info)
	}
	e.writePendingExperimentInfo()

	if err := e.attachMarker(markerOut, markerDesc); err != nil {
		return err
	}
	markerAttached = true

	// The event log needs the data file's name, the screen and the marker.
	// Failing to open it does not stop the session, but says so in the -info.txt.
	if err := e.startEventLog(); err != nil {
		log.Printf("WARNING: no event log: %v", err)
		e.AddExperimentInfo(fmt.Sprintf("event log: none (%v)", err))
	}

	// Handle Ctrl-C and SIGTERM: set quit flag so pumpFrame exits Run() cleanly
	// on the main goroutine, where the deferred End saves the data. Never call
	// End()/sdl.Quit() from here — concurrent CGo calls from two OS threads
	// cause SIGSEGV.
	//
	// The data is saved here only as a fallback, if End has not run within 3 s
	// because the main goroutine is blocked outside Run() (e.g.
	// apparatus.Keyboard.Wait). It used to be saved here first, at the signal:
	// the main goroutine kept running meanwhile, so a trial finishing in that
	// window was added to the buffer after it had been flushed, and End, finding
	// the data already finalized, never wrote it — the last trial was lost — and
	// the two goroutines touched the buffer unsynchronised.
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		e.quitFlag.Store(1)
		time.Sleep(3 * time.Second)
		if e.endDone.Load() {
			return // End ran: data saved, lines low, nothing left to do here
		}
		// Last resort. finalizeData waits for one already in progress in End.
		e.finalizeData()
		// Lines low now: os.Exit skips the rest of End.
		if err := e.Marker.Close(); err != nil {
			log.Printf("onset marker: %v", err)
		}
		os.Exit(e.stoppedExitCode())
	}()

	return nil
}

// pollEvent and getTicks are test seams: indirection over sdl.PollEvent and
// sdl.Ticks so that event-loop and timing logic can be exercised without a live
// SDL context (which would crash in a headless CI environment). They are
// reassigned only by experiment_test.go, which restores them via defer. Do not
// mutate them in production code.
var pollEvent = sdl.PollEvent
var getTicks = sdl.Ticks

// ---------------------------------------------------------------------------
// Event handling
// ---------------------------------------------------------------------------

// PollEvents processes pending SDL events, updates the experiment's
// aggregate `EventState`, and optionally forwards each SDL event to the
// provided handler callback.
//
// The handler can return true to stop processing further events for this
// polling cycle. The returned `EventState` summarizes the first keyboard and
// mouse button event of the cycle and whether a quit/escape was requested.
//
// A cycle ends right after the first key or mouse-button event (down or up),
// leaving the rest of the queue for the next call. EventState has one slot per
// kind, and it used to drain the whole queue regardless, so a second key press
// in the same cycle was consumed and thrown away: with F and J accepted, a
// stray G followed by F lost the F, and the trial timed out or took a later key
// with the wrong RT. Other events (motion, window, text) are still drained in
// the same cycle; a handler sees every event exactly once, across calls.
//
// A Ctrl-C or SIGTERM caught by the signal handler is reported as
// QuitRequested, so key waits return sdl.EndLoop and End saves the data on
// this goroutine.
func (e *Experiment) PollEvents(handle func(ev sdl.Event) bool) EventState {
	// Reset transient state for this polling cycle.
	// QuitRequested is intentionally sticky: once ESC or window-close is
	// received, it stays true so the experiment can unwind gracefully.
	e.event.LastKey = 0
	e.event.LastKeyTimestamp = 0
	e.event.LastMouseButton = 0
	e.event.LastMouseTimestamp = 0
	e.event.LastKeyUp = 0
	e.event.LastKeyUpTimestamp = 0
	e.event.LastMouseButtonUp = 0
	e.event.LastMouseButtonUpTimestamp = 0
	e.event.TapSeen = false
	e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = 0, 0, 0

	if e.quitFlag.Load() != 0 {
		e.event.QuitRequested = true
	}

	var ev sdl.Event
	for pollEvent(&ev) {
		// Whether this event filled one of EventState's slots; the cycle ends
		// after it (see the doc comment). Each slot is empty when its event
		// arrives, because the cycle never runs past a filled one.
		filled := false
		switch ev.Type {
		case sdl.EVENT_QUIT:
			e.event.QuitRequested = true
		case sdl.EVENT_KEY_DOWN:
			ke := ev.KeyboardEvent()
			if ke.Key == sdl.K_ESCAPE {
				e.event.QuitRequested = true
			}
			e.event.LastKey = ke.Key
			e.event.LastKeyTimestamp = ke.Timestamp
			filled = true
		case sdl.EVENT_KEY_UP:
			ke := ev.KeyboardEvent()
			e.event.LastKeyUp = ke.Key
			e.event.LastKeyUpTimestamp = ke.Timestamp
			filled = true
		case sdl.EVENT_MOUSE_BUTTON_DOWN:
			me := ev.MouseButtonEvent()
			e.event.LastMouseButton = uint32(me.Button)
			e.event.LastMouseTimestamp = me.Timestamp
			if uint32(me.Button) == uint32(sdl.BUTTON_LEFT) && me.Which != apparatus.TouchMouseID {
				e.event.TapSeen = true
				e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = me.X, me.Y, me.Timestamp
			}
			filled = true
		case sdl.EVENT_FINGER_DOWN:
			fe := ev.TouchFingerEvent()
			x, y := e.fingerToWindow(fe.X, fe.Y)
			e.event.TapSeen = true
			e.event.LastTapX, e.event.LastTapY, e.event.LastTapTimestamp = x, y, fe.Timestamp
			filled = true
		case sdl.EVENT_MOUSE_BUTTON_UP:
			me := ev.MouseButtonEvent()
			e.event.LastMouseButtonUp = uint32(me.Button)
			e.event.LastMouseButtonUpTimestamp = me.Timestamp
			filled = true
		}

		if handle != nil {
			if stop := handle(ev); stop {
				break
			}
		}
		if filled {
			break
		}
	}

	return e.event
}

// HandleEvents is a convenience wrapper around PollEvents.
// It processes pending SDL events and returns:
//   - the first key pressed since the last call (0 if none),
//   - the first mouse button pressed (0 if none),
//   - sdl.EndLoop if a quit or ESC key was detected.
//
// This mirrors the higher‑level event interface of the original Expyriment.
func (e *Experiment) HandleEvents() (sdl.Keycode, uint32, error) {
	state := e.PollEvents(nil)
	if state.QuitRequested {
		return 0, 0, sdl.EndLoop
	}
	// Note: HandleEvents from logic thread will return the sticky key,
	// but it won't clear it. Users should prefer Keyboard.Wait() or similar.
	return state.LastKey, state.LastMouseButton, nil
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

// ---------------------------------------------------------------------------
// Screen / rendering delegation
// ---------------------------------------------------------------------------

// SetVSync toggles vertical synchronization on the screen.
// 1 to enable, 0 to disable.
func (e *Experiment) SetVSync(vsync int) error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.SetVSync(vsync)
	})
}

// SetLogicalSize sets a device-independent resolution for the experiment.
func (e *Experiment) SetLogicalSize(width, height int32) error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.SetLogicalSize(width, height)
	})
}

// Flip presents the backbuffer to the display using the experiment's screen.
// When VSync is enabled, this will typically block until the next vertical retrace.
func (e *Experiment) Flip() error {
	if e.Screen == nil {
		return nil
	}
	return e.Do(func() error {
		return e.Screen.Flip()
	})
}

// ---------------------------------------------------------------------------
// Font management
// ---------------------------------------------------------------------------

// LoadFont loads a TTF font from the specified path and sets it as the default for the experiment.
func (e *Experiment) LoadFont(path string, size float32) error {
	font, err := ttf.OpenFont(path, size)
	if err != nil {
		return fmt.Errorf("control.Experiment.LoadFont: %w", err)
	}
	e.DefaultFont = font
	if e.Screen != nil {
		e.Screen.DefaultFont = font
	}
	return nil
}

// LoadFontFromMemory loads a TTF font from a byte slice and sets it as the default.
func (e *Experiment) LoadFontFromMemory(data []byte, size float32) error {
	ioStream, err := sdl.IOFromBytes(data)
	if err != nil {
		return fmt.Errorf("control.Experiment.LoadFontFromMemory: %w", err)
	}
	// Note: OpenFontIO with closeio=true will close the IOStream
	font, err := ttf.OpenFontIO(ioStream, true, size)
	if err != nil {
		return fmt.Errorf("control.Experiment.LoadFontFromMemory: opening font: %w", err)
	}
	e.DefaultFont = font
	if e.Screen != nil {
		e.Screen.DefaultFont = font
	}
	return nil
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

// ---------------------------------------------------------------------------
// Lifecycle — cleanup and run loop
// ---------------------------------------------------------------------------

// End cleans up resources.
// OpenMicrophone opens an audio recording device and stores it in exp.Microphone.
// Pass nil for spec to use apparatus.DefaultRecordingSpec (F32LE mono 44100 Hz).
// Returns an error if no recording device is available or the device fails to open.
// The microphone is closed automatically by End().
func (e *Experiment) OpenMicrophone(spec *sdl.AudioSpec) error {
	mic, err := apparatus.NewMicrophone(spec)
	if err != nil {
		return fmt.Errorf("control.Experiment.OpenMicrophone: %w", err)
	}
	if e.Microphone != nil {
		e.Microphone.Close()
	}
	e.Microphone = mic
	return nil
}

// End releases everything the experiment holds — data file, font, screen, audio
// device, microphone, and the SDL/TTF libraries themselves. Defer it right after
// the experiment is created.
//
// End is also the backstop for the ESC/quit sentinel. Wait and ShowTS abort by
// panicking with the internal exitPanic value, which Run recovers; an experiment
// that does not wrap its logic in Run has nothing to catch it, and pressing ESC
// would surface as a crash. Since every experiment defers End, and a deferred
// function may call recover directly, absorbing the sentinel here makes ESC exit
// cleanly with or without Run.
//
// Any other panic is re-raised once the cleanup below has run, so genuine bugs
// still fail loudly. The re-raise costs the original stack trace — Go reports
// the panic as "[recovered]" and prints the frames of the re-panic instead —
// which is the same trade Run's recover has always made.
func (e *Experiment) End() {
	repanic := false
	if r := recover(); r != nil {
		if _, ok := r.(exitPanic); !ok && !e.platformHandleCrash(r) {
			// Not our sentinel, and no browser error overlay took charge of it:
			// let the real crash propagate, but only after cleanup has run.
			repanic = true
			defer panic(r)
		}
	}
	// Registered after the re-panic, so it runs first, once the cleanup below
	// is done: with ReportStopped, a run that never reached Done exits with
	// ExitStopped. Not on a crash (the panic exits with 2 and its message) nor
	// from Fatal (log.Fatalf exits with 1 and its message).
	defer func() {
		if !repanic && !e.fatal {
			if code := e.stoppedExitCode(); code != 0 {
				osExit(code)
			}
		}
	}()
	e.finalizeData()
	if err := e.Marker.Close(); err != nil {
		log.Printf("onset marker: %v", err)
	}
	if e.DefaultFont != nil {
		e.DefaultFont.Close()
	}
	for size, font := range e.fittedFonts {
		font.Close()
		delete(e.fittedFonts, size)
	}
	apparatus.RemoveResponsePad()
	if e.Screen != nil {
		e.Screen.Destroy()
	}
	if e.Audio != nil {
		e.Audio.Shutdown()
	}
	if e.AudioDevice != 0 {
		e.AudioDevice.Close()
	}
	if e.Microphone != nil {
		e.Microphone.Close()
	}
	removeInputWatch()
	ttfQuit()
	sdlQuit()
	if e.ttfLoader != nil {
		e.ttfLoader.Unload()
	}
	if e.imgLoader != nil {
		e.imgLoader.Unload()
	}
	if e.sdlLoader != nil {
		e.sdlLoader.Unload()
	}
	e.endDone.Store(true)
}

// Fatal cleans up SDL resources, then logs the formatted message and exits.
// Use this instead of log.Fatalf anywhere after exp.Initialize() succeeds, to
// ensure sdl.Quit() is called before the process exits.
func (e *Experiment) Fatal(format string, args ...any) {
	e.fatal = true
	e.End()
	log.Fatalf(format, args...)
}

// Run executes the main experiment logic inside SDL's run loop.
//
// Threading contract: SDL3 video, rendering, and event calls must all happen on
// a single OS thread (on macOS, the main thread). The logic callback therefore
// runs synchronously on the goroutine that calls Run — there is no goroutine
// dispatch. All SDL/stimulus/event work (exp.Screen.*, stim.Draw, exp.Show,
// keyboard/mouse polling, …) must stay on this goroutine; never issue it from a
// goroutine spawned by experiment code, or SDL will crash or corrupt state.
//
// The required thread pinning is provided by the go-sdl3 sdl package, whose
// init() calls runtime.LockOSThread() on the main goroutine at startup. We
// reassert it here (idempotent) so the invariant is visible and self-documented
// in this codebase rather than relying solely on a dependency's init side effect.
//
// This preserves compatibility with every example that calls exp.Screen.Clear(),
// stim.Draw(), and exp.Screen.Update() directly. To compose rendering steps
// before presenting, use exp.Screen methods directly; for the common
// clear+draw+flip case use exp.Show / exp.Blank.
//
// If the callback (or any Experiment method called from it) panics with an
// internal sentinel, Run will recover and return the original error.
func (e *Experiment) Run(logic func() error) error {
	// Pin this goroutine to its OS thread for the lifetime of the run loop so
	// every SDL call is issued from the same thread. See the threading contract
	// above. Idempotent with go-sdl3's own init-time LockOSThread.
	runtime.LockOSThread()
	return sdl.RunLoop(func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				if p, ok := r.(exitPanic); ok {
					err = p.err
				} else if e.platformHandleCrash(r) {
					// Browser only: an error overlay was shown and e.crashed set,
					// so swallow the panic and let the deferred End() run without
					// downloading partial data. On desktop this returns false and
					// the panic re-propagates with its stack trace, as before.
					err = fmt.Errorf("control.Experiment.Run: experiment crashed: %v", r)
				} else {
					panic(r)
				}
			}
		}()
		// Pump OS events every frame so the window stays responsive (Wayland,
		// X11, macOS) and input state is current, without draining the queue.
		if err := e.pumpFrame(); err != nil {
			return fmt.Errorf("control.Experiment.Run: %w", err)
		}
		return logic()
	})
}

// HideCursor hides the mouse cursor. Initialize() already does this, so it is
// only needed to hide the cursor again after a ShowCursor call.
func (e *Experiment) HideCursor() error {
	if err := sdl.HideCursor(); err != nil {
		return fmt.Errorf("control.Experiment.HideCursor: %w", err)
	}
	e.CursorVisible = false
	return nil
}

// ShowCursor makes the mouse cursor visible. Call it after Initialize() in
// mouse-driven paradigms — Initialize() hides the cursor by default.
func (e *Experiment) ShowCursor() error {
	if err := sdl.ShowCursor(); err != nil {
		return fmt.Errorf("control.Experiment.ShowCursor: %w", err)
	}
	e.CursorVisible = true
	return nil
}
