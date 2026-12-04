// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package apparatus

import (
	"fmt"
	"log"
	"math"
	"math/bits"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
)

// Onset markers for recordings (MEG, EEG, fMRI, display-timing checks).
//
// A Marker marks an event two ways at once: a square in a corner of the screen
// (top-left unless MarkerOptions.Corner says otherwise), white for a few frames from the event and black on every
// other frame (for a photodiode taped to the screen), and a code written to a
// TTL device (for the recording system's trigger channel). Attached to a
// Screen with SetMarker, it is driven from inside Update — the one function
// every flip in the library goes through — so it marks onsets presented by any
// path: Show, streams, video, a sound started on a flip.
//
//	m.Arm(code)      // the next flip is an onset: square white, code written after it
//	onset, _ := exp.ShowTS(stim)
//
//	m.Fire(code)     // an event with no flip (a response, a sound played with Play):
//	                 // code written now, no square
//
// Both outputs are optional; a Marker with neither does nothing, and every
// method is safe on a nil *Marker, so experiment code can call them
// unconditionally.

// markerClockNS is the clock Fire reports on: SDL's, like every event and flip
// timestamp. A variable so tests can run without the SDL library loaded.
var markerClockNS = sdl.TicksNS

// MarkerOutput is the TTL device a Marker writes codes to.
// triggers.OutputTTLDevice satisfies it; it is declared here so that apparatus
// does not import triggers, which does not build for the browser.
type MarkerOutput interface {
	Send(mask byte) error
	AllLow() error
	Close() error
}

// markerLineOutput is implemented by devices that can drive one line on its
// own (every triggers.OutputTTLDevice can). The marker uses it for a code
// with a single bit set: on the DLP-IO8 and DLP-IO20, Send writes the eight
// lines one command at a time (about 0.6 ms and 3.5 ms), and a recording
// sampling during that window can latch a code that was never sent, while
// SetHigh is one command and has no such window.
type markerLineOutput interface {
	SetHigh(line int) error
	SetLow(line int) error
}

// MarkerCorner is the corner of the screen the photodiode square is drawn in.
// The zero value is the top-left corner.
//
// The corner changes the photodiode's latency: the panel is scanned out from
// the top down, so a square at the bottom lights up nearly a frame period
// later than one at the top (16.7 ms at 60 Hz). Measure the delay with the
// photodiode where it will be, and keep the corner the same across sessions
// that are to be compared; the session's info file records it.
type MarkerCorner int

const (
	CornerTopLeft MarkerCorner = iota
	CornerTopRight
	CornerBottomLeft
	CornerBottomRight
)

// String is the corner's short name, as ParseMarkerCorner accepts it: "tl",
// "tr", "bl" or "br".
func (c MarkerCorner) String() string {
	switch c {
	case CornerTopLeft:
		return "tl"
	case CornerTopRight:
		return "tr"
	case CornerBottomLeft:
		return "bl"
	case CornerBottomRight:
		return "br"
	}
	return fmt.Sprintf("MarkerCorner(%d)", int(c))
}

// Name is the corner in words, "top-left" and so on, for logs and data files.
func (c MarkerCorner) Name() string {
	switch c {
	case CornerTopLeft:
		return "top-left"
	case CornerTopRight:
		return "top-right"
	case CornerBottomLeft:
		return "bottom-left"
	case CornerBottomRight:
		return "bottom-right"
	}
	return c.String()
}

// right and bottom report which edges of the screen the corner is on.
func (c MarkerCorner) right() bool  { return c == CornerTopRight || c == CornerBottomRight }
func (c MarkerCorner) bottom() bool { return c == CornerBottomLeft || c == CornerBottomRight }

// ParseMarkerCorner reads a corner: "tl", "tr", "bl" or "br", or the same in
// words ("top-left", "bottom-right", ...), in any case.
func ParseMarkerCorner(s string) (MarkerCorner, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "tl", "top-left", "topleft":
		return CornerTopLeft, nil
	case "tr", "top-right", "topright":
		return CornerTopRight, nil
	case "bl", "bottom-left", "bottomleft":
		return CornerBottomLeft, nil
	case "br", "bottom-right", "bottomright":
		return CornerBottomRight, nil
	}
	return CornerTopLeft, fmt.Errorf("photodiode corner %q: want tl, tr, bl or br", s)
}

// MarkerOptions configures NewMarker.
type MarkerOptions struct {
	// Photodiode draws the corner square. Size is its side in screen pixels
	// (window coordinates), whatever Screen.SetLogicalSize is in effect: the
	// square is at the same place and of the same size in every program.
	// Corner is the corner of the screen it is in (default top-left).
	Photodiode bool
	Size       float32
	Corner     MarkerCorner

	// Frames is how many frames the square stays white from an onset
	// (default 3). More than one, so a frame lost in the display stack makes
	// the marker late rather than missing.
	Frames int

	// Output receives the codes; nil means no TTL. OutputDesc names it in
	// logs and data files.
	Output     MarkerOutput
	OutputDesc string

	// TTLDuration is how long a code stays on the lines before they are
	// cleared to 0. Zero means Frames frame periods, filled in by
	// Screen.SetMarker from the display's nominal refresh rate.
	TTLDuration time.Duration
}

// MarkerStats counts what a Marker did, for the session's metadata.
type MarkerStats struct {
	Onsets      uint64 // armed flips presented
	Codes       uint64 // codes written at onsets (Arm with a non-zero code)
	Fires       uint64 // codes written by Fire
	Clears      uint64 // lines cleared to 0 after a code
	WriteErrors uint64 // failed writes to the device
	Overlaps    uint64 // codes written while the previous one was still on the lines
	Merged      uint64 // onsets armed while the square was still white (the flashes merge)
}

// Marker is a photodiode square and a TTL output driven by Screen.Update.
// Create it with NewMarker and attach it with Screen.SetMarker.
type Marker struct {
	photodiode bool
	side       float32       // the square's side, in the presentation it is drawn in
	corner     MarkerCorner  // where it is; place puts quad there
	quad       [4]sdl.Vertex // the square as geometry; drawSquare sets the colour
	frames     int
	out        MarkerOutput
	outDesc    string
	ttlDur     time.Duration

	// Flip-thread state: touched only by Arm, Busy and the Update hooks, all
	// of which run on the thread that presents.
	armed     bool
	code      byte
	note      byte // the code of the last Arm, kept for TakeNote even without a square or TTL output
	noted     bool // Arm was called since the last TakeNote
	left      int  // white frames still to present, this one included
	white     bool // the square in the frame being presented is white
	lastWhite bool // the last presented frame had a white square
	lastOnset uint64

	// TTL state, shared with the clearing goroutine and with Fire, which may
	// run on any goroutine. Device implementations are not internally
	// synchronised, so every write goes through mu.
	mu        sync.Mutex
	high      bool      // a code is on the lines
	cur       byte      // the code on the lines (valid while high)
	unknown   bool      // a clear was given up on: the lines may still be high
	clearAt   time.Time // when to clear them
	closed    bool
	poke      chan struct{} // capacity 1: wakes the worker after a write
	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error

	onsets, codes, fires, clears, writeErrs, overlaps, merged atomic.Uint64

	fireHook atomic.Pointer[func(code byte, ns uint64, written bool)] // see SetFireHook
}

// NewMarker returns a Marker. When opts.Output is set it starts the goroutine
// that clears the lines after each code; Close stops it.
func NewMarker(opts MarkerOptions) *Marker {
	frames := opts.Frames
	if frames < 1 {
		frames = 3
	}
	m := &Marker{
		photodiode: opts.Photodiode,
		side:       opts.Size,
		corner:     opts.Corner,
		frames:     frames,
		out:        opts.Output,
		outDesc:    opts.OutputDesc,
		ttlDur:     opts.TTLDuration,
	}
	m.place(m.side, m.side) // top-left until a screen gives the extent
	if m.out != nil {
		m.poke = make(chan struct{}, 1)
		m.done = make(chan struct{})
		m.wg.Add(1)
		go m.clearWorker()
	}
	return m
}

// SetMarker attaches m to the screen, so that every Update draws its square
// and writes its armed code; nil detaches it. A zero TTLDuration is replaced
// by Frames periods of the display's nominal refresh rate.
func (s *Screen) SetMarker(m *Marker) {
	if m != nil && m.ttlDur == 0 {
		m.ttlDur = time.Duration(m.frames) * s.FrameDuration()
	}
	s.marker = m
}

// Marker returns the attached Marker, or nil.
func (s *Screen) Marker() *Marker { return s.marker }

// presentation is a renderer's logical presentation. The Screen keeps its own
// record of the ones it sets rather than asking SDL, because
// SDL_GetRenderLogicalPresentation is a panic stub in the browser build. The
// zero value is no logical presentation.
type presentation struct {
	w, h int32
	mode sdl.RendererLogicalPresentation
}

// drawMarker draws the marker's square in the presentation NewScreen set: at
// its corner of the screen and Size pixels wide, whatever logical size the
// stimuli are drawn in. Under SetLogicalSize's letterbox, the corner of the
// drawing area is inset by the bars and its units are scaled, so the square of
// a program with a logical size would miss a photodiode placed for the others.
// The presentation is switched for the square alone and restored before the
// present; SDL queues the change with the draws, so the stimuli already drawn
// keep the logical one. A display transform (SetDisplayTransform) is lifted the
// same way: the photodiode is fixed to the screen, not to the image.
func (s *Screen) drawMarker() error {
	if !s.marker.photodiode {
		return s.marker.drawSquare(s.Renderer)
	}
	return s.withoutTransform(func() error {
		// Placed every frame: the extent can change after NewScreen (a
		// fullscreen switch that completes late, on KMS/DRM).
		s.marker.place(s.markerExtent())
		if s.logical == nil {
			return s.marker.drawSquare(s.Renderer)
		}
		if err := s.Renderer.SetLogicalPresentation(s.native.w, s.native.h, s.native.mode); err != nil {
			return fmt.Errorf("apparatus.Marker: setting the screen's presentation: %w", err)
		}
		err := s.marker.drawSquare(s.Renderer)
		if rerr := s.Renderer.SetLogicalPresentation(s.logical.w, s.logical.h, s.logical.mode); rerr != nil && err == nil {
			err = fmt.Errorf("apparatus.Marker: restoring the logical presentation: %w", rerr)
		}
		return err
	})
}

// markerExtent is the size of the presentation the square is drawn in (see
// drawMarker): NewScreen's when it set one, the renderer's output in pixels
// otherwise.
func (s *Screen) markerExtent() (w, h float32) {
	if s.native.mode != sdl.LOGICAL_PRESENTATION_DISABLED {
		return float32(s.native.w), float32(s.native.h)
	}
	ow, oh, err := s.Renderer.RenderOutputSize()
	if err != nil || ow <= 0 || oh <= 0 {
		return float32(s.Width), float32(s.Height)
	}
	return float32(ow), float32(oh)
}

// place puts the square in its corner of a w×h presentation.
func (m *Marker) place(w, h float32) {
	x0, y0 := m.origin(w, h)
	x1, y1 := x0+m.side, y0+m.side
	m.quad[0].Position = sdl.FPoint{X: x0, Y: y0}
	m.quad[1].Position = sdl.FPoint{X: x1, Y: y0}
	m.quad[2].Position = sdl.FPoint{X: x1, Y: y1}
	m.quad[3].Position = sdl.FPoint{X: x0, Y: y1}
}

// origin is the top-left corner of the square in a w×h presentation.
func (m *Marker) origin(w, h float32) (x, y float32) {
	if m.corner.right() {
		x = w - m.side
	}
	if m.corner.bottom() {
		y = h - m.side
	}
	return x, y
}

// MarkerRect is the photodiode square in the current drawing space, in SDL's
// top-left coordinates, for a program that checks its stimuli stay clear of
// it (see MarkerOverlaps). Without a logical size or a display transform it is
// the square itself; with either, the square converted to the drawing space,
// partly or wholly outside the drawing area when it falls in a letterbox bar
// or in the strip a shift uncovers. A zero rect without a photodiode square.
func (s *Screen) MarkerRect() sdl.FRect {
	m := s.marker
	if !m.PhotodiodeEnabled() {
		return sdl.FRect{}
	}
	side := m.Size()
	ew, eh := s.markerExtent()
	x, y := m.origin(ew, eh)
	plain := sdl.FRect{X: x, Y: y, W: side, H: side}
	if s.logical == nil && !s.transformed() {
		return plain
	}
	// Converted with calls the browser build implements, which account for
	// the viewport and scale of a display transform.
	k := s.windowPerScreenPixel()
	x0, y0, err0 := s.Renderer.RenderCoordinatesFromWindow(x*k, y*k)
	x1, y1, err1 := s.Renderer.RenderCoordinatesFromWindow((x+side)*k, (y+side)*k)
	if err0 != nil || err1 != nil {
		return plain
	}
	return sdl.FRect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// MarkerOverlaps reports whether r, a rectangle in the drawing space in SDL's
// top-left coordinates, comes within margin drawing pixels of the photodiode
// square (MarkerRect) — whichever corner the square is in. Always false
// without a photodiode square. For a stimulus laid out from the centre,
// CenteredRect gives r.
func (s *Screen) MarkerOverlaps(r sdl.FRect, margin float32) bool {
	m := s.MarkerRect()
	if !s.marker.PhotodiodeEnabled() || !(m.W > 0) || !(m.H > 0) {
		return false
	}
	return r.X < m.X+m.W+margin && r.X+r.W > m.X-margin &&
		r.Y < m.Y+m.H+margin && r.Y+r.H > m.Y-margin
}

// MarkerDistance is the distance, in drawing pixels, from the point (x, y) of
// the drawing space (SDL's top-left coordinates) to the nearest point of the
// photodiode square (MarkerRect): 0 inside it, +Inf without a square. A round
// stimulus of radius R centred at (x, y) is clear of the square when it is
// more than R.
func (s *Screen) MarkerDistance(x, y float32) float32 {
	if !s.marker.PhotodiodeEnabled() {
		return float32(math.Inf(1))
	}
	m := s.MarkerRect()
	dx := max(m.X-x, 0, x-(m.X+m.W))
	dy := max(m.Y-y, 0, y-(m.Y+m.H))
	return float32(math.Hypot(float64(dx), float64(dy)))
}

// SetPrePresentHook installs f to run inside Update after everything,
// the marker square included, has been drawn and just before the frame is
// presented; nil removes it. It is the only place the finished frame can be
// read back (Renderer.ReadPixels): SDL invalidates the backbuffer on present.
// Meant for checks and screenshots, not for drawing stimuli.
func (s *Screen) SetPrePresentHook(f func() error) { s.prePresent = f }

// SetFlipHook installs f to run inside Update right after every presented
// frame, with the frame's onset timestamp (the value FlipTS returns), once the
// marker's code has been written; nil removes it. It runs on the thread that
// presents and must return at once: it is meant for logging (control's event
// log uses it), not for drawing or waiting.
func (s *Screen) SetFlipHook(f func(flipNS uint64)) { s.flipHook = f }

// Arm makes the next flip an onset: the square is white on it and for
// Frames-1 flips after, and code (when non-zero, and a TTL output is set) is
// written right after it, then cleared TTLDuration later. Code 0 marks the
// onset with the square only. Arming again before the flip replaces the code.
//
// Arm must be called on the thread that presents (inside exp.Run).
func (m *Marker) Arm(code byte) {
	if m == nil {
		return
	}
	m.note, m.noted = code, true
	if !m.photodiode && m.out == nil {
		return
	}
	m.armed = true
	m.code = code
}

// Fire writes code to the TTL output now and returns the SDL clock time
// (sdl.TicksNS) taken just before the write. It draws no square — use it for
// events that are not a flip: a response once it is detected, a sound started
// with Play. A zero code or a Marker with no TTL output writes nothing and
// returns 0. Safe on any goroutine.
func (m *Marker) Fire(code byte) uint64 {
	if m == nil || code == 0 {
		return 0
	}
	if m.out == nil {
		m.noteFire(code, markerClockNS(), false)
		return 0
	}
	ts := markerClockNS()
	written := m.sendCode(code)
	if written {
		m.fires.Add(1)
	}
	m.noteFire(code, ts, written)
	return ts
}

// noteFire passes a Fire to the hook set by SetFireHook, if any.
func (m *Marker) noteFire(code byte, ns uint64, written bool) {
	if f := m.fireHook.Load(); f != nil {
		(*f)(code, ns, written)
	}
}

// SetFireHook installs f to be called after every Fire with a non-zero code:
// with the code, the time taken just before the write (the value Fire
// returns; the time of the call when there is no TTL output), and whether the
// code was written. nil removes it. f runs on the goroutine that called Fire,
// which may be any, so it must be safe for concurrent use and return at once:
// it is meant for logging (control's event log uses it).
func (m *Marker) SetFireHook(f func(code byte, ns uint64, written bool)) {
	if m == nil {
		return
	}
	if f == nil {
		m.fireHook.Store(nil)
		return
	}
	m.fireHook.Store(&f)
}

// TakeNote returns the code of the last Arm since the previous TakeNote, and
// whether there was one, and forgets it. Arm records the code even on a Marker
// with neither a square nor a TTL output, where it marks nothing, so that a
// log can still say which onset the program meant. Call it on the thread that
// presents, from a flip hook (see Screen.SetFlipHook).
func (m *Marker) TakeNote() (code byte, ok bool) {
	if m == nil || !m.noted {
		return 0, false
	}
	code, m.noted = m.note, false
	return code, true
}

// Busy reports whether the square still needs flips: the onset is armed, the
// square is still white, or the last presented frame showed it white and no
// black frame has replaced it yet. A presentation that is about to stop
// flipping (to wait for a key, say) keeps presenting while Busy, so the square
// does not stay white on the panel. Always false without a photodiode square.
func (m *Marker) Busy() bool {
	if m == nil || !m.photodiode {
		return false
	}
	return m.armed || m.left > 0 || m.lastWhite
}

// PhotodiodeEnabled reports whether the corner square is drawn.
func (m *Marker) PhotodiodeEnabled() bool { return m != nil && m.photodiode }

// Corner is the corner of the screen the square is drawn in.
func (m *Marker) Corner() MarkerCorner {
	if m == nil {
		return CornerTopLeft
	}
	return m.corner
}

// TTLEnabled reports whether codes go to a TTL output.
func (m *Marker) TTLEnabled() bool { return m != nil && m.out != nil }

// Size is the side of the square in screen pixels (window coordinates). In
// the drawing space of a program with a logical size, see Screen.MarkerRect.
func (m *Marker) Size() float32 {
	if m == nil {
		return 0
	}
	return m.side
}

// Frames is how many frames the square stays white from an onset.
func (m *Marker) Frames() int {
	if m == nil {
		return 0
	}
	return m.frames
}

// TTLDuration is how long a code stays on the lines.
func (m *Marker) TTLDuration() time.Duration {
	if m == nil {
		return 0
	}
	return m.ttlDur
}

// OutputDesc names the TTL output, "" when there is none.
func (m *Marker) OutputDesc() string {
	if m == nil {
		return ""
	}
	return m.outDesc
}

// LastOnsetNS is the flip timestamp of the last armed onset (0 before any).
func (m *Marker) LastOnsetNS() uint64 {
	if m == nil {
		return 0
	}
	return m.lastOnset
}

// Stats returns the counters. Safe on any goroutine.
func (m *Marker) Stats() MarkerStats {
	if m == nil {
		return MarkerStats{}
	}
	return MarkerStats{
		Onsets: m.onsets.Load(), Codes: m.codes.Load(), Fires: m.fires.Load(),
		Clears: m.clears.Load(), WriteErrors: m.writeErrs.Load(),
		Overlaps: m.overlaps.Load(), Merged: m.merged.Load(),
	}
}

// Close stops the clearing goroutine, drives every line low and closes the
// output. Later writes are dropped. Safe to call more than once and on any
// goroutine; only the first call does anything.
func (m *Marker) Close() error {
	if m == nil {
		return nil
	}
	m.closeOnce.Do(func() {
		if m.done != nil {
			close(m.done)
			m.wg.Wait()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.closed = true
		if m.out == nil {
			return
		}
		if err := m.out.AllLow(); err != nil {
			m.closeErr = fmt.Errorf("apparatus.Marker.Close: driving lines low: %w", err)
		}
		if err := m.out.Close(); err != nil && m.closeErr == nil {
			m.closeErr = fmt.Errorf("apparatus.Marker.Close: %w", err)
		}
	})
	return m.closeErr
}

// ── Update hooks ─────────────────────────────────────────────────────────────

// beginFrame advances the square's state for the frame about to be presented
// and reports whether it is white. An onset armed while the square is still
// white restarts the count: the two flashes merge.
func (m *Marker) beginFrame() bool {
	if m.armed {
		if m.left > 0 {
			m.merged.Add(1)
		}
		m.left = m.frames
	}
	m.white = m.left > 0
	return m.white
}

// afterFlip runs right after the frame is presented. The code is written
// first: it is the timing-critical part, and everything else can wait the few
// microseconds the write takes.
func (m *Marker) afterFlip(flipNS uint64) {
	if m.armed {
		if m.code != 0 && m.out != nil && m.sendCode(m.code) {
			m.codes.Add(1)
		}
		m.armed = false
		m.lastOnset = flipNS
		m.onsets.Add(1)
	}
	if m.left > 0 {
		m.left--
	}
	m.lastWhite = m.white
}

// squareIndices splits the quad into two triangles.
var squareIndices = [6]int32{0, 1, 2, 0, 2, 3}

// drawSquare draws the square on top of the finished frame, white or black.
// It must not leak state into the next frame's stimuli. The square is
// geometry whose colour is in its vertices, so the renderer's draw colour is
// never changed and needs no restoring; reading it back (SDL_GetRenderDrawColor)
// is not implemented in the browser build, where it crashed every program with
// the photodiode on. Blend mode is forced to NONE and restored, as in
// fillWholeTarget, so a stimulus that left a blending mode set cannot tint it.
func (m *Marker) drawSquare(r *sdl.Renderer) error {
	white := m.beginFrame()
	if !m.photodiode {
		return nil
	}
	prevBlend, err := r.DrawBlendMode()
	if err != nil {
		return fmt.Errorf("apparatus.Marker: reading blend mode: %w", err)
	}
	if prevBlend != sdl.BLENDMODE_NONE {
		if err := r.SetDrawBlendMode(sdl.BLENDMODE_NONE); err != nil {
			return fmt.Errorf("apparatus.Marker: setting blend mode: %w", err)
		}
		defer func() { _ = r.SetDrawBlendMode(prevBlend) }()
	}
	var v float32
	if white {
		v = 1
	}
	for i := range m.quad {
		m.quad[i].Color = sdl.FColor{R: v, G: v, B: v, A: 1}
	}
	if err := r.RenderGeometry(nil, m.quad[:], squareIndices[:]); err != nil {
		return fmt.Errorf("apparatus.Marker: drawing the square: %w", err)
	}
	return nil
}

// ── TTL output ───────────────────────────────────────────────────────────────

// sendCode writes code and schedules the clear. It reports whether the write
// succeeded. A write failure is logged once and counted, not returned: a
// session should not die over a trigger, and the count goes into its metadata.
func (m *Marker) sendCode(code byte) bool {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	if m.high {
		m.overlaps.Add(1)
	}
	viaSend := m.usesSend(code)
	err := m.write(code)
	if err == nil {
		m.high = true
		m.cur = code
		m.clearAt = time.Now().Add(m.ttlDur)
		if viaSend {
			m.unknown = false // Send drives all eight lines
		}
	}
	m.mu.Unlock()
	if err != nil {
		m.writeFailed(err)
		return false
	}
	select {
	case m.poke <- struct{}{}:
	default: // a wake-up is already pending; it will read the new clearAt
	}
	return true
}

func (m *Marker) writeFailed(err error) {
	if m.writeErrs.Add(1) == 1 {
		log.Printf("WARNING: marker TTL write to %s failed: %v (further failures are counted, not logged)", m.outDesc, err)
	}
}

// write puts code on the lines; m.mu must be held. A single-bit code written
// to lines that are known to be all low goes out as one SetHigh when the device
// can do that (see markerLineOutput); anything else is a Send.
func (m *Marker) write(code byte) error {
	if !m.usesSend(code) {
		return m.out.(markerLineOutput).SetHigh(bits.TrailingZeros8(code))
	}
	return m.out.Send(code)
}

// usesSend reports whether write sends code with Send rather than SetHigh;
// m.mu must be held.
//
// SetHigh only adds a line, so it is right only when every line is known to be
// low. That excludes a code still on the lines, and lines whose clear failed:
// after the worker gave up on a clear, a SetHigh for the next code added to the
// line left high, and every single-bit code then read as code|stuck for the
// rest of the session.
func (m *Marker) usesSend(code byte) bool {
	_, ok := m.out.(markerLineOutput)
	return !ok || m.high || m.unknown || !singleBit(code)
}

// clearLines drives the lines back to 0; m.mu must be held. A single line is
// lowered on its own, for the reason write raises it on its own.
func (m *Marker) clearLines() error {
	if lo, ok := m.out.(markerLineOutput); ok && singleBit(m.cur) {
		return lo.SetLow(bits.TrailingZeros8(m.cur))
	}
	return m.out.Send(0)
}

func singleBit(b byte) bool { return b != 0 && b&(b-1) == 0 }

// maxClearRetries is how many times a failed clear is retried, 1 ms apart.
const maxClearRetries = 3

// clearWorker drives the lines back to 0 once a code has been on them for
// TTLDuration. One goroutine and one timer for the whole session. A code
// written before the previous one was cleared moves clearAt later, so the
// worker never clears early. The falling edge carries no information, so the
// timer's slack (around a millisecond) does not matter; spinning for a precise
// edge would compete with the real-time thread that presents.
func (m *Marker) clearWorker() {
	defer m.wg.Done()
	t := time.NewTimer(time.Hour)
	t.Stop()
	retries := 0
	for {
		select {
		case <-m.done:
			t.Stop()
			return
		case <-m.poke:
			// A new code is on the lines; its clear gets its own retries.
			retries = 0
			m.mu.Lock()
			high, at := m.high, m.clearAt
			m.mu.Unlock()
			if high {
				t.Reset(time.Until(at))
			}
		case <-t.C:
			m.mu.Lock()
			if m.high && !m.closed {
				if d := time.Until(m.clearAt); d > 0 {
					t.Reset(d)
				} else if err := m.clearLines(); err != nil && retries < maxClearRetries {
					// Try again shortly rather than leave the lines high; a
					// device that keeps failing is given up on, not polled.
					retries++
					m.mu.Unlock()
					m.writeFailed(err)
					t.Reset(time.Millisecond)
					continue
				} else {
					if err != nil {
						// Given up: the lines may still carry the code, so the
						// next one must drive all eight of them (see usesSend).
						m.writeFailed(err)
						m.unknown = true
					} else {
						m.clears.Add(1)
						m.unknown = false
					}
					m.high = false
					retries = 0
				}
			}
			m.mu.Unlock()
		}
	}
}
