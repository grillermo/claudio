# Lanternfly Sync: offline-first notes for field crews

> **This is a fake document.** Lanternfly is an invented product. It exists so you can try the
> review page: select text, comment, delete spans, and scroll the decision buttons sideways.

## Summary

Field crews take notes on tablets in places with no signal: tunnels, basements, rural sites.
Today the app loses edits when two crew members change the same note offline. This proposal
replaces last-write-wins with a per-paragraph merge and adds a visible conflict tray.

## Goals

- No edit is silently lost, even after a week offline.
- A conflict takes one tap to resolve in the common case.
- Sync of a typical day's notes (about 40 notes) finishes in under 5 seconds on 3G.
- The server stays stateless between requests.

## Non-goals

- Real-time co-editing with live cursors. Crews rarely edit together at the same moment.
- Rich media merge. Photos keep last-write-wins; only text is merged.
- Web client support in this phase.

## Proposed design

### Data model

Each note is split into paragraphs. Every paragraph carries a stable id and a version vector,
so two devices can tell whether their edits overlap.

| Field         | Type          | Notes                                        |
|---------------|---------------|----------------------------------------------|
| `note_id`     | UUID          | Unchanged from today                         |
| `para_id`     | UUID          | New; created on first save of the paragraph  |
| `text`        | string        | Plain text, up to 8 KB per paragraph         |
| `vv`          | map<dev,int>  | Version vector, one counter per device       |
| `deleted`     | bool          | Tombstone; purged after 30 days              |

### Merge rules

1. If one version vector dominates the other, take the newer paragraph.
2. If they are concurrent and only one side changed the text, take that side.
3. If both changed the text, keep both and put the paragraph in the conflict tray.
4. A delete never wins over a concurrent edit; the edit is kept and flagged.

Rule 4 is debatable: some crews may expect a delete to stick. We chose to keep data because
a lost edit is worse than a paragraph that has to be deleted twice.

### Sync request

```json
POST /v2/sync
{
  "device": "tablet-07",
  "since": 1842,
  "changes": [
    { "note_id": "a1f0…", "para_id": "9c2e…", "vv": {"tablet-07": 12}, "text": "Valve B closed." }
  ]
}
```

The server answers with every paragraph changed since `since`, and the device merges locally.
Merging on the device keeps the server stateless, at the cost of shipping more data down.

## Open decisions

- **Tombstone lifetime.** 30 days is a guess. A crew offline for longer would resurrect
  deleted paragraphs. Should we make it 90 days and accept a larger database?
- **Conflict tray placement.** A badge on the note list, or a banner inside the note?
  The banner is harder to miss but takes vertical space on small tablets.
- **Paragraph granularity.** Splitting on blank lines is simple. Splitting on sentences
  would reduce conflicts but makes ids churn when people reflow text.

## Rollout

1. Ship the new data model behind a flag, writing both formats.
2. Turn on per-paragraph merge for one pilot crew for two weeks.
3. Measure conflicts per week and time to resolve; compare with the old sync.
4. Enable for everyone and remove the old format after one release.

## Risks

- Version vectors grow with every device ever used. We cap them at 16 entries and fold the
  oldest into a single "other" counter, which can create false conflicts.
- Crews may ignore the conflict tray. If more than 20% of conflicts sit unresolved after a
  week, we revisit the tray design before full rollout.

## Ask

Approve the merge rules and the rollout plan, or send feedback on the open decisions above.
