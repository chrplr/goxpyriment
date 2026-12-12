// Part of goxpyriment. Licensed under the Apache License, Version 2.0 (see LICENSE.txt).
//
// Browser-side support for phones and tablets, installed once by
// apparatus/mobile_js.go (build tag js) into whatever page runs the
// experiment: wasmsdl's default page, the generated launcher, a custom
// web/index.html or a JATOS component. Everything here is plain JS: none of it
// calls back into Go, so none of it breaks once the Go program has exited.
//
//   goxpy.setup({pad, aspect})  choose the layout before the window exists
//   goxpy.region()              the canvas box, in CSS px, for the window size
//   goxpy.canvasCreated(w, h)   SDL sized the canvas to w×h CSS px: place it
//   goxpy.setKeys(json)         show one button per key (see padKeys in Go)
//   goxpy.remove()              take the pad away at the end of the session
//   goxpy.info()                layout facts for the -info.txt, as JSON
//   goxpy.lag()                 input-lag summary, as JSON
(() => {
  if (window.goxpy) return;
  const MIN_PAD = 110;      // CSS px kept for the buttons below / beside the stimulus
  const QUIT_ARM_MS = 3000; // the Quit button needs a second tap within this

  const st = {
    fit: false, pad: false, aspect: 4 / 3,
    canvasW: 0, canvasH: 0, keysJSON: '', keys: [],
    lag: { n: 0, sum: 0, max: 0 },
  };
  const g = window.goxpy = { state: st };

  // ── Input lag ───────────────────────────────────────────────────────────
  // SDL stamps an input event when its JS handler runs, not when the browser
  // received it (event.timeStamp). The difference is how late every RT in the
  // browser is, so it is measured on each session. Trusted events only: the
  // pad's own synthetic key presses are not input.
  const noteLag = (e) => {
    if (!e.isTrusted || !(e.timeStamp > 0)) return;
    const d = performance.now() - e.timeStamp;
    if (!(d >= 0) || d > 10000) return;
    st.lag.n++; st.lag.sum += d; if (d > st.lag.max) st.lag.max = d;
  };
  for (const t of ['keydown', 'pointerdown']) window.addEventListener(t, noteLag, { capture: true, passive: true });
  g.lag = () => JSON.stringify({ n: st.lag.n, mean: st.lag.n ? st.lag.sum / st.lag.n : 0, max: st.lag.max });

  g.touchDevice = () => !!(window.matchMedia && matchMedia('(pointer: coarse)').matches);

  const canvas = () => (window.Module && Module.canvas) || document.getElementById('canvas');

  // A phone lays out a page without a viewport meta 980 px wide and lets the
  // participant pinch-zoom it. Both break the layout below.
  function fixViewportMeta() {
    let m = document.querySelector('meta[name=viewport]');
    if (!m) { m = document.createElement('meta'); m.name = 'viewport'; document.head.appendChild(m); }
    m.content = 'width=device-width, initial-scale=1, maximum-scale=1, user-scalable=no, viewport-fit=cover';
    for (const s of [document.documentElement.style, document.body.style]) {
      s.overscrollBehavior = 'none';
      s.touchAction = 'none';
    }
    document.body.style.overflow = 'hidden';
  }

  function viewport() {
    const vv = window.visualViewport;
    const w = Math.floor(vv ? vv.width : document.documentElement.clientWidth);
    const h = Math.floor(vv ? vv.height : document.documentElement.clientHeight);
    return { w, h, portrait: h >= w };
  }

  // The canvas box and the pad boxes for the current viewport. With the pad,
  // the canvas has the stimulus aspect exactly, so a rotation only rescales it:
  // portrait puts it on top and the pad below; landscape centres it with a pad
  // column on each side, one per thumb. Without the pad it is the viewport.
  function computeLayout() {
    const v = viewport(), a = st.aspect;
    if (!st.pad) return { v, canvas: { x: 0, y: 0, w: v.w, h: v.h }, pads: [] };
    if (v.portrait) {
      let w = v.w, h = Math.round(v.w / a);
      if (h > v.h - MIN_PAD) { h = v.h - MIN_PAD; w = Math.round(h * a); }
      return { v, canvas: { x: Math.round((v.w - w) / 2), y: 0, w, h },
               pads: [{ x: 0, y: h, w: v.w, h: v.h - h }] };
    }
    let h = v.h, w = Math.round(v.h * a);
    if (w > v.w - 2 * MIN_PAD) { w = v.w - 2 * MIN_PAD; h = Math.round(w / a); }
    const x = Math.round((v.w - w) / 2), y = Math.round((v.h - h) / 2);
    return { v, canvas: { x, y, w, h },
             pads: [{ x: 0, y: 0, w: x, h: v.h }, { x: x + w, y: 0, w: v.w - x - w, h: v.h }] };
  }

  g.setup = (opts) => {
    st.fit = true;
    st.pad = !!opts.pad;
    if (opts.aspect > 0) st.aspect = opts.aspect;
    fixViewportMeta();
    if (st.pad) buildPad();
  };

  g.region = () => {
    const c = computeLayout().canvas;
    return JSON.stringify({ w: c.w, h: c.h });
  };

  g.canvasCreated = (w, h) => {
    st.canvasW = w; st.canvasH = h;
    layout();
  };

  // Place the canvas in its box with a uniform scale. SDL's window is not
  // resized on rotation: resizing clears the canvas, which would blank a
  // stimulus the participant is still answering. A uniform transform keeps
  // Emscripten's pointer mapping right (it goes through getBoundingClientRect);
  // object-fit would not.
  function layout() {
    if (!st.fit) return;
    const L = computeLayout(), c = canvas();
    if (c && st.canvasW > 0) {
      const s = Math.min(L.canvas.w / st.canvasW, L.canvas.h / st.canvasH);
      const cs = c.style;
      cs.position = 'fixed'; cs.margin = '0'; cs.transformOrigin = '0 0';
      cs.left = Math.round(L.canvas.x + (L.canvas.w - st.canvasW * s) / 2) + 'px';
      cs.top = Math.round(L.canvas.y + (L.canvas.h - st.canvasH * s) / 2) + 'px';
      cs.transform = s === 1 ? 'none' : 'scale(' + s + ')';
      cs.touchAction = 'none';
    }
    st.last = L;
    if (st.pad) placePad(L);
  }
  for (const t of ['resize', 'orientationchange']) window.addEventListener(t, () => layout());
  if (window.visualViewport) visualViewport.addEventListener('resize', () => layout());

  // ── Response pad ────────────────────────────────────────────────────────
  let padEls = [], quitBtn = null, quitTimer = 0;

  const css = `
  .goxpy-pad { position: fixed; z-index: 20; display: flex; flex-direction: column;
    box-sizing: border-box; padding: 10px; gap: 10px; background: #111;
    touch-action: none; user-select: none; -webkit-user-select: none;
    -webkit-touch-callout: none; font-family: system-ui, sans-serif; }
  .goxpy-keys { flex: 1; display: flex; gap: 10px; min-height: 0; }
  .goxpy-pad.col .goxpy-keys { flex-direction: column; }
  .goxpy-key { flex: 1; display: flex; align-items: center; justify-content: center;
    min-width: 0; min-height: 0; border-radius: 14px; border: 2px solid #555;
    background: #262626; color: #eee; font-size: 28px; font-weight: 600;
    text-align: center; padding: 4px; overflow: hidden; }
  .goxpy-key.down { background: #4a4a4a; border-color: #999; }
  .goxpy-quit { flex: 0 0 34px; align-self: flex-end; display: flex; align-items: center;
    padding: 0 14px; border-radius: 17px; border: 1px solid #444; color: #999;
    font-size: 14px; background: #1b1b1b; }
  .goxpy-quit.armed { color: #fff; background: #7a1f1f; border-color: #b33; }`;

  const ESC = { key: 'Escape', code: 'Escape', keyCode: 27 };

  function buildPad() {
    if (padEls.length) return;
    const style = document.createElement('style');
    style.id = 'goxpy-pad-style'; style.textContent = css;
    document.head.appendChild(style);
    for (let i = 0; i < 2; i++) {
      const p = document.createElement('div');
      p.className = 'goxpy-pad';
      p.style.display = 'none';
      const keys = document.createElement('div');
      keys.className = 'goxpy-keys';
      p.appendChild(keys);
      // Keep focus on the canvas: SDL takes keys only while it has focus.
      p.addEventListener('pointerdown', (e) => e.preventDefault());
      p.addEventListener('contextmenu', (e) => e.preventDefault());
      document.body.appendChild(p);
      padEls.push(p);
    }
    quitBtn = document.createElement('div');
    quitBtn.className = 'goxpy-quit';
    quitBtn.textContent = '✕ Quit';
    quitBtn.addEventListener('pointerdown', (e) => {
      e.preventDefault();
      if (quitBtn.classList.contains('armed')) {
        clearTimeout(quitTimer);
        disarm();
        sendKey(ESC, 'keydown');
        sendKey(ESC, 'keyup');
        return;
      }
      quitBtn.classList.add('armed');
      quitBtn.textContent = 'Tap again to quit';
      quitTimer = setTimeout(disarm, QUIT_ARM_MS);
    });
  }
  function disarm() { quitBtn.classList.remove('armed'); quitBtn.textContent = '✕ Quit'; }

  // SDL's Emscripten backend listens for key events that reach the window; it
  // takes the scancode from .code and stamps the event when the handler runs,
  // as for a physical key.
  function sendKey(k, type) {
    const target = canvas() || window;
    target.dispatchEvent(new KeyboardEvent(type, {
      key: k.key, code: k.code, keyCode: k.keyCode, which: k.keyCode,
      bubbles: true, cancelable: true,
    }));
  }

  function makeKey(k) {
    const b = document.createElement('div');
    b.className = 'goxpy-key';
    b.textContent = k.label;
    b.dataset.code = k.code;
    let down = false;
    const release = () => {
      if (!down) return;
      down = false; b.classList.remove('down');
      sendKey(k, 'keyup');
    };
    b.addEventListener('pointerdown', (e) => {
      e.preventDefault();
      if (down) return;
      down = true; b.classList.add('down');
      try { b.setPointerCapture(e.pointerId); } catch (_) {}
      sendKey(k, 'keydown');
    });
    b.addEventListener('pointerup', release);
    b.addEventListener('pointercancel', release);
    b.addEventListener('lostpointercapture', release);
    return b;
  }

  // Split the keys over the pads: all in the one portrait row; in landscape
  // the first half to the left column and the rest to the right, so the
  // left-hand keys go to the left thumb. A single key appears on both sides.
  function renderKeys() {
    if (!padEls.length) return;
    const L = st.last || computeLayout();
    const two = L.pads.length === 2;
    let groups = [st.keys, []];
    if (two && st.keys.length === 1) groups = [st.keys, st.keys];
    else if (two) {
      const half = Math.ceil(st.keys.length / 2);
      groups = [st.keys.slice(0, half), st.keys.slice(half)];
    }
    padEls.forEach((p, i) => p.firstChild.replaceChildren(...groups[i].map(makeKey)));
    const quitHost = padEls[two ? 1 : 0];
    if (quitBtn.parentNode !== quitHost) quitHost.appendChild(quitBtn);
  }

  function placePad(L) {
    const two = L.pads.length === 2;
    padEls.forEach((p, i) => {
      const r = L.pads[i];
      if (!r || r.w < 1 || r.h < 1) { p.style.display = 'none'; return; }
      Object.assign(p.style, { display: 'flex', left: r.x + 'px', top: r.y + 'px', width: r.w + 'px', height: r.h + 'px' });
      p.classList.toggle('col', two);
    });
    renderKeys();
  }

  g.setKeys = (json) => {
    if (!st.pad || json === st.keysJSON) return;
    st.keysJSON = json;
    st.keys = JSON.parse(json) || [];
    renderKeys();
  };

  g.remove = () => {
    padEls.forEach((p) => p.remove());
    padEls = [];
    const s = document.getElementById('goxpy-pad-style');
    if (s) s.remove();
    st.pad = false;
  };

  g.info = () => {
    const v = viewport();
    return JSON.stringify({
      touch: g.touchDevice(), pad: st.pad, fit: st.fit,
      vw: v.w, vh: v.h, dpr: window.devicePixelRatio || 1,
      orientation: v.portrait ? 'portrait' : 'landscape',
      cw: st.canvasW, ch: st.canvasH,
      ua: navigator.userAgent,
    });
  };
})();
