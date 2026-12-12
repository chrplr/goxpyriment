// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

// Package apparatus provides the low-level input/output subsystems for goxpyriment:
//
//   - Screen — SDL window/renderer management, center-based coordinate system,
//     VSync control, and logical resolution mapping.
//   - Keyboard — blocking (Wait/WaitKeys) and non-blocking (Check) key input.
//   - Mouse — cursor visibility, position, and button input.
//   - GamePad — game-controller button input.
//   - GammaCorrector — inverse-gamma look-up table for luminance linearization.
//   - ResponseDevice / Response — unified response abstraction over keyboard, mouse,
//     gamepad, and TTL devices.
//
// Hardware trigger devices (DLP-IO8, parallel port, serial port) are in the
// separate [github.com/chrplr/goxpyriment/triggers] package.
//
// Most types in this package are not used directly; the control.Experiment
// facade creates and wires them together during initialization.
package apparatus

import (
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/Zyko0/go-sdl3/sdl"
	"github.com/Zyko0/go-sdl3/ttf"

	"github.com/chrplr/goxpyriment/vblank"
)

// Re-export SDL types for convenience and to avoid direct SDL dependencies in user code.
type FRect = sdl.FRect
type FPoint = sdl.FPoint
type Color = sdl.Color

// Rendering type aliases — re-exported so callers need not import go-sdl3 directly.
type Texture = sdl.Texture
type Surface = sdl.Surface
type PixelFormat = sdl.PixelFormat
type TextureAccess = sdl.TextureAccess
type BlendMode = sdl.BlendMode

// Common pixel format / texture access / blend mode constants.
const (
	PIXELFORMAT_RGBA32      PixelFormat   = sdl.PIXELFORMAT_RGBA32
	TEXTUREACCESS_STATIC    TextureAccess = sdl.TEXTUREACCESS_STATIC
	TEXTUREACCESS_STREAMING TextureAccess = sdl.TEXTUREACCESS_STREAMING
	BLENDMODE_BLEND         BlendMode     = sdl.BLENDMODE_BLEND
)

// CreateSurfaceFrom allocates a Surface backed by existing pixel data.
// This wraps sdl.CreateSurfaceFrom so callers can avoid importing go-sdl3 directly.
//
// It does not work under GOOS=js: the pixel pointer is a Go-heap address, which
// is meaningless in Emscripten's separate linear memory, and the js binding
// passes it as a BigInt to an import expecting an i32 — which throws before SDL
// is reached. Use [Screen.TextureFromRGBA] to upload pixels on every target.
func CreateSurfaceFrom(width, height int, format PixelFormat, pixels []byte, pitch int) (*Surface, error) {
	return sdl.CreateSurfaceFrom(width, height, format, pixels, pitch)
}

// Screen wraps the SDL window and hardware‑accelerated renderer.
// It is responsible for:
//   - managing the backbuffer / presenting frames (Clear, Update, Flip),
//   - tracking the logical coordinate system and conversion from centered
//     coordinates to SDL's top‑left space (CenterToSDL),
//   - holding the default font and optional canvas/logical size overrides.
type Screen struct {
	Window   *sdl.Window
	Renderer *sdl.Renderer
	BgColor  sdl.Color

	// Width and Height are the size of the coordinate space stimuli are drawn
	// in — the logical resolution, not the window. In fullscreen with no
	// logical size set the two are the same, which is what makes the
	// distinction easy to miss; once SetLogicalSize has been called they are
	// not, and it is this pair that layout code wants. Reading the window's own
	// size instead gives a width several times too large on a big display, and
	// text laid out against it wraps in the wrong places or runs off the sides.
	//
	// For physical pixels — the denominator of a degrees-of-visual-angle
	// calculation, say — ask the renderer: Renderer.CurrentOutputSize().
	Width  int
	Height int

	DefaultFont  *ttf.Font
	CanvasOffset *sdl.FPoint   // If not nil, use this instead of true center
	LogicalSize  *sdl.FPoint   // If not nil, use this for CenterToSDL
	native       presentation  // the presentation NewScreen set (window coordinates); the marker's square is drawn in it
	logical      *presentation // the one SetLogicalSize set; nil until then
	shiftX       float32       // display transform (SetDisplayTransform): shift in screen pixels, +Y up
	shiftY       float32
	mag          float32       // display magnification; 0 means 1
	frameDur     time.Duration // cached nominal frame duration used by Update's pacing (0 = not yet computed)
	vsyncCached  int           // cached renderer VSync state; pacing is off when 0
	vsyncKnown   bool          // whether vsyncCached has been filled in

	// Update does three things, and one field used to serve all three: it was
	// the pacing anchor, the timestamp FlipTS reported, and — on a paced frame —
	// a value that had never touched hardware. Fusing them is what let a
	// schedule error leak into every reaction time. They are now separate.
	presentNS  uint64        // job 1: when SDL_RenderPresent returned. Always measured.
	anchorNS   uint64        // job 2: what the next frame's deadline is measured from.
	lastFlipNS uint64        // job 3: what FlipTS reports.
	onsetSrc   vblank.Source // how lastFlipNS was obtained; written into every data file.

	pacedTargetNS uint64 // the boundary the last hold waited for
	heldToTarget  bool   // whether the last hold actually waited
	anchorIsHW    bool   // whether anchorNS is a measured vblank rather than a schedule

	marker         *Marker      // onset marker drawn and fired by Update; nil when none (see SetMarker)
	prePresent     func() error // see SetPrePresentHook
	flipHook       func(uint64) // see SetFlipHook
	screenshotPath string       // see ScreenshotNextFrame; "" when none is pending

	vbl        vblank.Timer // kernel vblank clock, nil when none is available
	vblChecked bool         // whether the one-time probe for it has run

	// Pacing branch tallies, maintained by paceToFrame. See PacingStats.
	blockedFrames    uint64
	earlyFrames      uint64 // subset of blockedFrames: early, but within slack
	pacedFrames      uint64
	vblankHeldFrames uint64
	pacedWaitNS      uint64
	pacedWaitMaxNS   uint64
	earlyNS          uint64
	earlyMaxNS       uint64
}

// PacingStats reports what the presents in a run were timestamped against —
// the display's own instant, a measured kernel vblank, or Update's schedule.
//
// This is otherwise invisible from inside a program, and it decides how much a
// flip timestamp can be trusted. Blocked and VblankHeld frames carry a hardware
// instant and re-lock to the panel every frame. A Paced frame is stamped with a
// schedule, which can only be as accurate as the nominal refresh rate: a run
// that paces every frame drifts against the panel by however wrong that rate
// is. Finding that on a Raspberry Pi 4 took a photodiode (see paceToFrame);
// these counters are so it does not have to again.
//
// The four counts are exclusive and sum to the number of paced presents:
//
//   - Blocked — present returned at or after the frame boundary, or early by no
//     more than hwAnchorSlackDiv of a frame. Onset = present's return.
//   - Early — the subset of Blocked that was early-within-slack. Tracked
//     separately because its shortfall is the phase offset between the nominal
//     frame grid and the panel's, which is worth reading (EarlyMean) but is not
//     a pacing problem. NOT added on top of Blocked.
//   - Paced — present returned early enough that it plainly had not blocked, so
//     Update held the frame. Onset = the scheduled boundary.
//   - VblankHeld — a kernel vblank timestamp was available (GOXPY_VBLANK), and
//     the hold advanced to the next boundary after it. Onset = the vblank, so
//     these are hardware-anchored despite having been held.
//
// WaitTotal/WaitMax cover the Paced frames only — the ones whose timestamps
// came from the schedule — so WaitTotal/(presents × frameDur) is the share of
// the run that was schedule-driven.
//
// No counter advances for presents made with VSync off (Update skips pacing
// entirely then), nor for the first present of the session, which has no
// previous flip to pace against. So the total is at most one less than the
// number of presents, and can be far less if VSync was toggled.
type PacingStats struct {
	Blocked    uint64        // present's own return was kept as the anchor
	Early      uint64        // subset of Blocked: returned early, but within slack
	Paced      uint64        // held to a synthesised boundary, which became the anchor
	VblankHeld uint64        // held against a measured kernel vblank
	WaitTotal  time.Duration // total time spent waiting, across Paced frames
	WaitMax    time.Duration // longest single wait, across Paced frames
	EarlyTotal time.Duration // total shortfall to the boundary, across Early frames
	EarlyMax   time.Duration // largest single shortfall
}

// Presents is the number of presents the tallies cover.
func (p PacingStats) Presents() uint64 {
	return p.Blocked + p.Paced + p.VblankHeld // Early is a subset of Blocked
}

// WaitMean is the average wait over the paced frames, or 0 if there were none.
func (p PacingStats) WaitMean() time.Duration {
	if p.Paced == 0 {
		return 0
	}
	return p.WaitTotal / time.Duration(p.Paced)
}

// EarlyMean is how far inside the nominal boundary a blocking present came
// back, averaged over the Early frames, or 0 if there were none. It is a phase
// offset between two frame grids, not a wait that was served.
func (p PacingStats) EarlyMean() time.Duration {
	if p.Early == 0 {
		return 0
	}
	return p.EarlyTotal / time.Duration(p.Early)
}

// PacingStats returns the tallies accumulated since the screen was created or
// ResetPacingStats was last called.
func (s *Screen) PacingStats() PacingStats {
	return PacingStats{
		Blocked:    s.blockedFrames,
		Early:      s.earlyFrames,
		Paced:      s.pacedFrames,
		VblankHeld: s.vblankHeldFrames,
		WaitTotal:  time.Duration(s.pacedWaitNS),
		WaitMax:    time.Duration(s.pacedWaitMaxNS),
		EarlyTotal: time.Duration(s.earlyNS),
		EarlyMax:   time.Duration(s.earlyMaxNS),
	}
}

// ResetPacingStats zeroes the tallies, so a measurement can exclude warm-up
// frames and cover exactly the frames it reports on.
func (s *Screen) ResetPacingStats() {
	s.blockedFrames, s.earlyFrames = 0, 0
	s.pacedFrames, s.vblankHeldFrames = 0, 0
	s.pacedWaitNS, s.pacedWaitMaxNS = 0, 0
	s.earlyNS, s.earlyMaxNS = 0, 0
}

// CenterToSDL converts center‑based coordinates to SDL top‑left based
// coordinates using either the current logical size, canvas offset, or the
// renderer output size as a fallback.
//
// IMPORTANT — axis convention: the center-based system has its origin (0,0) at
// the screen center and **+Y points UP** (like maths / vision-science plots),
// which is the OPPOSITE of SDL's top-left, Y-down pixel space. Note the "- y"
// below: a stimulus at a larger Y is drawn HIGHER on the screen. So to place a
// header above a box, give it a MORE POSITIVE Y; to place a caption below, a
// more negative Y. Getting this backwards (using negative Y for "up") is a
// recurring bug — everything renders vertically mirrored. All stimulus
// positions, mouse coordinates (Screen.MousePosition), and layout code use this
// convention.
func (s *Screen) CenterToSDL(x, y float32) (float32, float32) {
	if s.CanvasOffset != nil {
		return s.CanvasOffset.X + x, s.CanvasOffset.Y - y
	}
	if s.LogicalSize != nil {
		return s.LogicalSize.X/2 + x, s.LogicalSize.Y/2 - y
	}
	w, h, _ := s.Renderer.CurrentOutputSize()
	return float32(w)/2 + x, float32(h)/2 - y
}

// LogicalCenterToSDL converts center-based coordinates to SDL top-left based coordinates using specified dimensions.
func (s *Screen) LogicalCenterToSDL(x, y float32, width, height float32) (float32, float32) {
	return width/2 + x, height/2 - y
}

// CenteredRect returns the SDL destination rectangle for a w×h texture centered
// at the center-based position pos. It converts pos via CenterToSDL and offsets
// by half the size, factoring out the destX/destY + FRect idiom repeated by
// every texture-backed stimulus's Draw method.
func (s *Screen) CenteredRect(pos sdl.FPoint, w, h float32) *sdl.FRect {
	cx, cy := s.CenterToSDL(pos.X, pos.Y)
	return &sdl.FRect{X: cx - w/2, Y: cy - h/2, W: w, H: h}
}

// MousePosition returns the current mouse cursor position in the center-based
// coordinate system used by visual stimuli (0,0 = screen center).
//
// On HiDPI screens and whenever a logical presentation size has been set via
// SetLogicalSize, SDL's GetMouseState returns raw window-pixel coordinates
// that differ from the renderer's logical coordinate space. This method
// converts correctly using SDL_RenderCoordinatesFromWindow before applying
// the center-offset transform, so the returned (x, y) can be compared
// directly with stimulus positions.
func (s *Screen) MousePosition() (float32, float32) {
	_, wx, wy := sdl.GetMouseState()
	return s.WindowToCenter(wx, wy)
}

// WindowToCenter converts a point in window coordinates (an SDL mouse or
// finger position: top-left origin, Y down) into stimulus coordinates
// (centre origin, +Y up), through the logical presentation.
func (s *Screen) WindowToCenter(wx, wy float32) (float32, float32) {
	// Convert from window-pixel space to logical renderer space.
	lx, ly, err := s.Renderer.RenderCoordinatesFromWindow(wx, wy)
	if err != nil {
		lx, ly = wx, wy
	}
	// Convert from SDL top-left logical coords to center-based coords,
	// mirroring the inverse of CenterToSDL.
	if s.CanvasOffset != nil {
		return lx - s.CanvasOffset.X, s.CanvasOffset.Y - ly
	}
	if s.LogicalSize != nil {
		return lx - s.LogicalSize.X/2, s.LogicalSize.Y/2 - ly
	}
	w, h, _ := s.Renderer.CurrentOutputSize()
	return lx - float32(w)/2, float32(h)/2 - ly
}

// SetLogicalSize sets a device‑independent logical resolution for the
// renderer. All subsequent drawing operations are scaled to this size using
// SDL's logical presentation (letterboxed by default).
//
// Width and Height move with it. They are the drawing space, and after this
// call the drawing space is the one just named — leaving them at the window's
// size would put the two halves of the layout in different coordinate systems,
// with CenterToSDL positioning a stimulus in the logical space while code that
// sized it had measured against the window.
//
// The onset marker's square is not scaled with it: it stays in the presentation
// NewScreen set (see drawMarker). A display transform is recomputed for the new
// drawing space, so its shift stays the same number of screen pixels.
func (s *Screen) SetLogicalSize(width, height int32) error {
	s.LogicalSize = &sdl.FPoint{X: float32(width), Y: float32(height)}
	s.Width, s.Height = int(width), int(height)
	s.logical = &presentation{width, height, sdl.LOGICAL_PRESENTATION_LETTERBOX}
	if err := s.Renderer.SetLogicalPresentation(width, height, sdl.LOGICAL_PRESENTATION_LETTERBOX); err != nil {
		return err
	}
	if !s.transformed() {
		return nil
	}
	return s.applyTransform()
}

// SystemInfo holds SDL, renderer, and audio runtime properties captured once
// at experiment startup for inclusion in the data file metadata header.
// Together with DisplayInfo it provides a complete postmortem record of the
// software and hardware configuration used during a session.
type SystemInfo struct {
	SDLVersion     string  // SDL library version, e.g. "3.2.10"
	VideoDriver    string  // SDL video driver, e.g. "wayland", "x11", "windows"
	RendererName   string  // SDL renderer BACKEND, e.g. "opengl", "vulkan", "metal" — not the GPU
	GLRenderer     string  // OpenGL GL_RENDERER: the GPU/driver actually rendering; "" if unavailable
	PhysicalW      int32   // renderer output width in physical pixels (HiDPI-aware)
	PhysicalH      int32   // renderer output height in physical pixels
	LogicalW       int32   // logical window width (experiment coordinate space)
	LogicalH       int32   // logical window height
	Fullscreen     bool    // true when running in fullscreen mode
	FullscreenMode string  // "exclusive" or "desktop" — whether the compositor was bypassed
	VSync          int     // VSync state: 1=on, 0=off, -1=adaptive
	NominalHz      float64 // refresh rate SDL reports for the current display mode
	MeasuredHz     float64 // refresh rate measured at startup (CalibrateRefresh); 0 = not measured
	AudioDriver    string  // SDL audio driver, e.g. "pulseaudio", "alsa", "coreaudio"
	AudioDevice    string  // name of the device actually opened, e.g. "Scarlett Solo USB Analogue Stereo"
	AudioFormat    string  // audio sample format, e.g. "SDL_AUDIO_F32LE"
	AudioFreq      int32   // sample rate in Hz, e.g. 44100 or 48000
	AudioChannels  int32   // number of audio output channels (1=mono, 2=stereo)
	AudioFrames    int32   // hardware buffer size in sample frames
	VblankBackend  string  // kernel vblank clock in use; "" when onsets are estimated
	ShiftX         float32 // display transform (SetDisplayTransform) at startup: shift in screen pixels, +Y up
	ShiftY         float32
	Magnification  float32 // display magnification at startup; 1 = none
}

// GatherSystemInfo collects SDL and renderer properties from this Screen.
// Audio fields (AudioDriver, AudioDevice, AudioFormat, AudioFreq, AudioChannels,
// AudioFrames) are left at their zero values; the caller fills them in after
// opening the audio device.
func (s *Screen) GatherSystemInfo() SystemInfo {
	info := SystemInfo{
		SDLVersion:  sdl.GetVersion().String(),
		VideoDriver: sdl.GetCurrentVideoDriver(),
	}
	if s.Renderer != nil {
		if name, err := s.Renderer.Name(); err == nil {
			info.RendererName = name
		}
		if w, h, err := s.Renderer.RenderOutputSize(); err == nil {
			info.PhysicalW = w
			info.PhysicalH = h
		}
		if v, err := s.VSync(); err == nil {
			info.VSync = v
		}
		// Which GPU ran it — RendererName only says which SDL backend did.
		info.GLRenderer = glRendererString()
	}
	if d := s.FrameDuration(); d > 0 {
		info.NominalHz = float64(time.Second) / float64(d)
	}
	if s.Window != nil {
		info.Fullscreen = (s.Window.Flags() & sdl.WINDOW_FULLSCREEN) != 0
		if info.Fullscreen {
			// Exclusive vs desktop changes whether the compositor sits in the
			// presentation path, so results from the two are not comparable.
			// Record which one this session actually got.
			info.FullscreenMode = FullscreenPolicyInEffect().String()
		}
	}
	if s.LogicalSize != nil {
		info.LogicalW = int32(s.LogicalSize.X)
		info.LogicalH = int32(s.LogicalSize.Y)
	} else {
		info.LogicalW = int32(s.Width)
		info.LogicalH = int32(s.Height)
	}
	// Whether this run's onsets were measured against the display or estimated
	// from a schedule is the one fact a reader cannot recover afterwards, so it
	// goes in the file rather than the log.
	info.VblankBackend = s.VblankBackend()
	info.ShiftX, info.ShiftY, info.Magnification = s.DisplayTransform()
	return info
}

// DisplayInfo holds display properties queried once at experiment startup.
// It is intended to be logged into the .csv metadata header so that stimulus
// timing can be interpreted correctly during analysis.
type DisplayInfo struct {
	ID             uint32  // SDL display ID
	Name           string  // monitor name reported by the OS
	NativeW        int32   // native display width in pixels
	NativeH        int32   // native display height in pixels
	PixelDensity   float32 // HiDPI scale from display mode (1.0 = standard, 2.0 = Retina-style)
	ContentScale   float32 // OS content-scale factor (logical→physical; may differ from PixelDensity)
	RefreshRate    float32 // nominal refresh rate in Hz
	BitsPerPixel   uint8   // total bits per pixel (e.g. 32)
	BitsPerChannel uint8   // bits per colour channel (e.g. 8 for sRGB, 10 for HDR)
	PixelFormat    string  // human-readable pixel format name (e.g. "SDL_PIXELFORMAT_XRGB8888")
	BoundsX        int32   // display desktop origin X in screen coordinates
	BoundsY        int32   // display desktop origin Y in screen coordinates
	BoundsW        int32   // display desktop width in screen coordinates
	BoundsH        int32   // display desktop height in screen coordinates
}

// DisplayInfo queries the display properties for the screen's current window.
// Fields that cannot be determined are left at their zero values.
func (s *Screen) DisplayInfo() DisplayInfo {
	id := sdl.GetDisplayForWindow(s.Window)
	info := DisplayInfo{ID: uint32(id)}

	if name, err := id.Name(); err == nil {
		info.Name = name
	}
	if mode, err := id.CurrentDisplayMode(); err == nil && mode != nil {
		info.NativeW = mode.W
		info.NativeH = mode.H
		info.PixelDensity = mode.PixelDensity
		info.RefreshRate = mode.RefreshRate
		info.PixelFormat = mode.Format.Name()
		if details, err := mode.Format.Details(); err == nil && details != nil {
			info.BitsPerPixel = details.BitsPerPixel
			info.BitsPerChannel = details.Rbits
		}
	}
	if scale, err := id.ContentScale(); err == nil {
		info.ContentScale = scale
	}
	if bounds, err := id.Bounds(); err == nil && bounds != nil {
		info.BoundsX = bounds.X
		info.BoundsY = bounds.Y
		info.BoundsW = bounds.W
		info.BoundsH = bounds.H
	}
	return info
}

// Size returns the current renderer output size.
func (s *Screen) Size() (int32, int32, error) {
	w, h, err := s.Renderer.RenderOutputSize()
	return w, h, err
}

// TextureFromRGBA uploads raw RGBA pixel data to a GPU texture.
//
// It replaces the CreateSurfaceFrom → CreateTextureFromSurface pair, which
// cannot work in the browser (see [CreateSurfaceFrom]). Update copies the
// pixels into SDL's own memory, so this path is valid on every target.
//
// pitch is the number of bytes per row — w*4 for a full-width image.RGBA.
//
// The texture is created with BLENDMODE_BLEND, preserving what
// CreateTextureFromSurface did for a surface carrying an alpha channel;
// harmless for opaque pixels (alpha=255). Access is STATIC: these uploads
// happen once, not per frame. The caller owns the texture and must Destroy it.
func (s *Screen) TextureFromRGBA(w, h int, pixels []byte, pitch int) (*Texture, error) {
	texture, err := s.Renderer.CreateTexture(PIXELFORMAT_RGBA32, TEXTUREACCESS_STATIC, w, h)
	if err != nil {
		return nil, fmt.Errorf("apparatus.Screen.TextureFromRGBA: creating texture: %w", err)
	}
	if err := texture.Update(nil, pixels, int32(pitch)); err != nil {
		texture.Destroy()
		return nil, fmt.Errorf("apparatus.Screen.TextureFromRGBA: uploading pixels: %w", err)
	}
	if err := texture.SetBlendMode(BLENDMODE_BLEND); err != nil {
		texture.Destroy()
		return nil, fmt.Errorf("apparatus.Screen.TextureFromRGBA: setting blend mode: %w", err)
	}
	return texture, nil
}

// Clear clears the screen with the background color.
func (s *Screen) Clear() error {
	if err := s.Renderer.SetDrawColor(s.BgColor.R, s.BgColor.G, s.BgColor.B, s.BgColor.A); err != nil {
		return fmt.Errorf("apparatus.Screen.Clear: setting draw color: %w", err)
	}
	if err := s.Renderer.Clear(); err != nil {
		return fmt.Errorf("apparatus.Screen.Clear: %w", err)
	}
	return s.fillWholeTarget()
}

// fillWholeTarget paints the entire render target with the renderer's current
// draw color, on top of a clear that has just happened.
//
// This exists to defeat a presentation bug seen on Linux under a compositor
// (GNOME/Mutter, both native Wayland and Xwayland; reproduced on Intel Meteor
// Lake / i915 with the opengl, vulkan and software SDL renderers). A frame
// whose only content is SDL_RenderClear — no draw calls at all — is not
// reliably scanned out: the panel can hold a stale frame for seconds while the
// client and the compositor both report every frame presented on time. Adding
// one real draw call per frame makes the problem disappear. The same loop is
// perfect on the kmsdrm backend, where no compositor is involved.
//
// The rendered image is unchanged — the fill uses the colour Clear just used.
// Under a display transform the fill covers the viewport only; the clear has
// already painted the rest.
// Blend mode is forced to NONE for the fill and restored afterwards, because
// SDL_RenderClear ignores the blend mode while SDL_RenderFillRect honours it,
// and a translucent background colour would otherwise blend instead of replace.
func (s *Screen) fillWholeTarget() error {
	prev, err := s.Renderer.DrawBlendMode()
	if err != nil {
		return fmt.Errorf("apparatus.Screen.Clear: reading blend mode: %w", err)
	}
	if prev != sdl.BLENDMODE_NONE {
		if err := s.Renderer.SetDrawBlendMode(sdl.BLENDMODE_NONE); err != nil {
			return fmt.Errorf("apparatus.Screen.Clear: setting blend mode: %w", err)
		}
		defer func() { _ = s.Renderer.SetDrawBlendMode(prev) }()
	}
	if err := s.Renderer.RenderFillRect(nil); err != nil {
		return fmt.Errorf("apparatus.Screen.Clear: filling target: %w", err)
	}
	return nil
}

// ClearAndUpdate clears the screen with the background color and presents the buffer.
// It is a convenience for the common pattern Clear() then Update().
func (s *Screen) ClearAndUpdate() error {
	if err := s.Clear(); err != nil {
		return fmt.Errorf("apparatus.Screen.ClearAndUpdate: %w", err)
	}
	return s.Update()
}

// Update presents the rendered buffer and does not return until the frame
// boundary, so every Update occupies exactly one display frame.
//
// On desktop this maps to SDL_RenderPresent followed by a wait to the
// expected frame boundary — slept, with the last 2 ms spun (see paceToFrame,
// which explains why it is not spun outright). The wait exists because
// SDL_RenderPresent cannot be trusted to block until the retrace: under
// triple/mailbox buffering it queues the frame and returns immediately.
// That is not an exotic configuration — measured on Intel i915 + Wayland with
// a well-behaved 120 Hz panel, unaided presents still came back as little as
// 6.95 ms apart against an 8.33 ms frame. Where the driver does block
// correctly, the wait runs zero iterations and costs nothing, which is why
// this is unconditional rather than selected per platform: the correct
// behaviour is not predictable from GOOS, video driver, or window mode.
//
// Pacing is skipped when VSync is disabled, since a caller who turned VSync
// off wants frames as fast as the GPU produces them.
//
// In the browser (GOOS=js) present parks until the next requestAnimationFrame
// — the browser's VSYNC equivalent — because canvas updates are only
// composited when the page yields, and paceToFrame is a no-op there
// (see screen_present_js.go).
func (s *Screen) Update() error {
	// Ensure we are presenting the window, not a texture
	if s.Renderer.RenderTarget() != nil {
		if err := s.Renderer.SetRenderTarget(nil); err != nil {
			return fmt.Errorf("apparatus.Screen.Update: resetting render target: %w", err)
		}
	}
	// The onset marker's square goes on top of everything the caller drew.
	if s.marker != nil {
		if err := s.drawMarker(); err != nil {
			return fmt.Errorf("apparatus.Screen.Update: %w", err)
		}
	}
	if s.prePresent != nil {
		if err := s.prePresent(); err != nil {
			return fmt.Errorf("apparatus.Screen.Update: pre-present hook: %w", err)
		}
	}
	// The last moment the finished frame can be read back (see Capture). A
	// failed read is returned at the end, like a failed file write, and does not
	// stop the frame: returning here skipped the present, the onset stamp and
	// the marker code, so a debugging screenshot cost the trial its stimulus and
	// left an armed onset to be counted as Merged on the next flip.
	shot, shotPath, shotErr := s.takeScreenshot()
	// The deadline is one frame after the PREVIOUS frame's anchor, so it has to
	// be sampled before this frame overwrites it.
	anchor := s.anchorNS

	// 1. Submit.
	if err := s.present(); err != nil {
		return err
	}
	// 2. Hold to the frame boundary.
	if s.pacingEnabled() {
		s.paceToFrame(anchor)
	} else {
		// Nothing held this frame, and recordOnset must not think otherwise.
		// heldToTarget is only reset inside paceToFrame, so after SetVSync(0) a
		// screen whose last paced frame had been held kept reporting that
		// frame's scheduled boundary as the onset of every flip that followed.
		s.heldToTarget = false
	}
	// 3. Report. Deliberately last: the vblank read here is the one the frame
	// was scanned out at, which is a measurement. Reading it before the hold
	// would return the PREVIOUS frame's vblank, and predicting the next one
	// would be the synthesised timestamp this whole change exists to remove.
	s.recordOnset()
	// 4. The marker's code, right after the timestamp it marks.
	if s.marker != nil {
		s.marker.afterFlip(s.lastFlipNS)
	}
	// 4b. The flip hook (the experiment's event log), after the code: it
	// only queues a record, but the code is the timing-critical part.
	if s.flipHook != nil {
		s.flipHook(s.lastFlipNS)
	}
	// 5. A screenshot is written last, so that it delays neither the stamp
	// nor the code.
	if shotErr != nil {
		return fmt.Errorf("apparatus.Screen.Update: %w", shotErr)
	}
	if shot != nil {
		if err := saveScreenshot(shot, shotPath); err != nil {
			return fmt.Errorf("apparatus.Screen.Update: %w", err)
		}
	}
	return nil
}

// recordOnset decides what FlipTS will report for the frame just presented, and
// what the next frame's deadline is measured from.
//
// Preference order, and why:
//
//  1. The kernel's vblank timestamp. Measured, on the display's own clock, and
//     re-read every frame — so an inaccurate frameDur shifts the phase by a
//     constant instead of accumulating into a drift. That is the whole point:
//     the old schedule advanced by a nominal period and walked away from the
//     panel at whatever rate that period was wrong, 14 ms over eight minutes on
//     a Raspberry Pi 4.
//  2. The scheduled boundary, when pacing held the frame but no vblank clock is
//     available. Still synthesised, and now labelled as such.
//  3. The present's own return, when nothing held the frame.
//
// Case 2 is a deliberate departure from "never report a synthesised time". On a
// driver that does not block, the schedule is far STEADIER than the present
// return — 148 µs of spread across 1790 frames on a Radeon Pro W5700, against
// millisecond-scale jitter for the raw return. Dropping it would trade measured
// precision for accuracy that cannot be verified without a photodiode anyway.
// So it stays, and onsetSrc says so: vblank.Scheduled, distinct from
// vblank.PresentReturn for case 3, which is not synthesised at all — the driver
// blocked and its return is the display's own instant. Confirmed by photodiode
// on a Pi 4, 2026-08-16: 1000 cycles of case 3 tracked the photons to +0.01 ppm.
func (s *Screen) recordOnset() {
	if ts, src, ok := s.vblankOnset(); ok {
		s.lastFlipNS, s.anchorNS, s.onsetSrc = ts, ts, src
		s.anchorIsHW = src == vblank.HardwareVerified
		return
	}
	s.anchorIsHW = false
	// The two remaining cases are recorded apart, because they differ in the
	// only way that matters: one is a synthesised time and the other is not.
	// Labelling both "vsync-estimated" made a run whose every onset came from
	// the driver's own return indistinguishable, in the data file, from one
	// stamped entirely by the schedule.
	switch {
	case s.heldToTarget:
		s.lastFlipNS, s.anchorNS = s.pacedTargetNS, s.pacedTargetNS
		s.onsetSrc = vblank.Scheduled
	default:
		s.lastFlipNS, s.anchorNS = s.presentNS, s.presentNS
		s.onsetSrc = vblank.PresentReturn
	}
}

// vblankOnset queries the kernel for the vblank this frame was scanned out at.
//
// The backend is probed once, on the first flip rather than at construction, so
// a screen that is never presented to costs nothing and the probe's log line
// lands next to the run it describes.
func (s *Screen) vblankOnset() (uint64, vblank.Source, bool) {
	s.ensureVblank()
	if s.vbl == nil {
		return 0, vblank.Estimated, false
	}
	now := sdl.TicksNS()
	s.vbl.RecordFlip(now)
	ts, src, ok := s.vbl.OnsetForFlip(now)
	if !ok {
		return 0, vblank.Estimated, false
	}
	// A vblank no newer than the last one should now be impossible: the backend
	// resolves each frame against the vblank COUNT and waits for the one it
	// needs, so a stale stamp cannot come back. This used to extrapolate here
	// instead, which is precisely the synthesised timestamp that made onsets
	// land a frame away from the photons — it fired whenever the query beat the
	// IRQ, which on some machines was every frame for the first minute.
	//
	// Kept as an assertion rather than deleted: if it ever fires again the
	// sequence handling has regressed, and silently re-anchoring to a stale
	// stamp would leave the next deadline in the past and let the loop free-run.
	// Report it as an estimate so no run can mistake it for a measurement.
	if ts <= s.anchorNS {
		return 0, vblank.Estimated, false
	}
	return ts, src, true
}

// ensureVblank probes for a vblank clock once per screen.
//
// Both the first flip and GatherSystemInfo call it, because they can happen in
// either order: control.Experiment.Initialize gathers system info before the
// experiment has presented anything, and a lazy probe on first flip alone
// reported "none (onsets are estimated)" into the data file of a run whose
// onsets were in fact measured. A wrong provenance line is worse than none.
func (s *Screen) ensureVblank() {
	if s.vblChecked {
		return
	}
	s.vblChecked = true
	// Off unless GOXPY_VBLANK=on: the schedule anchors on itself and FlipTS
	// reports it. See vblank.Enabled for the photodiode measurements that made
	// this opt-in rather than the default.
	if !vblank.Enabled() {
		return
	}
	log.Printf("vblank: enabled by %s=on — onsets will be anchored on kernel vblank stamps (opt-in; see vblank.Enabled)", vblank.EnvOptIn)
	if t := vblank.AutoDetectFor(s.VblankTarget()); t.Precision() == vblank.HardwareVerified {
		s.vbl = t
		log.Printf("vblank: %s", t.Description())
	} else {
		_ = t.Close() // the fallback would echo back whatever we passed it
	}
}

// VblankTarget names the display this Screen is presenting to, so a vblank
// backend reads THAT head's vblanks and not whichever pipe answers first.
//
// Exported because Screen is not the only thing that opens a vblank clock:
// media/present and tests/test_vblank_drift open their own, and a drift test
// comparing this Screen's flips against another monitor's vblanks would report a
// drift that is nothing but the gap between two panels.
//
// A machine lighting two heads runs two clocks: on a Precision 5490 with an
// external monitor the internal panel is 1449 ppm off the external one, and the
// backend used to read whichever it found. See vblank/drm_crtc_linux.go for what
// that did to an eight-minute photodiode capture.
//
// The size comes from the same display mode as the frame period so the two
// cannot describe different displays. Where the mode is unreadable the size is
// left zero, which the backend treats as "match on the rate alone" rather than
// as a mismatch.
func (s *Screen) VblankTarget() vblank.Target {
	t := vblank.Target{FrameNS: uint64(s.FrameDuration())}
	id := sdl.GetDisplayForWindow(s.Window)
	if mode, err := id.CurrentDisplayMode(); err == nil && mode != nil {
		t.Width, t.Height = int(mode.W), int(mode.H)
	}
	return t
}

// OnsetSource reports how the timestamp FlipTS last returned was obtained.
//
// HardwareVerified means the kernel measured it against the display. Estimated
// means it came from the pacing schedule or the present's return, and can be
// wrong by an amount only a photodiode can establish. Written into every data
// file as sys vblank_source, so no run is ambiguous after the fact.
func (s *Screen) OnsetSource() vblank.Source { return s.onsetSrc }

// VblankStats reports how each frame's vblank was resolved, and whether the
// backend keeps such counts at all.
//
// Worth reading after any run made with the vblank clock enabled: the error it
// guards against — taking the previous frame's vblank because the query beat the
// IRQ — cannot be seen in the timestamps, which stay perfectly regular either
// way. WaitedForNext is how often the resolution had to name the vblank it
// wanted and wait, and SequenceGaps is how many frames the display advanced
// without the caller.
func (s *Screen) VblankStats() (vblank.Stats, bool) {
	s.ensureVblank()
	if s.vbl == nil {
		return vblank.Stats{}, false
	}
	r, ok := s.vbl.(vblank.StatsReporter)
	if !ok {
		return vblank.Stats{}, false
	}
	return r.Stats(), true
}

// VblankBackend names the vblank clock in use, or "" when there is none.
func (s *Screen) VblankBackend() string {
	s.ensureVblank()
	if s.vbl == nil {
		// Distinguish "this machine has none" from "nobody asked": a run made
		// without the opt-in must not look like a machine that lacks the
		// hardware, or the arms of a comparison cannot be told apart afterwards.
		if !vblank.Enabled() {
			return "not requested (set " + vblank.EnvOptIn + "=on to anchor onsets on kernel vblanks)"
		}
		return ""
	}
	return s.vbl.Description()
}

// Flip is an alias for Update and presents the backbuffer to the display,
// returning at the frame boundary.
func (s *Screen) Flip() error {
	return s.Update()
}

// pacingEnabled reports whether Update should hold to the frame boundary. It
// caches the renderer's VSync state — querying SDL every frame is avoidable
// work on this path — and SetVSync refreshes the cache.
func (s *Screen) pacingEnabled() bool {
	if !s.vsyncKnown {
		v, err := s.Renderer.VSync()
		if err != nil {
			v = 1 // assume VSync is on; pacing is the safe default
		}
		s.vsyncCached, s.vsyncKnown = int(v), true
	}
	return s.vsyncCached != 0
}

// FlipTS presents the backbuffer (like Flip) and immediately captures the
// SDL nanosecond timestamp after the flip completes.
//
// The returned timestamp is in the same nanosecond reference frame as SDL3
// event timestamps (sdl.TicksNS()), so it can be directly subtracted from
// the Timestamp field of a KeyboardEvent or MouseButtonEvent to compute
// a hardware-precision reaction time:
//
//	onset, _ := screen.FlipTS()
//	key, eventTS, _ := kb.GetKeyEventTS(keys, -1)
//	rtNS := int64(eventTS - onset)
func (s *Screen) FlipTS() (uint64, error) {
	if err := s.Update(); err != nil {
		return 0, fmt.Errorf("apparatus.Screen.FlipTS: %w", err)
	}
	// Update already stamped this flip — present() records the time it
	// returned, which paceToFrame keeps whenever the driver blocked to the
	// retrace on its own, and replaces with the scheduled frame boundary when
	// it did not (see paceToFrame: on a non-blocking driver there is no
	// hardware instant to report, and the spin exit is the wrong thing to
	// return because its error accumulates). Reading the clock again here would
	// be a third sdl.TicksNS() call per flip for a value already in hand, a few
	// nanoseconds later.
	return s.lastFlipNS, nil
}

// SetVSync toggles vertical synchronization.
// vsync: 1 to enable, 0 to disable, -1 for adaptive vsync.
//
// Turning VSync off also turns off Update's frame pacing — see pacingEnabled.
func (s *Screen) SetVSync(vsync int) error {
	if err := s.Renderer.SetVSync(int32(vsync)); err != nil {
		return err
	}
	s.vsyncCached, s.vsyncKnown = vsync, true
	return nil
}

// FrameDuration returns the nominal duration of one display frame, taken from
// the screen's current display mode.
// Falls back to 60 Hz if the refresh rate cannot be queried.
//
// It reads the mode's exact rational rate (RefreshRateNumerator /
// RefreshRateDenominator) in preference to the RefreshRate float, because SDL3
// rounds that float to two decimal places and the rounding is not small on the
// scale this is used at. Measured 2026-08-16:
//
//	                        SDL RefreshRate   exact rational   error
//	Precision 5490 (Wayland)   60.0400 Hz      60038/1000      +33.3 ppm
//	Raspberry Pi 4 (kmsdrm)    60.0200 Hz   108000000/1799408   +4.3 ppm
//
// Where the driver does not block, this value IS the rate the flip timestamps
// advance at, so its error is the drift rate against the panel — 33 ppm is
// 16 ms over an eight-minute block, a whole frame. It also sets the frame grid
// the vblank path counts on and the slack in paceToFrame, so it is worth having
// exact everywhere.
//
// What remains after this is the source's own quantisation, and it differs by
// backend: kmsdrm derives the rational from clock/(htotal x vtotal) and is
// exact, while Wayland reports whole mHz — 1 mHz at 60 Hz is 16.7 ppm, so on
// that path the mode cannot be trusted below about 8 ppm however it is read.
// The Pi 4 figure above was confirmed against modetest: mode #0 is
// 108000 kHz / (1688 x 1066) = 60.019740 Hz, and the loop's measured cadence
// over four runs was +5.55 ppm from the rounded value, of which +4.33 is this.
// Confirmed by re-measuring after the change: the same figure reads +0.64 ppm,
// so this accounted for 4.9 of the 5.55 and what remains is the slew between
// CLOCK_MONOTONIC and the pixel clock (-0.9 ppm, measured separately). That the
// residual is sub-ppm also says the Pi's system counter and its pixel clock
// derive from one oscillator: an independent crystal would show tens of ppm,
// which is the range a monitor's own clock lives in and the reason it never
// entered any of these numbers — on a fixed-refresh digital link the source
// generates the cadence and the panel slaves to it.
func (s *Screen) FrameDuration() time.Duration {
	return FrameDurationForDisplay(sdl.GetDisplayForWindow(s.Window))
}

// FrameDurationForDisplay is FrameDuration for a display this process has not
// opened a window on — the same reading, available before a Screen exists, so a
// harness can size a capture window or a tone without being told the rate.
// Keeping one implementation matters more than the convenience: the exact
// rational is easy to forget, and a second copy would quietly go back to the
// rounded float.
func FrameDurationForDisplay(id sdl.DisplayID) time.Duration {
	var hz float32 = 60.0
	if mode, err := id.CurrentDisplayMode(); err == nil && mode != nil {
		// int64 throughout: the denominator is a pixel count (under 1e7) and
		// time.Second is 1e9, so the product cannot overflow, and doing it in
		// integers avoids reintroducing a rounding of our own.
		if mode.RefreshRateNumerator > 0 && mode.RefreshRateDenominator > 0 {
			return time.Duration(int64(time.Second) *
				int64(mode.RefreshRateDenominator) / int64(mode.RefreshRateNumerator))
		}
		if mode.RefreshRate > 0 {
			hz = mode.RefreshRate
		}
	}
	return time.Duration(float64(time.Second) / float64(hz))
}

// VSync returns the current VSync state.
func (s *Screen) VSync() (int, error) {
	v, err := s.Renderer.VSync()
	return int(v), err
}

// CalibrateRefresh measures the display's actual frame period by presenting n
// frames and returning the median interval between them.
//
// It deliberately bypasses Update's pacing and presents directly, so what it
// reports is the unaided driver behaviour — otherwise it would simply measure
// the pacing spin and always agree with the nominal rate.
//
// Compare the result against FrameDuration to catch the three configurations
// that silently corrupt stimulus timing:
//
//   - measured ≈ nominal — the normal case.
//   - measured well BELOW nominal — SDL_RenderPresent is not blocking to the
//     retrace (triple/mailbox buffering). Update's pacing covers this.
//   - measured well ABOVE nominal — frames are being dropped before they reach
//     the panel (a compositor throttling an unfocused or occluded window will
//     do this, as will a GPU that cannot keep up). Pacing CANNOT fix this; it
//     enforces a minimum frame time, not a maximum.
//
// Each frame is a real Clear (which fills the target), never a bare present:
// a frame carrying no draw calls is not reliably scanned out (see
// fillWholeTarget).
func (s *Screen) CalibrateRefresh(n int) (time.Duration, error) {
	if n < 2 {
		return 0, fmt.Errorf("apparatus.Screen.CalibrateRefresh: need at least 2 frames, got %d", n)
	}
	intervals := make([]time.Duration, 0, n-1)
	var prev uint64
	for i := 0; i < n; i++ {
		if err := s.Clear(); err != nil {
			return 0, fmt.Errorf("apparatus.Screen.CalibrateRefresh: %w", err)
		}
		if s.Renderer.RenderTarget() != nil {
			if err := s.Renderer.SetRenderTarget(nil); err != nil {
				return 0, fmt.Errorf("apparatus.Screen.CalibrateRefresh: resetting render target: %w", err)
			}
		}
		if err := s.present(); err != nil {
			return 0, fmt.Errorf("apparatus.Screen.CalibrateRefresh: %w", err)
		}
		now := sdl.TicksNS()
		if prev != 0 {
			intervals = append(intervals, time.Duration(now-prev))
		}
		prev = now
	}
	// The pacer's baseline is now a bare present rather than a paced flip;
	// leaving it would make the first Update after calibration pace against it.
	// That is harmless (it is at most one frame old) and self-correcting.
	sort.Slice(intervals, func(i, j int) bool { return intervals[i] < intervals[j] })
	return intervals[len(intervals)/2], nil
}

// There is deliberately no "wait for n VSYNC edges" method.
//
// Nothing in SDL3 exposes the retrace on its own — there is no SDL_WaitVBlank —
// so the only way to be locked to the display is to present a frame, and a
// frame that carries no draw calls is not reliably scanned out under a
// compositor (see fillWholeTarget). A hold must therefore redraw its content
// once per frame:
//
//	for i := 0; i < n; i++ {
//	    screen.Clear()
//	    stim.Draw(screen)
//	    screen.Flip()
//	}
//
// control.Experiment.ShowFrames and control.Experiment.BlankFrames wrap that
// loop. An earlier WaitFrames(n) re-cleared with the renderer's *current* draw
// color instead of redrawing, which silently painted the whole screen with
// whichever color the last stimulus happened to leave set.

// RefreshRate returns the display's nominal refresh rate in Hz when VSync is
// enabled, or 0 if VSync is disabled or the rate cannot be queried.
//
// The value comes from the OS display mode (same source as FrameDuration).
// Use the frames sub-test in tests/Timing-Tests for a hardware-verified
// measurement.
func (s *Screen) RefreshRate() float32 {
	v, err := s.VSync()
	if err != nil || v == 0 {
		return 0
	}
	id := sdl.GetDisplayForWindow(s.Window)
	mode, err := id.CurrentDisplayMode()
	if err != nil || mode == nil {
		return 0
	}
	// Same source and same preference as FrameDuration, so the two cannot
	// disagree: the exact rational first, SDL's rounded float only as a
	// fallback.
	if mode.RefreshRateNumerator > 0 && mode.RefreshRateDenominator > 0 {
		return float32(float64(mode.RefreshRateNumerator) / float64(mode.RefreshRateDenominator))
	}
	if mode.RefreshRate > 0 {
		return mode.RefreshRate
	}
	return 0
}

// Destroy cleans up the window and renderer.
func (s *Screen) Destroy() {
	if s.vbl != nil {
		_ = s.vbl.Close()
		s.vbl = nil
	}
	if s.Renderer != nil {
		s.Renderer.Destroy()
	}
	if s.Window != nil {
		s.Window.Destroy()
	}
}
