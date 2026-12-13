// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

# apparatus package

SDL window/renderer, keyboard, mouse, gamepad, gamma corrector, and unified input abstractions.

## Screen

```go
screen, err := apparatus.NewScreen("My Experiment", 1024, 768, bgColor, false, 0)
defer screen.Destroy()
```

Passing `fullscreen=true` or `width==0 && height==0` opens an exclusive fullscreen window at native resolution. Windowed screens are hidden at creation and shown after setup.

### `SetLogicalSize` changes `Screen.Width`/`Height`

After it, they are the *drawing* space, not the window, and layout code reads them. For physical pixels use `Renderer.CurrentOutputSize()`.

### SystemInfo — which GPU actually rendered

`RendererName` is SDL's *backend* ("opengl", "vulkan", "metal"); it never says
which GPU ran it. `GLRenderer` does: it reads OpenGL's `GL_RENDERER` string via
`SDL_GL_GetProcAddress` + purego (pure Go, no CGo — see `glrenderer_notjs.go`),
and lands in every data file as `sys gl_renderer`.

It returns `""` rather than guessing when there is no current GL context, which
is normal for the Vulkan and software renderers, and always on js.

This matters on hybrid-graphics laptops. Measured on Intel + NVIDIA RTX 2000
Ada: rendering defaults to `Mesa Intel(R) Arc(tm) Graphics (MTL)`, and
`__NV_PRIME_RENDER_OFFLOAD=1` with `__GLX_VENDOR_LIBRARY_NAME=nvidia` (or
`__EGL_VENDOR_LIBRARY_FILENAMES=.../10_nvidia.json`) switches it to
`NVIDIA RTX 2000 Ada Generation Laptop GPU/PCIe/SSE2`. Frame timing was
identical on both. Do not infer the GPU from which `/dev/dri/renderD*` node the
process has open — that varies between identical runs.

### NVIDIA + X11 — fullscreen rendering

On Linux with NVIDIA proprietary drivers and X11, the OpenGL renderer can
silently fail in fullscreen (blank screen or SIGSEGV in `SDL_RenderPresent`);
windowed mode (`-w`) is unaffected. `screen_newscreen_notjs.go` therefore hints
SDL to prefer Vulkan on Linux, which fixes this on NVIDIA RTX hardware; SDL
falls back to OpenGL if Vulkan is unavailable. The hint has normal priority, so
the environment still overrides it:

```bash
SDL_RENDER_DRIVER=vulkan ./my_experiment      # force Vulkan
SDL_RENDER_DRIVER=software ./my_experiment    # force software (always works)
./my_experiment -w                            # windowed (avoids fullscreen path)
```

### Display transform

`SetDisplayTransform(shiftX, shiftY, magnification)` (flags `-center-shift-x`,
`-center-shift-y`, `-magnification`) is the window target's render viewport +
render scale, so it moves every draw call, raw `Renderer` calls included, and
leaves `Width`/`Height`/`CenterToSDL` alone. Measured with SDL 3.4.0: SDL maps
p to `scale·(viewport origin + p)`, the origin being scaled too (see
`displayView`); `SetLogicalPresentation` does not reset viewport or scale;
`Renderer.Clear` ignores the viewport but `RenderFillRect(nil)` and
`ReadPixels(nil)` cover the viewport only. The Screen keeps the transform itself
because `SDL_GetRenderViewport`/`SDL_RenderViewportSet` panic on js. The
photodiode square is drawn outside it (`withoutTransform` in `drawMarker`).
Tested on SDL's offscreen driver in `display_transform_test.go`.

### CanvasOffset

`screen.CanvasOffset` is an optional `*sdl.FPoint` that temporarily shifts the coordinate origin. Used internally by `stimuli.Canvas.Blit`; do not set it in experiment code unless implementing custom offscreen rendering.

## GamePad

Prefer `GamePad` over the low-level `Joystick` (`joystick.go`) for analog input: raw joystick axis numbers are device-specific and axes 0/1 are often a digital D-pad (only 8 directions), whereas the gamepad axes are standardized and properly analog. `GetGamePads()` only returns controllers SDL recognizes; fall back to `GetJoysticks()` for unrecognized devices. See `examples/demo_joystick` for the prefer-gamepad-with-joystick-fallback pattern.

## Browser (GOOS=js) presentation

The present path is platform-split (`screen_present_notjs.go` /
`screen_present_js.go`). On js, `present()` submits to the canvas and then
parks until the browser's next requestAnimationFrame tick
(`sdl.WaitAnimationFrame` in the go-sdl3 fork) — required both for pacing
(RAF = the browser's VSYNC) and for correctness: canvas updates only
composite when the page yields, and the desktop busy-wait never
yields, so its wait is a no-op on js. Measured: 60.00 Hz, SD ≈ 0.12 ms, no
dropped frames (see `docs/WASM.md`).

## Phones and tablets (browser)

`touchpad*.go` + `mobile_js.js` (embedded, installed into the page once). On a
touch device the js `NewScreen` sizes the canvas to the viewport's stimulus
region with `WINDOW_HIGH_PIXEL_DENSITY` and letterboxes the requested size into
it; the rest of the viewport is an HTML response pad. Rules that are easy to
break:

- **Every keyboard wait calls `ShowResponsePad(keys)` first** — that is how the
  pad knows what to show. A new wait function must too.
- **The pad is HTML and sends synthetic `KeyboardEvent`s to the canvas**; SDL
  takes the scancode from `.code`. Do not redraw it in SDL: it must stay up
  between flips without a present.
- **Never resize the SDL window on rotation**: it clears the canvas mid-trial.
  The page re-places it with a uniform CSS scale (pointer mapping survives,
  `object-fit` would not).
- **The page script never calls into Go** (no `js.FuncOf`), so nothing breaks
  after the Go program exits.

`Touch` (touch.go) returns taps in stimulus coordinates via
`Screen.WindowToCenter`, which `MousePosition` also uses. See docs/WASM.md,
"Phones and tablets".

## Draining the event queue: use DrainEvents

One `for sdl.PollEvent(&ev) {}` loop does **not** empty the queue. It stops at
SDL's poll sentinel, and a sentinel left by an unfinished poll cycle
(`PollEvents` stops after its first key) has every later event queued behind
it. In the browser that made `ShowAndGetRT` return inter-trial presses with
negative RTs on most trials. `DrainEvents` loops twice; `drain_test.go`
reproduces the sentinel on the desktop library.

## Waiting for an event: use apparatus.WaitEvent, never sdl.WaitEvent

`sdl.WaitEvent`/`WaitEventTimeout` never see input in the browser (they block
the page's only thread, and input arrives only when it yields).
`WaitEvent`/`WaitEventTimeout` here (`waitevent_js.go`, `waitevent_notjs.go`)
are SDL's own on the desktop and a poll-and-sleep loop on js. Every library
wait goes through them; a new one must too.

## Update always holds to the frame boundary

`SDL_RenderPresent` cannot be trusted to block until the retrace. Under
triple/mailbox buffering it queues the frame and returns immediately, and the
per-frame loop then runs faster than the display — stimuli are replaced before
the panel scans them out. This is not an exotic configuration: measured on
Intel i915 + Wayland driving a well-behaved 120 Hz panel, unaided presents
still came back as little as **6.95 ms** apart against an 8.33 ms frame.

So `Update` presents *and then busy-waits* to the expected frame boundary
(`paceToFrame`, `screen_present_notjs.go`). Where the driver does block
correctly no hold runs at all — the present had already covered the frame, so
`paceToFrame` keeps its stamp and returns (see the anchor table below).

There is deliberately **no per-platform switch**. Whether Present blocks
depends on driver + compositor + window mode + GPU, not on `GOOS` or the SDL
video driver name — the same box behaves differently windowed vs fullscreen.
Since the spin is free when unneeded, pacing unconditionally is both simpler
and safer than predicting. This replaced the old `PacedFlip`/`PacedFlipTS`
pair, which existed only because the caller had to choose.

Pacing is skipped when VSync is off (`pacingEnabled`), since a caller who
disabled VSync wants frames as fast as the GPU produces them. `SetVSync`
refreshes that cached state.

### What the flip timestamp is anchored to

`lastFlipNS` — the value `FlipTS` returns — is **not** always the instant
`SDL_RenderPresent` returned. `paceToFrame` picks the anchor per frame:

| driver behaviour | `FlipTS` returns | next target derives from |
|---|---|---|
| present returned at/after the boundary | the present return (present()'s own stamp) | the hardware, re-anchored every frame |
| present returned early by ≤ `frameDur/hwAnchorSlackDiv` | the present return, and no hold runs | the hardware, re-anchored every frame |
| present returned early by more | the **scheduled** frame boundary | the previous target, +`frameDur` |
| a kernel vblank was available (`GOXPY_VBLANK`) | the vblank stamp | the vblank, +whole frames to the next boundary |

The second row is the common case on a well-behaved driver and it is not a
rounding convenience. A blocking present returns one *panel* period after the
last one, while the boundary is one *nominal* period after, so it lands slightly
inside — measured on a Precision 5490 (Intel/Mesa, Wayland) 2026-08-16: mean
0.676 ms, max 1.14 ms of a 16.661 ms frame, i.e. present had covered 15.99 ms of
every frame. Sending that to the hold replaced a hardware stamp with a schedule
on 98.8 % of frames, which is the construction that drifts. The shortfall is
tallied as `Early` instead; `hwAnchorSlackDiv` documents the threshold and its
one known false positive.

The paced branch must anchor on the scheduled boundary, not on the spin exit.
The spin exits at `target + ε` (one clock-read iteration); feeding that back
made the schedule ratchet, and since ε ≥ 0 the slide is one-signed and never
averages out. Measured on a Pi 4 (V3D/kmsdrm) with a BBTK photodiode against a
GPIO TTL: 0.467 µs/frame of ε put the framework's flip timestamps **14 ms adrift
from the actual photons over an 8-minute run**, growing linearly, while an
Intel/Mesa laptop at the console showed no drift at all because there present
blocks and every frame re-anchors. Details and figures in `paceToFrame`'s
comment.

Residual after that fix is `|true refresh − nominal refresh|`, since the paced
branch advances by exactly `frameDur` (taken from the display mode).

**Do not seed `frameDur` from `CalibrateRefresh` to close it — that makes it
worse.** Against the panel's true frame period, recovered by regression over the
photodiode trains of the two runs above (`cmd/timing-drift`, 1000 cycles each):

| | Pi 4 (V3D) | Precision 5490 (Intel/Mesa) |
|---|---|---|
| true panel rate | 60.0000 Hz | 60.0385 Hz |
| nominal display mode | 60.0000 Hz (**−0.1 ppm**) | 60.0400 Hz (**−25 ppm**) |
| `CalibrateRefresh(60)` | 60.0043 Hz (−72 ppm) | 60.0228 Hz (+261 ppm) |

The display mode wins by a factor of ten on both. `CalibrateRefresh` takes the
median of 59 intervals from a deliberately unpaced loop, so on a driver that does
not block it measures the loop, not the panel.

**Those "nominal display mode" figures were SDL's `RefreshRate` float, which SDL3
rounds to two decimals.** `FrameDuration` now reads the mode's exact rational
(`RefreshRateNumerator/Denominator`) instead — on the 5490 that is 60.038 Hz, not
60.0400, so the −25 ppm above becomes about −8 ppm (recomputed from the mode, not
re-measured). Measured error of the rounded value: +33.3 ppm on the 5490,
+4.3 ppm on a Pi 4 whose kmsdrm mode is 108000 kHz / (1688 × 1066) =
60.019740 Hz against a reported 60.02. What is left on the 5490 is Wayland
reporting refresh in whole mHz — 16.7 ppm of quantisation at 60 Hz — which no
reading of the mode can recover; kmsdrm derives the rational from the timing and
is exact. It remains the right tool for the
job it documents below; it is not a rate reference. The kernel's vblank timestamp
is — consecutive `DRM_IOCTL_WAIT_VBLANK` stamps on the 5490 give 60.0384 Hz,
**1.3 ppm** from the photodiode truth, and `vblank/drm_linux.go` already
reads them for the movie player.

`Screen.PacingStats()` reports which branch the presents took — `Blocked`,
`Early` (a subset of `Blocked`), `Paced`, `VblankHeld`, `Presents()`, the wait
across the paced ones (`WaitMean`/`WaitMax`) and the shortfall across the early
ones (`EarlyMean`/`EarlyMax`) — with `ResetPacingStats()` to exclude warm-up.
Re-exported as `control.PacingStats`. `tests/Timing-Tests -test display`,
`tests/test_vsync_blocking` and `tests/test_vblank_drift` all print it.

### Validated against photons, 2026-08-17

A BBTK v3 photodiode, 1010 cycles per run, the same protocol that measured the
failure in the first place:

| | before the anchor change | after |
|---|---|---|
| Raspberry Pi 4 (V3D/kmsdrm) | 14 ms over 8 min | **+0.01 ppm** (0.006 ms / 8.3 min) |
| Radeon Pro W5700 (radeonsi/X11) | **−4.73 ppm**, mechanism confirmed | **+0.13 ppm** (0.066 ms / 8.3 min) |

The W5700 is the row that establishes the mechanism rather than the symptom. Its
GPU and CPU keep independent crystals, so its loop cadence sits **−4.20 ppm** off
nominal — measured this same day, and unchanged by any of this. While presents
were held, the timestamps advanced on the CPU clock at the nominal rate while the
panel ran on the GPU clock, and that crystal difference *was* the drift: −4.73 ppm.
Anchoring on present's return moves the difference inside the loop, so the cadence
and the drift now disagree by a factor of 32 — which is the evidence that the
timestamps are following the panel and not the schedule.

On a Pi the two clocks derive from one SoC oscillator, which is why its cadence
came out at +0.64 ppm and why the same fix looks less dramatic there.

**Grade a run on `WaitTotal/(Presents × frameDur)`, not on the paced share.**
The share alone called the machine above non-blocking while present was blocking
for 96 % of every frame; weighting the hold by the count collapses that to 4 %
and separates it from a driver that really does not block (90 %+). It also
handles the opposite shape — a blocking driver with one rare buffered frame,
whose per-paced-frame mean wait is nearly a whole frame. `classifyPacing` in
`tests/Timing-Tests/main.go` is the reference implementation.

**The branch counts are the verdict; the frame-interval medians are not.**
Pacing exists to make the median interval come out right, so it does. Measured
on the 5490 under Wayland, windowed: nominal 16.656 ms, unaided 16.653 ms, paced
16.656 ms — three medians agreeing to 3 µs while **99.7 % of presents returned a
mean 6.5 ms early**. `test_vsync_blocking` reported BLOCKING on that
configuration until it was changed to count branches instead of compare medians.

**Pacing enforces a minimum frame time, not a maximum.** It cannot recover a
frame the compositor dropped. `CalibrateRefresh` is how you tell the two apart:
it presents directly, bypassing the spin, so its median interval is the unaided
driver behaviour. `control.Experiment.Initialize` runs it over 60 frames at
startup and writes both rates into the data file (`sys refresh_nominal_hz`,
`sys refresh_measured_hz`), warning on the log if they disagree by >10%.
`tests/test_vsync_blocking` reports all three numbers interactively.

### A correct cadence is not a correct absolute onset

Everything above is about *cadence* — that consecutive flip timestamps advance at
the panel's own rate, validated to sub-ppm against photons. It says nothing about
*when* a flip's photons appear, and the two are far apart.

`SDL_RenderPresent` returns when the driver will accept the **next** frame, not
when the frame just drawn is scanned out. So `FlipTS` leads the photons by one to
three frames depending on the display stack — measured at 60 Hz: kmsdrm 18.91 ms
(sd 0.113), Wayland 21.75 ms (sd 1.344), bare Xorg exclusive fullscreen 35.74 ms
(sd 0.083). `paceToFrame` cannot detect this: a present blocking on the previous
frame's completion and one blocking on yours look identical from inside.

That offset is constant per rig off a compositor, so it subtracts out in
analysis — but it has to be measured there, and the library never adjusts a
timestamp on its own. See
[docs/TimingTests.md](../docs/TimingTests.md#what-a-returning-sdl_renderpresent-actually-means)
and `TODO.md` under "Presentation latency".

## Never present a frame with no draw calls

A frame whose entire content is a clear — `Renderer.Clear()` then present, with no
drawing in between — **is not reliably scanned out under a compositor**. The panel
keeps showing a stale frame, for seconds at a time, while the client's flip
timestamps and the compositor both report every frame presented on schedule. It is
invisible without a photodiode.

Reproduced on GNOME/Mutter under both native Wayland and Xwayland, on Intel Meteor
Lake / i915, with the `opengl`, `vulkan` *and* `software` SDL renderers, on two
different panels (internal eDP and external DP). It does **not** occur on the
kmsdrm backend, where no compositor is involved. Ruled out along the way: audio
backend, flip pacing (`SDL_RenderPresent` blocks correctly at 16.65 ms), HiDPI
scaling, GNOME idle dimming, PSR/Panel Replay, the SDL video backend, and the
renderer. `SDL_FlushRenderer` before the present does not help either — see the
note in `screen_present_notjs.go`. The only remedy found is to give the frame real
draw work.

**What the library guarantees.** `Screen.Clear()` emits a full-screen
`RenderFillRect` after the clear (`fillWholeTarget`). Everything routed through
the `Screen` API is therefore safe: `Clear`, `ClearAndUpdate`, `Blank`, `Show`,
and every `stimuli` presentation path.

**What it does not guarantee.** `Screen.Renderer` is public and is the documented
extension point for custom stimulus types, so this stays reachable:

```go
screen.Renderer.SetDrawColor(0, 0, 0, 255)
screen.Renderer.Clear()   // no draw call
screen.Update()           // may not reach the panel
```

Closing that off would mean un-exporting `Renderer`, which breaks custom stimuli.
So the rule for any code that drives the renderer directly: **every frame must
contain at least one draw call.** If a frame is meant to be a uniform colour, use
`Screen.Clear()` rather than `Renderer.Clear()`.

`tests/test_clear_only_frames` is the regression test. Unguarded it drives the
renderer directly and *should* fail on an affected system; `-guarded` goes through
`Screen.Clear()` and must always pass. If the guarded run ever fails, the
guarantee has regressed.

**A frame with no commands at all is worse still.** `stimuli/stream.go` used to
present one, holding external content by re-presenting in the hope the front
buffer would persist; under a compositor that could freeze the display on a stale
frame for the whole held slot. It now clears instead. The general rule: never
present without drawing, and do not rely on backbuffer persistence — SDL
invalidates the backbuffer on every present, so there is also no way to read back
what is currently displayed (`RenderReadPixels` would capture an already-
invalidated buffer).

## There is no "wait for n VSYNCs" call — a hold redraws every frame

SDL3 has no `SDL_WaitVBlank`: the retrace is not observable on its own, so the
only way to stay locked to the display is to present a frame. Combined with the
rule above — a frame with no draw calls may never reach the panel — this means a
"hold this for n frames" primitive *must* redraw its content once per frame.

`Screen.WaitFrames(n)` used to offer the shortcut for solid-colour frames: it
re-cleared the backbuffer with the renderer's **current draw colour** and
flipped. After any stimulus that set its own colour (every `Draw` does), the
hold painted the whole screen in that colour — a white rectangle held for 10
frames turned the screen white for 9 of them. It has been removed. The
replacements are `control.Experiment.ShowFrames(stim, n)` and
`control.Experiment.BlankFrames(n)`, which run the explicit loop and return the
first flip's timestamp. Do not reintroduce a hold that skips the redraw.

## Onset marker (marker.go)

`Screen.SetMarker(m)` attaches an `apparatus.Marker`, and `Update` drives it.
That puts it in the one function every library flip goes through: Show, streams,
video, `PlaySyncedWithFlip`, menus. `CalibrateRefresh` is the only exception; it
calls `present()` directly, and it runs before a marker is attached.

- **Before `present()`:** `drawSquare` paints the photodiode square on top of
  everything the caller drew. It is white while an armed onset's frames last and
  black on every other frame. Black, not background grey, because black→white is
  the step a photodiode detects reliably.
  - The rect is the constant `FRect{0,0,side,side}`, drawn by
    `Screen.drawMarker` in the presentation the screen had before the first
    `SetLogicalSize` (window coordinates): the top-left corner of the panel and
    `side` pixels, whatever logical size the program draws in. Drawing it in
    the logical space instead put it at the corner of the letterboxed area,
    scaled, so it moved between programs and missed the photodiode. A program
    checking that its stimuli clear the square uses `Screen.MarkerRect`, the
    square in its drawing space.
  - It is drawn as `RenderGeometry` with the colour in its vertices, so the
    renderer's draw colour is never changed. Do not go back to
    `SetDrawColor` + `RenderFillRect` with a save/restore: reading the draw
    colour (`SDL_GetRenderDrawColor`) is a panic stub in the browser build, and
    that crashed every browser run with the photodiode on. The blend mode is
    forced to NONE and restored, as in `fillWholeTarget`.
- **After `recordOnset()`:** `afterFlip(lastFlipNS)` writes the armed code. It
  does that first, because the write is the timing-critical part.
- **Clearing the code:** a single goroutine with a reused timer drives the lines
  back to 0 `TTLDuration` later.
  - All device writes go through the marker's mutex, because the devices are not
    internally synchronised.
  - A new code pushes the clear later; it is counted as an `Overlap`.
  - A single-bit code written to all-low lines goes out as one `SetHigh` and is
    cleared with one `SetLow`, when the output has those methods (every
    `triggers.OutputTTLDevice` does). On the DLP boxes `Send` writes the eight
    lines one command at a time, and a recording can latch the half-written
    code. Anything else is a `Send`.
  - The first write error is logged and the rest are counted.
- **Thread rules:** `Arm` and the hooks are flip-thread only. `Fire` and `Stats`
  may be called from any goroutine.
- **No per-frame allocation:** the hooks must not allocate, since timing loops
  run with GC off. `marker_test.go` checks this with `AllocsPerRun`.
- **Holding until black:** a presentation that stops flipping (a key wait) after
  an armed onset must keep presenting while `Busy()`, so the square doesn't stay
  white. That is Frames+1 flips. `control.Experiment.ShowTS` does this.
- **Reading back pixels:** `SetPrePresentHook(f)` runs `f` after the square is
  drawn and before present. It is the only place the finished frame can be read
  back (`ReadPixels`): see "Never present a frame with no draw calls" above.
  `tests/test_onset_marker` uses it.
- **Screenshots:** `Capture()` reads the whole window output (letterbox and
  display transform lifted for the read, as on the screen) into an
  `*image.RGBA`; `ScreenshotNextFrame(path)` makes the next `Update` capture
  the finished frame just before present and write the PNG after the stamp
  and the marker code (`screenshot.go`). Both stall the GPU: debugging only.

`apparatus` does not import `triggers`. `MarkerOutput{Send, AllLow, Close}` is a
structural interface that `triggers.OutputTTLDevice` satisfies.

## Key conventions

- `Clear()` + `Update()` on `Screen` maps to SDL clear + present; `Update()` blocks on VSYNC (browser: until next requestAnimationFrame).
- Mouse `Position()` is in window pixels; use `Screen.MousePosition()` for center-based comparison with stimuli.
- `apparatus` is rarely imported directly in experiment code — access is through `exp.Screen`, `exp.Keyboard`, etc. Direct import is needed only when writing custom stimulus types.
