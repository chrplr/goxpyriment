// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

# control package

Top-level experiment orchestration package. Every experiment imports only `control` for day-to-day work; other packages are accessed via `Experiment` fields.

## Experiment lifecycle

`NewExperimentFromFlags` handles flag parsing (`-w` windowed mode, `-d N` display index, `-s` subject ID), SDL/TTF init, window creation, audio device, font, and data file in one call. It takes optional trailing `InfoField`s, appended to the session-setup dialog it opens when `-s` is absent and returned in `exp.Info` — that is how an experiment asks for one more setting (which protocol to run, which response box) without building its own dialog; `exp.Info` is nil whenever the dialog is skipped. Use the lower-level `NewExperiment(...) + Initialize()` only when you need non-standard initialization order.

**Real-time priority is requested by `Initialize()`, so both paths get it.** It
used to be requested only inside `NewExperimentFromFlags`, which meant the choice
of constructor silently decided the scheduling policy — `tests/Timing-Tests` uses
the plain one and ran the whole 2026 campaign at `SCHED_OTHER` as a result. The
decision now travels on `Experiment.RealTimePriority`; the flags only set it. Set
it to 0 before `Initialize()` to decline (see `docs/SettingPriorityUnderLinux.md`).

**`-config FILE` (config.go):** `NewExperimentFromFlags` registers `-config`
(default: `SetDefaultConfigFile`, else none) and parses with
`config.ParseFlags` instead of `flag.Parse`. Top-level keys and the table named
after the executable (`programName(os.Args[0])`, not the experiment `name`,
which may contain spaces) set the flags the command line did not give. The
file and the values taken from it go to stderr and, via `AddExperimentInfo`,
into the -info.txt — `os.Args` alone would hide them. A bad file is fatal. See
`config/CLAUDE.md` for the rules.

When `-s` is **absent** (e.g. the binary was launched by double-clicking its icon), `NewExperimentFromFlags` opens an automatic setup dialog (subject code + display + fullscreen + results folder) via `GetParticipantInfo` before `Initialize()`. It is skipped when `-s ID` is passed, under `-headless`, or if the program already called `GetParticipantInfo` itself (guarded by the package-level `participantInfoCollected`). Cancelling exits via `os.Exit(0)`. Programs that collect custom participant fields still use `GetParticipantInfo` + `NewExperiment` and never reach this path.

**Browser (GOOS=js):** there is no command line, so `platformPrepareFlags` (`platform_js.go`) synthesizes `os.Args` from the page URL's query string before `flag.Parse` — `?s=3&w` behaves like `-s 3 -w`, and experiment-specific flags work too. Unknown query keys are ignored with a console note. The setup dialog never opens (`platformInteractiveSetup` returns false); without `s` the subject ID defaults to 0 like `-headless`. Audio works: `platformInitAudio` opens the default device like desktop (the browser keeps the AudioContext suspended until the first click/keypress, which SDL auto-resumes — the "press SPACE" screen satisfies this); if the device cannot be opened the experiment continues with a silent no-op `AudioManager` instead of crashing. See `docs/WASM.md` for the full browser story. Phones and tablets: `-touchpad auto|on|off` (default from `SetTouchpadDefault`) sets `apparatus.SetTouchMode` before `Initialize`; `Initialize` writes the `e browser …` layout lines and `finalizeData` the input-lag line; `End` removes the pad. `PollEvents` also reports taps (`TapSeen`, `LastTapX/Y` in window coordinates, `LastTapTimestamp`): a finger down, or a left click whose `Which` is not `TouchMouseID` — SDL turns every finger into a click too, and that click is not counted twice. `exp.Touch` reads them; `touch.go` holds `SetResponseKeys`, `SetResponseLabels`, `TouchInput`.

**Subject ID (subject.go, results/subject.go):** `exp.Subject` is a
`results.Subject` (re-exported as `control.Subject`): letters and digits, checked
by `results.ParseSubject` when `-s` or the dialog's `subject_id` is read (an
invalid ID is fatal, never subject 0; an empty field is `NoSubject`, "0"). A
numeric ID is stored without leading zeros, and `Seed()`, `Label()` and
`String()` give exactly what the former `SubjectID int` gave (`uint64(id)`,
`%03d`, `%d`) — `results/subject_test.go` pins this for 0..100000, so
existing studies keep their random sequences and file names. Counterbalancing
by subject goes through `exp.SubjectNumber()`, which is fatal for a
non-numeric ID: hashing it would silently unbalance the design.

`exp.Run` wraps the SDL event loop. User code panicked with `exitPanic` is recovered there; callers never see it directly. Return `control.EndLoop` (or `sdl.EndLoop`) to exit cleanly.

**Exit code of a stopped run (stopped.go):** a complete run and an ESC both end
with `EndLoop`, so both exit 0. With `exp.ReportStopped = true`, `End` exits
with `ExitStopped` (3) unless the program called `exp.Done()`; the signal
handler's last-resort exit uses the same code. Detection is deliberately *not*
"was a quit seen": quits are noticed in dozens of places (apparatus waits,
stimuli menus, streams, video), and an ESC on the closing "press any key"
screen follows a complete run. `End` skips the exit on a re-raised crash and
when called from `Fatal` (the `fatal` field), so those keep exit 2 and 1.

## Convenience methods

- `exp.ShowFrames(stim, n)` — holds the stimulus for exactly `n` display frames, returning the first flip's timestamp (the onset). Redraws every frame; that is mandatory, not an optimisation (see `apparatus/CLAUDE.md`, "There is no 'wait for n VSYNCs' call").
- `exp.FittedTextBox(text)` — the layout behind both: a centered `TextBox` wrapped to `exp.DrawArea()` and rendered at the largest point size (never above `DefaultFontSize`) at which the whole block fits, preferring a size that leaves the author's own line breaks intact. Never wrap a text screen at a fixed fraction of the window: that turns a pixel width into a column count that varies with the display, so hand-wrapped text is re-broken into orphan lines on a narrower screen, and nothing checks the height at all. The fitted font is owned by the experiment and closed by `End()`.
- `exp.DrawArea()` — the logical drawing space (`Screen.LogicalSize`, else `Screen.Width/Height`). Layout code wants this, not the window size.
- `exp.HandleEvents()` — Returns `(lastKey, lastMouseButton, error)`. Prefer `PollEvents` for new code.

## Event log (eventstream.go, eventstream_notjs.go)

`Initialize` opens `<data file>-events.csv` after the marker is attached, and
streams one row per event (`t_ns,kind,code,detail`, SDL clock) from a writer
goroutine fed by a 65536-deep channel. A full channel drops the event and counts
it rather than block the presenting thread. The CSV and the -info.txt are kept
in memory until the end; this file is the record that survives a crash, and the
one that holds what the program did not read.

- **Flips:** `Screen.SetFlipHook`, called by `Update` right after
  `Marker.afterFlip`. The row's code comes from `Marker.TakeNote`, which `Arm`
  sets even on a do-nothing marker, so the log says which onsets the program
  meant whether or not a square or TTL exists. The label comes from
  `showFrame` (`stimulusLabel`, first frame of Show/ShowTS/ShowFrames only),
  `Blank`/`BlankFrames`, or the program's `LabelNextFlip`, for frame loops
  that bypass Show.
- **Row order is arrival order.** An input event's timestamp is its own, but
  the watch sees it only when SDL queues it at the next pump (once a frame),
  after flips that came later. Deliberately not sorted: sorting needs a
  holding buffer, which a crash would lose.
- **Fires:** `Marker.SetFireHook`, on the caller's goroutine.
- **Input:** an `sdl.AddEventWatch` callback, created once per process
  (purego callbacks are never freed). It sees every event as SDL queues it,
  before any `Clear` or `PollEvent`, and may run off the main thread: it calls
  nothing in SDL (key names come from a Go table, not `SDL_GetKeyName`).
- **Stopping:** `finalizeData` calls `stopEventLog`, which may run on the
  signal handler's goroutine, so it only detaches the watch (atomic) and closes
  the stream; the flip hook stays, a closed stream ignores it. `End` removes the
  watch from SDL on the main thread, before `sdlQuit`.
- **Browser:** no event log (`eventLogSupported` is false in
  `eventstream_js.go`); `LogEvent` is then a no-op.

## Onset markers for recordings (marker.go)

A photodiode square and TTL codes at the moments a paradigm marks. The square
and the code are switched by the same flip, so the photodiode and the trigger
channel mark the same frame. The machinery is `apparatus.Marker`, driven by
`Screen.Update`. This package sets it up:

- **Flags are opt-in.** `control.MarkerFlags(defaults...)` must be called
  *before* `NewExperimentFromFlags`; calling it after the parse, or twice, is
  fatal. It registers `-photodiode`, `-photodiode-size`, `-photodiode-corner`
  (`tl|tr|bl|br`, `MarkerConfig.PhotodiodeCorner`), `-marker-frames`,
  `-ttl KIND[:PORT]` and `-ttl-ms`. Programs that don't call it don't have these
  flags.
- **Without flags,** set `exp.MarkerConfig` before `Initialize`. Its `TTLDevice`
  field takes an already-open output or a fake.
- **Opening the device:** `Initialize` opens it *before* SDL starts
  (`openMarkerOutput`), so a bad `-ttl` fails without a window.
  - Desktop goes through `triggers.Open` (`marker_ttl_notjs.go`).
  - The browser build refuses a device (`marker_ttl_js.go`). The square works
    there.
- **Metadata:** `attachMarker` writes `e marker photodiode: …` / `e marker ttl: …`
  to the -info.txt, and `finalizeData` writes `e marker stats: …`.
- **Shutdown:** `End`, and the signal handler, close the device with the lines
  driven low.
- **`exp.Marker` is never nil after `Initialize`.** Unconfigured, it is a marker
  that does nothing, so paradigms call it unconditionally:
  - `exp.Marker.Arm(code)` marks the next flip. Code 0 means the square only.
    Call it on the `exp.Run` goroutine.
  - `exp.Marker.Fire(code)` writes a code now, with no square, for an event with
    no flip (a response, a sound started with `Play`). It is safe on any
    goroutine.
- **Which helpers hold:**
  - `ShowTS`, and through it `Show`, `ShowAndGetRT` and `ShowInstructions`,
    **hold an armed onset** until the square is black again: Frames+1 flips.
    They still return the first flip's timestamp.
  - `ShowTimed` and `Blank` count that hold inside their duration.
  - `ShowFrames` and `BlankFrames` never hold: their contract is exactly n
    frames.
  - A per-frame loop built on `ShowTS` with a marker armed would therefore run
    long; use `ShowFrames(v, 1)` or a stream.
- **Streams:** arm from the `FrameCallback` on `ctx.OnPhase && ctx.Frame == 0`.
  It runs before the flip, so the marker lands on the onset flip.
- **Custom scenes:** wrap them in `stimuli.DrawFunc` to go through `ShowTS`.

## Calibrating a gaze tracker (eyetracker_calib.go)

```go
err := exp.CalibrateTracker(tracker, eyetracker.CalibrationOptions{Points: 9})
```

One call for both shapes of vendor API, so an experiment need not know which
make it has:

- A tracker that runs its own setup routine (an EyeLink, through pylink) is
  simply asked to. Its Host PC's calibration screen is better tested than
  anything we can draw.
- A tracker implementing `eyetracker.StepwiseCalibrator` (a Tobii, whose SDK
  draws *nothing*) is driven target by target from here: each target goes up
  with `ShowTS`, is held for `opts.DwellMs` (default 700), and only then is the
  tracker told to sample it. That ordering is the point — the target onset is on
  goxpyriment's own flip clock, in its own window, on one machine.

It **blocks**, for seconds per target, and it draws — so it must run on the
`exp.Run` goroutine like every other SDL call, and never inside a frame loop.
Esc ends the run as it does everywhere else (see `Wait`); the tracker is taken
out of calibration mode on the way out regardless, because one left in it will
not record.

The result, including any target that yielded no usable data, goes into the
run's `-info.txt`. A monocular partial success is logged as a warning: a run
quietly recorded on one eye and later analysed as binocular is the failure that
warning exists to prevent. See `eyetracker/CLAUDE.md`.

## Mouse cursor: hidden by default

`Initialize` calls `HideCursor` once the screen exists (`apparatus.NewScreen`
deliberately *shows* the cursor — it also installs a cursor shape, which SDL
does not supply on the KMS/DRM backend — so the order matters). A pointer left
on a stimulus surface is an unintended distractor.

Mouse-driven paradigms opt back in with `exp.ShowCursor()` immediately after
creation: `examples/Mouse-tracking`, `Multiple-Object-Tracking`, `LoT-geometry`,
`Finger-Tracking`, `Rush-Hour`. Failing to hide is cosmetic, so it warns rather
than aborting the session.

`GetParticipantInfo` is independent of all this: its dialog is clicked, so it
shows the cursor for the lifetime of its window and restores the previous state
on exit — correct whether it runs before `Initialize` (the usual case) or
mid-session between blocks.

## AudioManager

`exp.Audio` coordinates playback so callers don't touch SDL audio streams directly.

Audio stimuli still need `sound.PreloadDevice(exp.AudioDevice)` before first play.

## Participant info dialog (GetParticipantInfo)

```go
info, err := control.GetParticipantInfo("Session Setup", control.StandardFields)
if errors.Is(err, control.ErrCancelled) { return }
exp.Info = info
```

`GetParticipantInfo` opens its own SDL window, loads/saves `~/.cache/goxpyriment/last_session.json` (subject_id is always reset to empty on load), and returns a `map[string]string`. It shuts down SDL internally; `exp.Initialize()` re-initialises cleanly afterwards. Call it **before** `exp.Initialize()`.

## Event queue for hand-rolled input loops (defaults.go)

Enough of the SDL event API is re-exported to build a custom input loop — e.g. a
text-input/typing loop with per-keystroke hardware timestamps and a blinking
cursor — without importing `go-sdl3`:

- **Types:** `Event`, `EventType`, `KeyboardEvent`, `TextInputEvent`, `MouseButtonEvent`, `MouseMotionEvent`
- **Event constants:** `EVENT_QUIT`, `EVENT_KEY_DOWN`, `EVENT_KEY_UP`, `EVENT_TEXT_INPUT`, `EVENT_MOUSE_BUTTON_DOWN`, `EVENT_MOUSE_BUTTON_UP`, `EVENT_MOUSE_MOTION`
- **Functions:** `PollEvent(*Event) bool`, `TicksNS() uint64`

Start/stop IME text input via `exp.Screen.Window.StartTextInput()` /
`StopTextInput()`; read events with `ev.KeyboardEvent()` / `ev.TextInputEvent()`;
their `Timestamp` fields share the `TicksNS()` / `Screen.FlipTS()` reference
frame. `examples/Typing-Speed` is a complete worked example. Prefer the
`Keyboard` helpers (`GetKeyEventTS`, …) for ordinary key responses — reach for
the raw queue only when you need text input or bespoke event handling.


## Audio latency tuning

Call **before** `NewExperiment` or `Initialize`:

```go
control.SetAudioSampleFrames(256) // lower = less latency
// The default is the DRIVER's, not goxpyriment's (measured 1024 frames =
// 23.2 ms on PipeWire @ 44.1 kHz). Read it back with exp.AudioDevice.Format()
// or snd.OutputLatency() — do not assume a value.
```

## Key conventions for this package

- Never import `go-sdl3` directly in experiment code; use the re-exports in `defaults.go`.
- `exp.End()` must always be deferred to clean up SDL, TTF, and the audio device.
- `QuitRequested` in `EventState` is sticky — once true it stays true for that `PollEvents` result. Check it immediately.
- `exitPanic` is an internal sentinel; never compare against it directly. Use `IsEndLoop`.
- **Single-thread contract:** all SDL/stimulus/event work must run on the goroutine that calls `exp.Run` (which pins itself with `runtime.LockOSThread`). Never call `exp.Screen.*`, `stim.Draw`, `exp.Show`, or input polling from a goroutine you spawn — SDL3 video is single-threaded and will crash or corrupt state otherwise. Background goroutines (e.g. the audio manager, the signal handler) deliberately avoid SDL video calls.
