# Puddle: offline-first shared grocery lists — Design

Date: 2026-12-22 · Status: proposed · Owner: the Puddle team (fictional)

> This is a **fake** spec. Puddle does not exist. It was written so you can try Claudio's
> document review: select text, comment, mark deletions, and try each decision.

## 1. Summary

Puddle is a small mobile app for households that share one grocery list. Everyone edits the
list on their own phone, even with no signal in the supermarket basement, and the phones
agree on the result when they reconnect.

This spec covers the sync engine, the data model and the first release. Sharing outside a
household, recipes and price tracking are out of scope.

## 2. Goals and non-goals

Goals:

- Editing works fully offline; nothing blocks on the network.
- Two people ticking off the same item never produce a duplicate or a lost edit.
- A list of 500 items syncs in under one second on a slow 3G link.
- No accounts: a household joins by scanning a QR code.

Non-goals:

- Web or desktop clients in the first release.
- End-to-end encryption (deferred to v2, see section 6).
- Undo history longer than the current session.

## 3. Design decisions

| # | Decision | Rationale |
|---|---|---|
| D1 | Sync with a **last-writer-wins** register per item field | Simplest merge rule; conflicts on one field are rare in a grocery list. |
| D2 | Use the **phone's wall clock** to order writes | Avoids running a time service. Phones are usually within a few seconds of each other. |
| D3 | **Never delete** items; mark them `archived` and hide them | Tombstones make merges trivial, and storage is cheap. |
| D4 | One relay server; phones talk only to the relay | Peer-to-peer discovery on shared Wi-Fi was judged too fragile. |
| D5 | The QR code holds the household's **shared secret in plain text** | Scanning is the only way to join, so the code is treated as private. |

D2 and D5 are the decisions most likely to change in review.

## 4. Data model

Every item is a small record. Each field carries its own timestamp so two edits to different
fields of the same item both survive.

```json
{
  "id": "itm_7f3a",
  "name": { "value": "Oat milk", "ts": 1766400000123 },
  "quantity": { "value": 2, "ts": 1766400000123 },
  "checked": { "value": false, "ts": 1766400004410 },
  "archived": { "value": false, "ts": 1766400000123 }
}
```

The relay stores the latest record per item and a per-household change log. It keeps the log
forever so a phone that was offline for months can still catch up.

## 5. Sync protocol

1. On launch and every 30 seconds, the phone sends every record changed since its last sync.
2. The relay merges field by field (D1, D2) and answers with every record the phone has not
   seen.
3. The phone applies the answer and stores the relay's new cursor.
4. If a request fails, the phone retries with exponential backoff, capped at 10 minutes.

Polling every 30 seconds is simpler than push and was chosen on purpose for the first release,
even though it drains some battery.

## 6. Security

- The relay accepts a request only when it carries the household secret from the QR code.
- Traffic uses TLS; the relay stores records unencrypted.
- End-to-end encryption is deferred: it complicates key rotation when someone leaves the
  household, and nobody has asked for it yet.

## 7. Rollout

- Week 1: internal dogfood with three households.
- Week 3: public beta, capped at 1,000 households.
- Week 6: general release if crash-free sessions stay above 99.5%.

## 8. Open questions

- Should a household have a maximum size? Nothing in the design limits it today.
- Is a 30-second poll acceptable on older phones, or should sync wait for the app to be in the
  foreground?
- Should archived items ever be purged, given D3 keeps them forever?
