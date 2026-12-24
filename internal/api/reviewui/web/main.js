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

  async function fetchReview() {
    const res = await RV.api('GET', `/api/reviews/${match[1]}`);
    if (!res.ok) {
      fatal(res.status === 404 ? 'This review does not exist. It may have been deleted.' : 'Could not load the review.');
      return null;
    }
    return res.data;
  }

  // Decided or superseded: nothing kept for this review is needed again.
  const finished = (r) => r.status === 'decided' || r.status === 'superseded';

  function adopt(r) {
    RV.state.review = r;
    RV.state.blocks = r.blocks || [];
    RV.state.annotations = r.annotations || [];
    RV.adoptAnswers(r.answers || []);
    if (finished(r)) RV.state.drafts.clear(r.id);
  }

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

  // Another device may have annotated or decided: look again when the page comes back.
  document.addEventListener('visibilitychange', async () => {
    if (document.hidden) { saveScrollSoon.flush(); return; }
    if (!RV.state.review || RV.state.diffOn || !$('#composer').hidden) return;
    await RV.answersSaved(); // else the reload would undo a pick still on its way
    const r = await fetchReview();
    if (!r) return;
    const sig = (x) => JSON.stringify([x.status, x.decision, x.annotations || [],
      (x.answers || []).map((a) => [a.block, a.selected]).sort()]);
    if (sig(r) !== sig({ ...RV.state.review, annotations: RV.state.annotations, answers: RV.state.answers })) {
      adopt(r);
      RV.refresh();
    }
  });

  document.addEventListener('keydown', (e) => {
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
