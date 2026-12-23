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

  function adopt(r) {
    RV.state.review = r;
    RV.state.blocks = r.blocks || [];
    RV.state.annotations = r.annotations || [];
  }

  RV.reload = async function () {
    const r = await fetchReview();
    if (!r) return;
    adopt(r);
    RV.state.diffOn = false;
    RV.refresh();
  };

  // Another device may have annotated or decided: look again when the page comes back.
  document.addEventListener('visibilitychange', async () => {
    if (document.hidden || !RV.state.review || RV.state.diffOn || !$('#composer').hidden) return;
    const r = await fetchReview();
    if (!r) return;
    const sig = (x) => JSON.stringify([x.status, x.decision, x.annotations || []]);
    if (sig(r) !== sig({ ...RV.state.review, annotations: RV.state.annotations })) {
      adopt(r);
      RV.refresh();
    }
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') { RV.closeTransient(); return; }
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
    adopt(r);
    RV.buildDecide();
    RV.refresh();
  })();
})();
