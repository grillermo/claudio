'use strict';
// Questions in the document: a radio or checkbox fence, rendered as inputs by
// internal/review/questions.go. A pick is saved on the server as it is made, like an
// annotation, and goes to the agent with the decision.
(function () {
  const RV = window.RV;
  const saved = new Map();   // block id -> the selection the server holds
  const latest = new Map();  // block id -> number of its newest save, so an old failure is ignored
  let queue = Promise.resolve(true); // saves run one at a time, in the order they were made
  let pending = 0;           // saves not answered yet
  let failed = false;        // a pick was lost since answersSaved() last reported

  const inputs = (block) => RV.$$('#doc input').filter((i) => i.name === 'q-' + block);
  const pickOf = (block) => {
    const a = RV.state.answers.find((x) => x.block === block);
    return a ? a.selected : [];
  };

  function setPick(block, selected) {
    RV.state.answers = RV.state.answers.filter((a) => a.block !== block);
    if (selected.length) RV.state.answers.push({ block, selected });
  }

  RV.adoptAnswers = function (answers) {
    RV.state.answers = answers.map((a) => ({ block: a.block, selected: a.selected }));
    saved.clear();
    for (const a of RV.state.answers) saved.set(a.block, a.selected);
  };

  RV.questionCount = () => ({
    total: RV.state.blocks.filter((b) => b.kind === 'question').length,
    answered: RV.state.answers.length,
  });

  // True while the server may still hold an older pick than the page shows (web/main.js).
  RV.answersPending = () => pending > 0;

  // Resolves once no save is on its way: false when a pick was lost since the last call.
  RV.answersSaved = async function () {
    await queue;
    const ok = !failed;
    failed = false;
    return ok;
  };

  RV.pick = function (block, selected) {
    setPick(block, selected);
    RV.renderSummary();
    const id = RV.state.review.id;
    const turn = (latest.get(block) || 0) + 1;
    latest.set(block, turn);
    pending++;
    queue = queue.then(async () => {
      const res = await RV.api('PUT', `/api/reviews/${id}/answers/${block}`, { selected, source: RV.state.source });
      pending--;
      if (res.ok) { saved.set(block, selected); return; }
      if (latest.get(block) !== turn) return; // a newer pick of this question is queued
      failed = true;
      const back = saved.get(block) || [];
      setPick(block, back);
      for (const i of inputs(block)) i.checked = back.includes(Number(i.value));
      RV.renderSummary();
      if (RV.syncViewer) RV.syncViewer(); // web/viewer.js: its Choose button
      RV.apiError(res, 'Could not save the answer.');
    });
  };

  RV.chosen = (block, option) => pickOf(block).includes(option);

  // Picks or clears an option from outside the document (web/viewer.js), as a tap on it would.
  RV.choose = function (block, option) {
    const all = inputs(block);
    const input = all.find((i) => Number(i.value) === option);
    if (!input || !RV.isOpen()) return;
    const now = pickOf(block);
    let selected;
    if (now.includes(option)) selected = now.filter((x) => x !== option);
    else selected = input.type === 'radio' ? [option] : [...now, option].sort((a, b) => a - b);
    for (const i of all) i.checked = selected.includes(Number(i.value));
    RV.pick(block, selected);
  };

  // Called for each block body as it is rendered (web/doc.js).
  RV.wireQuestion = function (body, b) {
    if (b.kind !== 'question') return;
    const all = Array.from(body.querySelectorAll('.q-opt input'));
    const now = pickOf(b.id);
    for (const i of all) {
      i.checked = now.includes(Number(i.value));
      i.disabled = !RV.isOpen();
      i.addEventListener('change', () => {
        RV.pick(b.id, all.filter((x) => x.checked).map((x) => Number(x.value)));
      });
      // Tapping the chosen radio again clears it: a radio alone has no way back to unanswered.
      if (i.type === 'radio') {
        i.addEventListener('click', () => {
          if (!pickOf(b.id).includes(Number(i.value))) return; // newly chosen: change follows
          i.checked = false;
          RV.pick(b.id, []);
        });
      }
    }
  };
})();
