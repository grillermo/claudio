'use strict';
// Everything around the document: header, banners, notes drawer, decision footer, diff view.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;

  const DECISION_TEXT = {
    approved: 'Approved', approved_with_note: 'Approved with note',
    changes_requested: 'Feedback sent', rejected: 'Rejected',
  };

  RV.search = () => location.search; // keeps ?client=ios on links between versions

  function pill(r) {
    if (r.status === 'decided') return { text: DECISION_TEXT[r.decision] || 'Decided', cls: r.decision === 'rejected' ? 'bad' : 'good' };
    if (r.status === 'revising') return { text: 'Revising' + (r.revision_task_id ? ' — Task #' + r.revision_task_id : ''), cls: 'busy' };
    if (r.status === 'superseded') return { text: 'Superseded' + (r.next_review_id ? ' → v' + (r.version + 1) : ''), cls: 'muted' };
    return { text: r.status === 'open' ? 'Open' : r.status, cls: 'open' };
  }

  RV.renderHeader = function () {
    const r = RV.state.review;
    const p = pill(r);
    document.title = r.title;
    const links = [];
    if (r.previous_review_id) links.push(el('a', { href: '/r/' + r.previous_review_id + RV.search(), text: '← v' + (r.version - 1) }));
    if (r.next_review_id) links.push(el('a', { href: '/r/' + r.next_review_id + RV.search(), text: 'v' + (r.version + 1) + ' →' }));
    $('#head').replaceChildren(
      el('div', { class: 'head-top' },
        el('a', { class: 'nav', href: '/r/', text: 'Reviews' }),
        el('span', { class: 'badge', text: 'v' + r.version }),
        el('span', { class: 'pill ' + p.cls, text: p.text }),
        RV.findButton ? RV.findButton() : null,
        el('button', {
          type: 'button', id: 'notes-toggle', class: 'linkish',
          onclick: () => $('#drawer').classList.toggle('open'),
          text: 'Notes (' + RV.state.annotations.length + ')',
        })),
      el('h1', { text: r.title }),
      el('div', { class: 'meta' }, [r.app + (r.machine ? ' · ' + r.machine : ''), r.path].filter(Boolean).join(' · '), links),
      r.summary ? el('details', { class: 'summary' }, el('summary', { text: 'What to review' }), el('p', { text: r.summary })) : null,
    );
  };

  RV.renderBanners = function () {
    const r = RV.state.review;
    const items = [];
    if (r.version > 1 && (r.change_summary || r.diff_summary)) {
      items.push(el('div', { class: 'banner change' },
        el('strong', { text: 'Changes in v' + r.version }),
        r.diff_summary ? el('span', { text: ' · ' + r.diff_summary }) : null,
        r.change_summary ? el('p', { text: r.change_summary }) : null,
        r.previous_review_id
          ? el('button', { type: 'button', onclick: RV.toggleDiff, text: RV.state.diffOn ? 'Show document' : 'Show diff vs v' + (r.version - 1) })
          : null));
    }
    if (r.status === 'revising') {
      items.push(el('div', { class: 'banner' },
        'Revision in progress' + (r.revision_task_id ? ' — Task #' + r.revision_task_id : '') + '. The new version appears here when it is ready.'));
    }
    if (r.status === 'superseded' && r.next_review_id) {
      items.push(el('div', { class: 'banner warn' }, 'This version was replaced. ',
        el('a', { href: '/r/' + r.next_review_id + RV.search(), text: 'Open v' + (r.version + 1) })));
    }
    if (r.status === 'decided') {
      items.push(el('div', { class: 'banner' },
        el('strong', { text: DECISION_TEXT[r.decision] || 'Decided' }),
        r.decided_source ? el('span', { text: ' · from ' + r.decided_source }) : null,
        r.note ? el('p', { text: r.note }) : null));
    }
    $('#banners').replaceChildren(...items);
  };

  function annOrder(a, b) {
    return RV.anchor.blockNumber(a.start_block) - RV.anchor.blockNumber(b.start_block) || a.start_offset - b.start_offset;
  }

  function sorted() { return RV.state.annotations.slice().sort(annOrder); }

  RV.renderDrawer = function () {
    const list = sorted();
    const open = RV.isOpen();
    $('#drawer').replaceChildren(
      el('h2', { text: 'Notes' }),
      list.length ? null : el('p', { class: 'empty', text: 'Select text to comment on it or mark it for deletion.' }),
      list.map((a) => el('div', { class: 'ann ann-' + (a.kind === 'deletion' ? 'del' : 'comment'), onclick: () => RV.focusAnnotation(a.id) },
        el('div', { class: 'ann-kind', text: a.kind === 'deletion' ? 'Delete' : 'Comment' }),
        el('blockquote', { text: RV.anchor.clip(a.quote, 140) }),
        a.body ? el('p', { class: 'ann-body', text: a.body }) : null,
        open ? el('div', { class: 'ann-actions' },
          el('button', {
            type: 'button', class: 'linkish', text: 'Edit',
            onclick: (e) => { e.stopPropagation(); RV.editAnnotation(a, a.body); },
          }),
          el('button', {
            type: 'button', class: 'linkish', text: 'Remove',
            onclick: (e) => { e.stopPropagation(); RV.deleteAnnotation(a.id); },
          })) : null)),
    );
  };

  RV.focusAnnotation = function (id) {
    const marks = RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id));
    if (!marks.length) return;
    marks[0].scrollIntoView({ block: 'center', behavior: 'smooth' });
    marks.forEach((m) => m.classList.add('pulse'));
    setTimeout(() => marks.forEach((m) => m.classList.remove('pulse')), 1200);
    if (window.matchMedia('(max-width: 899px)').matches) $('#drawer').classList.remove('open');
  };

  let cursor = -1;
  RV.stepAnnotation = function (dir) {
    const list = sorted();
    if (!list.length) return;
    cursor = (cursor + dir + list.length) % list.length;
    RV.focusAnnotation(list[cursor].id);
  };

  // --- decision footer: built once so the note survives re-renders ---
  // One bar: a Note toggle and a Decide button that opens a Mantine menu of the decisions
  // (frontend/src/DecisionMenu.jsx, window.RVReact). Tapping a decision sends it right away.
  // The note's text and whether it is open are kept per review (RV.drafts, web/drafts.js).
  let noteRestoredFor = null;
  let rejectArmed = false; // the first tap on Reject arms it for 4 s; the second one sends it
  let rejectTimer = 0;
  let busy = false;

  function setFooterHeight() {
    const box = $('#decide');
    document.documentElement.style.setProperty('--footer-h', box.hidden ? '0px' : box.offsetHeight + 'px');
  }

  function saveNote() {
    const ta = $('#note');
    if (RV.state.review && RV.isOpen()) RV.state.drafts.saveNote(RV.state.review.id, { text: ta.value, open: !ta.hidden });
  }

  RV.focusNote = function () {
    const ta = $('#note');
    ta.hidden = false;
    ta.focus();
    setFooterHeight();
    saveNote();
  };

  const DECISIONS = [
    ['approved', 'Approve'],
    ['approved_with_note', 'Approve with note'],
    ['changes_requested', 'Send feedback'],
    ['rejected', 'Reject'],
  ];

  function renderMenu() {
    const host = $('#decide-menu');
    if (!host || !window.RVReact) return;
    window.RVReact.renderDecisionMenu(host, {
      decisions: DECISIONS, armed: rejectArmed, busy,
      onDecide: (decision) => { RV.decide(decision); },
      onClose: disarmReject,
    });
  }

  function armReject() {
    rejectArmed = true;
    clearTimeout(rejectTimer);
    rejectTimer = setTimeout(disarmReject, 4000);
    renderMenu();
  }

  function disarmReject() {
    clearTimeout(rejectTimer);
    if (!rejectArmed) return;
    rejectArmed = false;
    renderMenu();
  }

  RV.buildDecide = function () {
    const ta = el('textarea', { id: 'note', rows: '3', maxlength: '30000', placeholder: 'General note (sent with your decision)', hidden: true });
    ta.addEventListener('input', saveNote);
    const box = $('#decide');
    box.replaceChildren(
      ta,
      el('div', { class: 'row' },
        el('button', { type: 'button', class: 'btn note-toggle', text: 'Note', onclick: () => { ta.hidden = !ta.hidden; setFooterHeight(); saveNote(); } }),
        el('div', { id: 'decide-menu', class: 'menu-host' })),
    );
    // React draws the Decide button after this returns. Keep --footer-h right whenever the bar
    // changes size (the button appears, the note opens), so nothing is hidden under it.
    if (window.ResizeObserver) new ResizeObserver(setFooterHeight).observe(box);
    renderMenu();
  };

  RV.renderDecide = function () {
    const box = $('#decide');
    box.hidden = !RV.isOpen();
    const id = RV.state.review.id;
    if (!box.hidden && noteRestoredFor !== id) {
      noteRestoredFor = id;
      const kept = RV.state.drafts.loadNote(id);
      if (kept) {
        const ta = $('#note');
        ta.value = kept.text;
        ta.hidden = !kept.open;
      }
    }
    requestAnimationFrame(setFooterHeight);
  };

  function setBusy(on) {
    busy = on;
    RV.$$('#decide .note-toggle').forEach((b) => { b.disabled = on; });
    renderMenu();
  }

  function tellNative(r) {
    try {
      const h = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.claudio;
      if (h) h.postMessage({ type: 'decided', review_id: r.id, status: r.status, decision: r.decision, revision_task_id: r.revision_task_id || null });
    } catch (e) { /* not inside the app */ }
  }

  RV.decide = async function (decision) {
    if (!RV.isOpen() || busy) return;
    const r = RV.state.review;
    const note = $('#note').value.trim();
    const n = RV.state.annotations.length;
    if ((decision === 'approved_with_note' || decision === 'changes_requested') && !note && n === 0) {
      RV.focusNote();
      RV.toast(decision === 'changes_requested' ? 'Add a note, or select text to comment on, first.' : 'Add a note first.');
      return;
    }
    // Reject takes two taps on its menu item, because alert/confirm do nothing inside a bare
    // WKWebView: the first arms it (the item reads 'Tap again to reject' for 4 s).
    if (decision === 'rejected' && !rejectArmed) { armReject(); return; }
    disarmReject();
    setBusy(true);
    const res = await RV.api('POST', `/api/reviews/${r.id}/decision`, { decision, note, source: RV.state.source });
    setBusy(false);
    if ((res.ok || res.status === 409) && res.data && res.data.id) {
      const { blocks, annotations, content, ...rest } = res.data; // keep what the page already holds
      RV.state.review = { ...RV.state.review, ...rest };
      RV.state.drafts.clear(r.id); // decided: the note, scroll and composer draft are done with
      if (res.ok) {
        tellNative(RV.state.review);
      } else {
        RV.toast('This review was already decided.');
      }
      RV.refresh();
      return;
    }
    RV.apiError(res, 'Could not send the decision.');
  };

  // --- diff against the previous version ---
  RV.toggleDiff = async function () {
    if (RV.state.diffOn) {
      RV.state.diffOn = false;
      RV.refresh();
      return;
    }
    const res = await RV.api('GET', `/api/reviews/${RV.state.review.id}/diff`);
    if (!res.ok) { RV.apiError(res, 'Could not load the diff.'); return; }
    RV.state.diff = (res.data && res.data.hunks) || [];
    RV.state.diffOn = true;
    RV.refresh();
  };

  RV.renderDiff = function () {
    const line = (op, text) => el('div', { class: 'dl dl-' + op },
      el('span', { class: 'sign', text: op === 'add' ? '+' : op === 'del' ? '−' : ' ' }),
      el('span', { text }));
    const box = el('div', { class: 'diff' });
    for (const h of RV.state.diff) {
      if (h.op === 'equal' && h.lines.length > 6) {
        h.lines.slice(0, 3).forEach((l) => box.append(line('equal', l)));
        box.append(el('div', { class: 'dl skip', text: '… ' + (h.lines.length - 6) + ' unchanged lines' }));
        h.lines.slice(-3).forEach((l) => box.append(line('equal', l)));
      } else {
        h.lines.forEach((l) => box.append(line(h.op, l)));
      }
    }
    $('#doc').replaceChildren(box);
    $('#bar').hidden = true;
  };

  RV.renderPanel = function () {
    RV.renderHeader();
    RV.renderBanners();
    RV.renderDrawer();
    RV.renderDecide();
  };
})();
