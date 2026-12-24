'use strict';
// Pure helpers for the review page's mic (web/mic.js): what a press means, and how a dictation write
// from the app lands on a field the user may be typing in. No DOM, so `node --test` runs them
// (see jstest/dictate.test.js).
(function () {
  // A press held this long is a hold. The app's ClaudioCore/MicGesture.swift has the same
  // rules and threshold (holdThreshold, in seconds); keep them in step.
  const HOLD_MS = 500;

  // What a press on the mic means, in phase 'idle' | 'starting' | 'recording' | 'finishing',
  // held for heldMs and released on the button (inside) or off it:
  //  - a tap starts recording when idle and stops it (keeping the words) when recording;
  //  - a hold while recording cancels it (the words of this recording are thrown away);
  //  - letting go off the button does nothing, so sliding off a hold keeps recording;
  //  - while starting or finishing, nothing.
  // Returns 'start' | 'stop' | 'cancel' | 'none'.
  function decide(phase, heldMs, inside) {
    if (!inside) return 'none';
    if (phase === 'idle') return 'start';
    if (phase === 'recording') return heldMs >= HOLD_MS ? 'cancel' : 'stop';
    return 'none';
  }

  // Whether letting go now would cancel: the button shows it while the finger is down.
  function cancelArmed(phase, heldMs, inside) {
    return decide(phase, heldMs, inside) === 'cancel';
  }

  // The app sends each dictation write as (base, next): it believed the field held `base` and
  // turns it into `next`. Dictation only ever changes the end (takes off the open partial it
  // wrote, appends words), so the change is "drop `removed` off the end, add `added`". Applied
  // to the field's current text, which may hold typing the app has not heard about yet:
  //  - current is base: next;
  //  - current still ends with what is to be removed: that end replaced by the added words;
  //  - otherwise the added words go at the end. Nothing the user typed is overwritten.
  function splice(current, base, next) {
    current = String(current == null ? '' : current);
    base = String(base == null ? '' : base);
    next = String(next == null ? '' : next);
    if (current === base) return next;
    let p = 0;
    const n = Math.min(base.length, next.length);
    while (p < n && base.charCodeAt(p) === next.charCodeAt(p)) p++;
    // Never split a surrogate pair (an emoji) between the kept and the changed part.
    if (p > 0 && p < base.length && /[\ud800-\udbff]/.test(base[p - 1])) p--;
    const removed = base.slice(p);
    const added = next.slice(p);
    if (removed && current.endsWith(removed)) return current.slice(0, current.length - removed.length) + added;
    return current + added;
  }

  const api = { HOLD_MS, decide, cancelArmed, splice };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else window.RVDictate = api;
})();
