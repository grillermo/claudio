'use strict';
// The footer mic, inside the iOS app only (?client=ios with window.webkit.messageHandlers.claudio):
// speech cannot be recorded in the page, so the app records and transcribes it (ReviewWebView's
// coordinator, LiveDictation) and writes the words back through window.RVMic below.
//
// Gestures (web/dictate.js, decide): tap to start, tap to stop; while recording, hold to throw
// this recording's words away, and slide off the button before letting go to keep recording.
//
// The target is the comment box or the note, whichever has focus; with neither, the comments
// panel opens with the note focused. The field is read-only while recording; words go at its END
// and fire an input event, so the draft memory (web/drafts.js) and the summary keep up.
//
// Messages to the app (ClaudioCore ReviewMicMessage), each with this recording's `session`:
//   mic.start {text}   mic.text {text} (the user typed)   mic.stop   mic.cancel
// Calls from the app (ClaudioCore ReviewMicScript):
//   RVMic.started(s)  RVMic.apply(s, base, next)  RVMic.finished(s)  RVMic.failed(s, message)
(function () {
  const RV = window.RV;
  const D = window.RVDictate;
  const { el, $ } = RV;

  let phase = 'idle'; // 'idle' | 'starting' | 'recording' | 'finishing'
  let session = 0;
  let target = null; // the textarea being dictated into
  let snapshot = ''; // its text when this recording started, put back on cancel
  let wasReadOnly = false; // the target's readOnly before recording made it read-only
  let writing = false; // an input event of our own write, not typing
  let press = null; // the finger on the button: { id, t0, inside, timer }
  let pressEndedAt = -1e9; // the click after a handled press is not a second tap
  let button = null;
  let waiters = []; // settle() promises, resolved when the recording ends

  function handler() {
    const w = window.webkit;
    return (w && w.messageHandlers && w.messageHandlers.claudio) || null;
  }

  function post(msg) {
    try { const h = handler(); if (h) h.postMessage(msg); } catch (e) { /* app gone */ }
  }

  const now = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());

  // --- the button ---
  const NS = 'http://www.w3.org/2000/svg';
  function icon(d, filled) {
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'ico' + (filled ? ' filled' : ''));
    svg.setAttribute('aria-hidden', 'true');
    for (const one of d) {
      const p = document.createElementNS(NS, 'path');
      p.setAttribute('d', one);
      svg.append(p);
    }
    return svg;
  }
  const ICONS = {
    mic: () => icon(['M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3z', 'M5 11a7 7 0 0 0 14 0', 'M12 18v3']),
    stop: () => icon(['M7 7h10v10H7z'], true),
    discard: () => icon(['M6 6l12 12', 'M18 6L6 18']),
    wait: () => icon(['M12 4a8 8 0 1 0 8 8']),
  };

  const LABELS = {
    idle: 'Dictate',
    starting: 'Starting dictation',
    recording: 'Stop dictation. Hold to discard it',
    arming: 'Release to discard dictation, slide off to keep recording',
    finishing: 'Finishing dictation',
  };

  function shown() {
    if (phase === 'recording' && press && D.cancelArmed(phase, now() - press.t0, press.inside)) return 'arming';
    return phase;
  }

  let lastShown = '';
  function render() {
    if (!button) return;
    const s = shown();
    if (s === lastShown) return;
    if (s === 'arming') RV.toast('Release to discard. Slide off to keep recording.');
    lastShown = s;
    button.dataset.state = s;
    button.setAttribute('aria-label', LABELS[s]);
    button.setAttribute('aria-pressed', phase === 'idle' ? 'false' : 'true');
    const ico = s === 'recording' ? 'stop' : s === 'arming' ? 'discard' : s === 'idle' ? 'mic' : 'wait';
    button.replaceChildren(ICONS[ico]());
  }

  function inside(e) {
    const r = button.getBoundingClientRect();
    return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
  }

  function endPress() {
    if (press) clearTimeout(press.timer);
    press = null;
    pressEndedAt = now();
  }

  function act(action) {
    if (action === 'start') start();
    else if (action === 'stop') stop();
    else if (action === 'cancel') cancel();
    render();
  }

  function build() {
    const b = el('button', { type: 'button', id: 'mic', class: 'btn mic-btn', 'data-state': 'idle' });
    // The comment box or note keeps focus (and the keyboard stays up) while the mic is pressed.
    b.addEventListener('mousedown', (e) => e.preventDefault());
    b.addEventListener('touchstart', (e) => e.preventDefault(), { passive: false });
    b.addEventListener('pointerdown', (e) => {
      if (e.button) return;
      e.preventDefault();
      if (press) clearTimeout(press.timer);
      press = { id: e.pointerId, t0: now(), inside: true, timer: setTimeout(render, D.HOLD_MS) };
      try { b.setPointerCapture(e.pointerId); } catch (err) { /* not supported */ }
      render();
    });
    b.addEventListener('pointermove', (e) => {
      if (!press || e.pointerId !== press.id) return;
      press.inside = inside(e);
      render();
    });
    b.addEventListener('pointerup', (e) => {
      if (!press || e.pointerId !== press.id) return;
      const held = now() - press.t0;
      const isInside = inside(e);
      endPress();
      act(D.decide(phase, held, isInside));
    });
    b.addEventListener('pointercancel', () => { endPress(); render(); });
    // Keyboard and VoiceOver: a click with no press before it is a tap.
    b.addEventListener('click', (e) => {
      e.preventDefault();
      if (now() - pressEndedAt < 800) return;
      act(D.decide(phase, 0, true));
    });
    return b;
  }

  // The footer asks for the button (web/panel.js, buildDecide): only inside the app.
  RV.micButton = function () {
    if (!RV.state.ios || !handler()) return null;
    button = build();
    lastShown = '';
    render();
    return button;
  };

  // --- recording ---
  function eligible(t) {
    return !!t && t.tagName === 'TEXTAREA' && t.isConnected !== false
      && (t.id === 'note' || !!(t.closest && t.closest('#composer')));
  }

  // The focused comment box or note; else the open comment box; else the note, panel opened.
  function pickTarget() {
    if (eligible(document.activeElement)) return document.activeElement;
    const box = $('#composer');
    const ta = box && !box.hidden ? $('textarea', box) : null;
    if (ta) { ta.focus(); return ta; }
    if (!$('#note')) return null;
    RV.focusNote();
    return $('#note');
  }

  // Sets the field's text as typing would: an input event, and the caret kept where it was
  // when the text before it did not change.
  function setValue(t, value) {
    if (t.value === value) return;
    const focused = document.activeElement === t;
    const old = t.value;
    const s0 = t.selectionStart, e0 = t.selectionEnd;
    writing = true;
    try {
      t.value = value;
      if (focused && e0 < old.length && e0 <= value.length && value.slice(0, e0) === old.slice(0, e0)) {
        t.setSelectionRange(s0, e0);
      }
      t.dispatchEvent(new Event('input', { bubbles: true }));
    } finally {
      writing = false;
    }
  }

  function onTyped(e) {
    if (writing || phase === 'idle' || e.target !== target) return;
    post({ type: 'mic.text', session, text: target.value });
  }

  function start() {
    const t = pickTarget();
    if (!t || t.readOnly) return; // read-only: a comment being sent
    target = t;
    session += 1;
    snapshot = t.value;
    wasReadOnly = t.readOnly;
    t.readOnly = true;
    phase = 'starting';
    t.addEventListener('input', onTyped);
    post({ type: 'mic.start', session, text: t.value });
  }

  function stop() {
    if (phase !== 'starting' && phase !== 'recording') return;
    phase = 'finishing';
    post({ type: 'mic.stop', session });
    render();
  }

  // The words of this recording go; the field is put back as it was when it started.
  function cancel() {
    const t = target;
    const s = session;
    end();
    if (t && t.isConnected !== false) setValue(t, snapshot);
    post({ type: 'mic.cancel', session: s });
    RV.toast('Dictation discarded.');
  }

  function end() {
    if (target) {
      target.removeEventListener('input', onTyped);
      target.readOnly = wasReadOnly;
    }
    target = null;
    phase = 'idle';
    render();
    const w = waiters;
    waiters = [];
    w.forEach((resolve) => resolve());
  }

  // The app's side. Calls for another session (one already ended here) are ignored.
  window.RVMic = {
    started(s) {
      if (s !== session || phase !== 'starting') return;
      phase = 'recording';
      render();
    },
    apply(s, base, next) {
      if (s !== session || phase === 'idle' || !target) return;
      if (target.isConnected === false) { // the comment box was closed: nowhere to write
        const gone = session;
        end();
        post({ type: 'mic.cancel', session: gone });
        return;
      }
      setValue(target, D.splice(target.value, base, next));
    },
    finished(s) {
      if (s === session && phase !== 'idle') end();
    },
    failed(s, message) {
      if (s !== session || phase === 'idle') return;
      end();
      RV.toast(message || 'Dictation failed.');
    },
  };

  RV.mic = {
    active: () => phase !== 'idle',
    // Stops a recording and finalizes its words; nothing when idle.
    halt: stop,
    // Resolves once no recording is going on: stops one first and waits for its last words
    // (at most `ms`, then the words written so far stay). Used before sending a decision.
    settle(ms = 10000) {
      if (phase === 'idle') return Promise.resolve();
      stop();
      return new Promise((resolve) => {
        const timer = setTimeout(() => {
          if (phase === 'idle') return;
          const gone = session;
          end();
          post({ type: 'mic.cancel', session: gone });
        }, ms);
        waiters.push(() => { clearTimeout(timer); resolve(); });
      });
    },
  };

  // Leaving the page (the app in the background, another screen): stop and keep the words.
  document.addEventListener('visibilitychange', () => { if (document.hidden) stop(); });
  window.addEventListener('pagehide', stop);
})();
