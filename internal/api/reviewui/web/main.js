'use strict';
(function () {
  const RV = window.RV;
  const { $ } = RV;
  const params = new URLSearchParams(location.search);
  RV.state.ios = params.get('client') === 'ios';
  RV.state.source = RV.state.ios ? 'ios' : 'web';
  if (RV.state.ios) document.documentElement.classList.add('ios');

  const match = /^\/r\/(\d+)\/?$/.exec(location.pathname);

  function fatal(msg) {
    const p = document.createElement('p');
    p.className = 'fatal';
    p.textContent = msg;
    document.body.replaceChildren(p);
  }

  // The review as the server has it, or null. A page that already shows it stays readable when
  // the server cannot be reached or no longer has it, so typed text can still be copied; one
  // that shows nothing yet waits for the server.
  let goneTold = false;
  async function fetchReview({ quiet = false } = {}) {
    const res = await RV.api('GET', `/api/reviews/${match[1]}`);
    if (res.ok) return res.data;
    if (res.status === 404) {
      if (!RV.state.review) fatal('This review does not exist. It may have been deleted.');
      else if (!goneTold) { goneTold = true; RV.toast('This review was deleted. Copy anything you still need.'); }
    } else if (!RV.state.review) waitForServer();
    else if (!quiet) RV.toast('Offline. This is the version loaded last.');
    return null;
  }

  const RETRY_MS = 5000;
  let waiting = false;
  // Nothing could be loaded: say so, and load the page again once the server answers.
  function waitForServer() {
    if (waiting) return;
    waiting = true;
    fatal('Could not load the review. It opens by itself once the server can be reached.');
    const again = async () => {
      const res = await RV.api('GET', `/api/reviews/${match[1]}`);
      if (res.ok || res.status === 404) location.reload();
    };
    setInterval(again, RETRY_MS);
    window.addEventListener('online', again);
  }

  const finished = (r) => r.status === 'decided' || r.status === 'superseded';

  // Shows r. When it was decided or replaced elsewhere, what was typed here stays in the drafts
  // and web/unsent.js offers it back.
  function adopt(r) {
    RV.state.review = r;
    RV.state.blocks = r.blocks || [];
    RV.state.annotations = r.annotations || [];
    if (r.status !== 'open') { // hidden, not cancelled: its text is still in the drafts
      $('#composer').hidden = true;
      $('#composer').replaceChildren();
    }
    RV.adoptAnswers(r.answers || []);
  }
  RV.adopt = adopt;

  // --- scroll: kept as a block id plus a fraction of its height (web/drafts.js) ---
  const D = window.RVDrafts;
  let scrollReady = false; // no saving until the kept position has been put back

  function blockBoxes() {
    const y = window.scrollY;
    return RV.$$('#doc .blk').map((b) => {
      const r = b.getBoundingClientRect();
      return { id: b.dataset.block, top: r.top + y, height: r.height };
    });
  }

  function saveScroll() {
    const r = RV.state.review;
    if (!scrollReady || !r || RV.state.diffOn || finished(r)) return;
    RV.state.drafts.saveScroll(r.id, r.version, D.scrollAnchor(blockBoxes(), window.scrollY));
  }
  const saveScrollSoon = D.throttle(saveScroll, 250);

  function restoreScroll() {
    const r = RV.state.review;
    const y = D.scrollTarget(RV.state.drafts.loadScroll(r.id, r.version), blockBoxes());
    if (y != null) window.scrollTo(0, y);
  }

  if ('scrollRestoration' in history) history.scrollRestoration = 'manual';
  window.addEventListener('scroll', saveScrollSoon, { passive: true });
  // Leaving: write the last scroll if its throttled save is still pending. Not measured again
  // here, because the layout can already be changing (a resize, the app snapshotting itself).
  window.addEventListener('pagehide', () => saveScrollSoon.flush());

  RV.reload = async function () {
    const r = await fetchReview();
    if (!r) return;
    adopt(r);
    RV.state.diffOn = false;
    RV.refresh();
  };

  // Another device may have annotated or decided: look again when the page comes back, when the
  // network does, and every POLL_MS while it is on screen. Not while drawing the page again
  // would get in the way: a comment being typed, a passage selected, dictation writing to a
  // field, an answer being saved, text being edited or saved, a decision on its way, or a picture
  // open in the viewer.
  const POLL_MS = 15000;
  const selecting = () => { const s = window.getSelection(); return !!s && !s.isCollapsed; };
  const busy = () => document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden
    || selecting() || !!(RV.mic && RV.mic.active()) || !!(RV.deciding && RV.deciding())
    || RV.answersPending() || !!(RV.editsPending && RV.editsPending()) || !!(RV.viewing && RV.viewing())
    || !!$('#decide-menu [aria-expanded="true"]'); // the Decide menu: the tap counts what was seen
  // What a redraw would change. By id: the server lists comments in document order, the page
  // appends the ones made here.
  const comments = (list) => JSON.stringify([...(list || [])].sort((a, b) => a.id - b.id));
  const picks = (list) => JSON.stringify((list || []).map((a) => [a.block, a.selected]).sort());
  const ofKind = (list, edit) => comments((list || []).filter((a) => (a.kind === 'edit') === edit));
  const sig = (r, annotations, answers) => JSON.stringify([r.status, r.decision, comments(annotations), picks(answers)]);
  const shown = () => sig(RV.state.review, RV.state.annotations, RV.state.answers);
  async function pull(opts) {
    if (busy()) return;
    const before = shown();
    const r = await fetchReview(opts);
    // A change made here while the request was out is newer than this answer.
    if (!r || busy() || shown() !== before) return;
    if (sig(r, r.annotations, r.answers) !== before) {
      const news = ofKind(r.annotations, false) !== ofKind(RV.state.annotations, false) ? 'Comments'
        : ofKind(r.annotations, true) !== ofKind(RV.state.annotations, true) ? 'Edits'
        : picks(r.answers) !== picks(RV.state.answers) ? 'Answers' : '';
      adopt(r);
      RV.refresh();
      if (news) RV.toast(news + ' changed on another device.');
    }
  }
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) saveScrollSoon.flush(); else pull();
  });
  window.addEventListener('online', () => pull({ quiet: true }));
  setInterval(() => pull({ quiet: true }), POLL_MS);

  document.addEventListener('keydown', (e) => {
    if (e.target && e.target.isContentEditable) return; // typing in the text (web/edit.js)
    if (e.key === 'Escape') { RV.closeTransient(); RV.closePanel(); return; }
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      RV.decide(e.shiftKey ? 'approved' : 'changes_requested');
      return;
    }
    const t = e.target;
    if ((t && (/^(TEXTAREA|INPUT|SELECT)$/.test(t.tagName) || (t.closest && t.closest('[role="menu"]')))) || e.metaKey || e.ctrlKey || e.altKey) return;
    switch (e.key) {
      case 'c': RV.actOnSelection('comment'); break;
      case 'd': RV.actOnSelection('deletion'); break;
      case 'j': RV.stepAnnotation(1); break;
      case 'k': RV.stepAnnotation(-1); break;
      case 'n': e.preventDefault(); RV.focusNote(); break;
      default:
    }
  });

  (async function boot() {
    if (!match) { fatal('Not a review address.'); return; }
    const r = await fetchReview();
    if (!r) return;
    RV.state.drafts.prune();
    adopt(r);
    RV.buildDecide();
    RV.refresh();
    RV.restoreEditor();
    if (RV.restoreEdits) RV.restoreEdits(); // web/edit.js
    // Restore once laid out, and again when web fonts settle unless the user scrolled first.
    requestAnimationFrame(() => {
      restoreScroll();
      scrollReady = true;
      const kept = window.scrollY;
      if (document.fonts && document.fonts.ready) {
        document.fonts.ready.then(() => { if (window.scrollY === kept) restoreScroll(); });
      }
    });
  })();
})();
