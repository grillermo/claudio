'use strict';
// The /r/ page: open and revising reviews first, then recent decided ones.
(async function () {
  const list = document.getElementById('list');
  const text = (tag, cls, s) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    e.textContent = s;
    return e;
  };
  let reviews;
  try {
    const res = await fetch('/api/reviews?limit=100', { credentials: 'same-origin' });
    if (!res.ok) throw new Error(String(res.status));
    reviews = await res.json();
  } catch (e) {
    list.append(text('p', 'fatal', 'Could not load the reviews.'));
    return;
  }
  const groups = [
    ['Needs you', (r) => r.status === 'open'],
    ['Revising', (r) => r.status === 'revising'],
    ['Decided', (r) => r.status === 'decided'],
  ];
  let any = false;
  for (const [title, test] of groups) {
    const rows = reviews.filter(test);
    if (!rows.length) continue;
    any = true;
    list.append(text('h2', '', title));
    for (const r of rows) {
      const a = document.createElement('a');
      a.className = 'row-link';
      a.href = '/r/' + r.id;
      a.append(
        text('strong', '', r.title),
        text('span', '', [r.app, 'v' + r.version, (r.annotation_count || 0) + ' notes', r.decision || ''].filter(Boolean).join(' · ')),
      );
      list.append(a);
    }
  }
  if (!any) list.append(text('p', 'fatal', 'No reviews yet.'));
})();
