'use strict';
// Everything around the document: header, banners, comments panel, decision footer, diff view.
(function () {
  const RV = window.RV;
  const { el, $ } = RV;
  const C = window.RVComments; // web/comments.js: ordering, the summary's count and preview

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

  // Copy button for a text around the document (web/copybtn.js), or nothing without text.
  const copyOf = (text, what) => (text ? RV.copyButton(() => text, { label: 'Copy', what }) : null);

  // 'Comments (2)', or 'Comments (2) · 1 edit'.
  function commentsTitle() {
    const edits = RV.state.annotations.filter((a) => a.kind === 'edit').length;
    return ['Comments (' + (RV.state.annotations.length - edits) + ')', C.editsLabel(edits)].filter(Boolean).join(' · ');
  }

  RV.renderHeader = function () {
    const r = RV.state.review;
    const p = pill(r);
    const summaryOpen = !!$('#head details[open]'); // a redraw (web/main.js polls) keeps it open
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
        // While the review is open the footer's summary button does this; once it is decided
        // the footer is gone and this is the way to the comments on a phone.
        RV.isOpen() ? null : el('button', {
          type: 'button', id: 'notes-toggle', class: 'linkish', 'aria-controls': 'drawer',
          onclick: () => RV.togglePanel(),
          text: commentsTitle(),
        })),
      el('h1', { text: r.title }),
      el('div', { class: 'meta' }, [r.app + (r.machine ? ' · ' + r.machine : ''), r.path].filter(Boolean).join(' · '),
        r.path ? RV.copyButton(() => r.path, { what: 'path', cls: 'copy-link' }) : null, links),
      r.summary ? el('details', { class: 'summary', open: summaryOpen }, el('summary', { text: 'What to review' }), el('p', { text: r.summary }), copyOf(r.summary, 'what to review')) : null,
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
        copyOf(r.change_summary, 'changes'),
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
        r.note ? el('p', { text: r.note }) : null,
        copyOf(r.note, 'note')));
    }
    $('#banners').replaceChildren(...items);
  };

  // --- the comments panel (#drawer): a right column on wide screens, a bottom sheet on phones ---
  // On top, the note for the author (built once, so what is typed survives re-renders); below,
  // every annotation in document order. The footer's summary button opens it.
  const narrow = () => window.matchMedia('(max-width: 899px)').matches;

  function sorted() { return C.ordered(RV.state.annotations); }

  function buildDrawer() {
    const ta = el('textarea', { id: 'note', rows: '3', maxlength: '30000', placeholder: 'Sent with your decision' });
    ta.addEventListener('input', () => { saveNote(); renderSummary(); });
    $('#drawer').replaceChildren(
      el('div', { class: 'drawer-head' },
        el('h2', { text: 'Comments' }),
        el('button', { type: 'button', class: 'linkish drawer-close', text: 'Done', onclick: () => RV.closePanel() })),
      el('div', { id: 'note-box', class: 'note-box' },
        el('label', { for: 'note', text: 'Note for the author' }),
        ta),
      el('div', { id: 'ann-list' }),
    );
  }

  const composerOpen = () => { const box = $('#composer'); return !!box && !box.hidden; };

  // An edited block in the panel: the changed words before and after.
  function editCard(a, open) {
    const { before, after } = C.changedText(a.quote, a.body);
    return el('div', { class: 'ann ann-text', onclick: () => RV.focusAnnotation(a.id) },
      el('div', { class: 'ann-kind', text: a.body ? 'Edited' : 'Deleted text' }),
      before ? el('p', { class: 'ann-edit' }, el('del', { text: before })) : null,
      after ? el('p', { class: 'ann-edit' }, el('ins', { text: after })) : null,
      el('div', { class: 'ann-actions' }, open ? el('button', {
        type: 'button', class: 'linkish', text: 'Revert',
        onclick: (e) => { e.stopPropagation(); RV.revertEdit(a); },
      }) : null));
  }

  RV.renderDrawer = function () {
    if (!$('#ann-list')) buildDrawer();
    const list = sorted();
    const open = RV.isOpen();
    $('#note-box').hidden = !open;
    // replaceChildren takes nodes only (no null, no arrays), unlike el().
    $('#ann-list').replaceChildren(...(list.length ? [] : [el('p', { class: 'empty', text: open ? 'No comments yet. Select text to comment on it or mark it for deletion.' : 'No comments.' })]),
      ...list.map((a) => (a.kind === 'edit' ? editCard(a, open) : el('div', { class: 'ann ann-' + (a.kind === 'deletion' ? 'del' : 'comment'), onclick: () => RV.focusAnnotation(a.id) },
        el('div', { class: 'ann-kind', text: a.kind === 'deletion' ? 'Delete' : 'Comment' }),
        el('blockquote', { text: RV.anchor.clip(a.quote, 140) }),
        a.body ? el('p', { class: 'ann-body', text: a.body }) : null,
        RV.state.lost.has(a.id) ? el('p', { class: 'ann-lost', text: 'The text was edited' }) : null,
        el('div', { class: 'ann-actions' }, open ? [
          el('button', {
            type: 'button', class: 'linkish', text: 'Edit',
            onclick: (e) => {
              e.stopPropagation();
              // Editing would replace what the open composer holds.
              if (composerOpen()) { RV.toast('Save or discard your comment first.'); return; }
              RV.editAnnotation(a, a.body);
            },
          }),
          el('button', {
            type: 'button', class: 'linkish', text: 'Remove',
            onclick: (e) => { e.stopPropagation(); RV.deleteAnnotation(a.id); },
          })] : [], copyOf(window.RVCopy.annotationText(a), a.body ? 'comment' : 'quoted text'))))),
    );
  };

  function setExpanded(on) {
    RV.$$('#comments-open, #notes-toggle').forEach((b) => b.setAttribute('aria-expanded', on ? 'true' : 'false'));
  }

  // On a phone this slides the sheet up; on a wide screen the panel always shows, so it only
  // brings the panel's top (the note) back into view.
  RV.openPanel = function () {
    const d = $('#drawer');
    d.classList.add('open');
    d.scrollTop = 0;
    setExpanded(true);
  };

  RV.closePanel = function () {
    $('#drawer').classList.remove('open');
    setExpanded(false);
  };

  // True while the sheet covers part of the document: a tap there only puts it away.
  RV.sheetOpen = () => $('#drawer').classList.contains('open') && narrow();

  RV.togglePanel = function () {
    if (RV.sheetOpen()) RV.closePanel();
    else RV.openPanel();
  };

  // Where an annotation shows in the document: its marked text, the picture it is on, or the
  // block it edits.
  const marksOf = (id) => [
    ...RV.state.annotations.filter((a) => a.id === id && a.kind === 'edit').map((a) => $(`#doc .blk[data-block="${a.start_block}"]`)).filter(Boolean),
    ...RV.$$('mark.hl').filter((m) => m.dataset.aid === String(id)),
    ...RV.$$('#doc .img-btn').filter((b) => (b.dataset.aids || '').split(' ').includes(String(id))),
  ];

  // Scrolls an annotation's text to the middle of the screen and flashes it. On a phone the
  // sheet goes away first, so the text is not under it.
  RV.focusAnnotation = function (id) {
    const marks = marksOf(id);
    if (!marks.length) return;
    if (narrow()) RV.closePanel();
    marks[0].scrollIntoView({ block: 'center', behavior: 'smooth' });
    marks.forEach((m) => m.classList.add('pulse'));
    setTimeout(() => marks.forEach((m) => m.classList.remove('pulse')), 1200);
  };

  let cursor = -1;
  RV.stepAnnotation = function (dir) {
    const list = sorted();
    if (!list.length) return;
    cursor = (cursor + dir + list.length) % list.length;
    RV.focusAnnotation(list[cursor].id);
  };

  // On a phone, a plain tap on the page (not the end of a selection) puts the sheet away.
  if (typeof document.addEventListener === 'function') {
    document.addEventListener('click', (e) => {
      const d = $('#drawer');
      if (!d || !d.classList.contains('open') || !narrow()) return;
      if (!e.target.closest || !e.target.closest('#doc, #head, #banners')) return;
      const sel = window.getSelection && window.getSelection();
      if (!sel || sel.isCollapsed) RV.closePanel();
    });
  }

  // --- decision footer: built once so the note survives re-renders ---
  // One bar: the mic (only in an app too old to have it in its navigation bar, web/mic.js), the comments summary button (count, latest quote, a dot when a note is written;
  // it opens the panel above) and a Decide button that opens a Mantine menu of the decisions
  // (frontend/src/DecisionMenu.jsx, window.RVReact). Tapping a decision sends it right away.
  // The note's text is kept per review (RV.drafts, web/drafts.js).
  let noteRestoredFor = null;
  let rejectArmed = false; // the first tap on Reject arms it for 4 s; the second one sends it
  let rejectTimer = 0;
  let busy = false;

  function setFooterHeight() {
    const box = $('#decide');
    document.documentElement.style.setProperty('--footer-h', box.hidden ? '0px' : box.offsetHeight + 'px');
  }

  // The note always shows in the panel now, so the draft's `open` flag is written false.
  function saveNote() {
    const ta = $('#note');
    if (RV.state.review && RV.isOpen()) RV.state.drafts.saveNote(RV.state.review.id, { text: ta.value, open: false });
  }

  RV.focusNote = function () {
    RV.openPanel();
    $('#note').focus();
  };

  // The summary button's count, latest quote and note dot. Runs on every refresh (an
  // annotation added, edited or removed) and as the note is typed.
  function renderSummary() {
    const b = $('#comments-open');
    if (!b) return;
    const s = C.summary(RV.state.annotations, $('#note').value, RV.questionCount());
    $('.cs-count', b).textContent = s.label;
    $('.cs-preview', b).textContent = s.preview || (s.hasNote ? 'Note written' : 'Tap to add a note');
    $('.note-dot', b).hidden = !s.hasNote;
    b.setAttribute('aria-label', s.label + (s.hasNote ? ', note written' : '') + '. Show comments and the note');
  }

  RV.renderSummary = renderSummary; // web/questions.js: an answer changes the count

  // A speech bubble, built with DOM calls (no inline SVG markup or styles under the CSP).
  function commentIcon() {
    const NS = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'ico');
    svg.setAttribute('aria-hidden', 'true');
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', 'M21 11.5a8.4 8.4 0 0 1-12.3 7.5L3 21l2-5.3A8.4 8.4 0 1 1 21 11.5z');
    svg.append(p);
    return svg;
  }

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
    buildDrawer();
    const box = $('#decide');
    box.replaceChildren(
      el('div', { class: 'row' },
        RV.micButton ? RV.micButton() : null, // web/mic.js: only in an app without a native mic
        el('button', {
          type: 'button', id: 'comments-open', class: 'btn comments-btn',
          'aria-controls': 'drawer', 'aria-expanded': 'false', onclick: () => RV.togglePanel(),
        },
        commentIcon(),
        el('span', { class: 'cs-text' },
          el('span', { class: 'cs-line' },
            el('span', { class: 'cs-count' }),
            el('span', { class: 'note-dot', title: 'Note written', hidden: true })),
          el('span', { class: 'cs-preview' }))),
        el('div', { id: 'decide-menu', class: 'menu-host' })),
    );
    // React draws the Decide button after this returns. Keep --footer-h right whenever the bar
    // changes size, so nothing is hidden under it.
    if (window.ResizeObserver) new ResizeObserver(setFooterHeight).observe(box);
    renderMenu();
  };

  RV.renderDecide = function () {
    const box = $('#decide');
    box.hidden = !RV.isOpen();
    if (box.hidden && RV.mic) RV.mic.halt(); // decided elsewhere: keep what was said, stop
    if (RV.mic) RV.mic.show(!box.hidden); // the app's own mic, in its navigation bar
    const id = RV.state.review.id;
    if (!box.hidden && noteRestoredFor !== id) {
      noteRestoredFor = id;
      const kept = RV.state.drafts.loadNote(id);
      if (kept) $('#note').value = kept.text;
    }
    renderSummary();
    requestAnimationFrame(setFooterHeight);
  };

  RV.deciding = () => busy;

  function setBusy(on) {
    busy = on;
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
    // Dictating: stop and wait for the last words, so the note sent is the whole note.
    if (RV.mic && RV.mic.active()) {
      setBusy(true);
      await RV.mic.settle();
      setBusy(false);
      if (!RV.isOpen()) return;
    }
    // Text being edited, or not saved yet: the decision waits for it, and is not sent without it.
    if (RV.editsPending && RV.editsPending()) {
      setBusy(true);
      let saved = false;
      try {
        saved = await RV.saveEdits();
      } catch (e) {
        RV.toast('Could not save the edit, so the decision was not sent.');
      } finally {
        setBusy(false);
      }
      if (!saved || !RV.isOpen()) { disarmReject(); return; }
    }
    // A decision clears the drafts: a comment not saved yet would go with them.
    if (composerOpen() || RV.state.orphanEditor) {
      disarmReject();
      RV.toast(composerOpen() ? 'Save or discard your comment first.' : 'Discard the unsaved comment at the top of the page first.');
      return;
    }
    const r = RV.state.review;
    const note = $('#note').value.trim();
    const questions = RV.questionCount();
    const n = RV.state.annotations.length + questions.answered;
    if ((decision === 'approved_with_note' || decision === 'changes_requested') && !note && n === 0) {
      RV.focusNote();
      RV.toast(questions.total ? 'Answer a question, add a note or comment on some text first.'
        : decision === 'changes_requested' ? 'Add a note, or select text to comment on, first.' : 'Add a note first.');
      return;
    }
    // Reject takes two taps on its menu item, because alert/confirm do nothing inside a bare
    // WKWebView: the first arms it (the item reads 'Tap again to reject' for 4 s).
    if (decision === 'rejected' && !rejectArmed) { armReject(); return; }
    disarmReject();
    setBusy(true);
    // A pick still being saved must reach the server first, or the decision goes without it.
    // When one failed it was undone and a toast said so: let the user look before deciding.
    if (!await RV.answersSaved() || !RV.isOpen()) { setBusy(false); return; }
    const res = await RV.api('POST', `/api/reviews/${r.id}/decision`, {
      decision, note, source: RV.state.source,
      seen: RV.state.annotations.map((a) => ({ id: a.id, updated_at: a.updated_at })),
    });
    setBusy(false);
    if (res.status === 409 && res.data && res.data.code === 'stale') {
      RV.adopt(res.data.review); // comments this page had not shown: read them, then decide
      RV.refresh();
      RV.toast('The comments changed on another device. Check them, then decide again.');
      return;
    }
    if ((res.ok || res.status === 409) && res.data && res.data.id) {
      const { blocks, annotations, content, ...rest } = res.data; // keep what the page already holds
      RV.state.review = { ...RV.state.review, ...rest };
      // Already decided with exactly this: an earlier try got through and its reply was lost.
      // The server stores an approval with feedback as approved_with_note.
      const kind = (d) => (d === 'approved_with_note' ? 'approved' : d);
      if (res.ok || (kind(res.data.decision) === kind(decision) && (res.data.note || '') === note)) {
        RV.state.drafts.clear(r.id, { keepAside: true }); // sent: note, scroll and composer draft are done with
        const typed = $('#note').value; // typed while it was on its way: not sent, so kept
        if (typed.trim() !== note) RV.state.drafts.saveNote(r.id, { text: typed, open: false });
        tellNative(RV.state.review);
      } else {
        // A composer opened meanwhile: hide it, its text stays in the drafts for the unsent box.
        if (composerOpen()) { $('#composer').hidden = true; $('#composer').replaceChildren(); }
        RV.toast('This review was already decided. Your decision was not sent.');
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
