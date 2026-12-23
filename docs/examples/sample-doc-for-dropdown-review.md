# Pebblequeue: a shared pantry tracker for co-op kitchens

> **This is a fake document.** Pebblequeue is an invented product. It exists so you can try the
> review page: select text, comment, delete spans, then pick a decision in the footer dropdown
> and press Submit. Try each of the four decisions.

## Summary

Community kitchens share one pantry among many volunteer cooks. Stock is tracked on a whiteboard
that nobody updates, so staples run out mid-shift and perishables spoil at the back of the shelf.
Pebblequeue is a small phone app where any volunteer scans an item in or out, and the kitchen
lead gets a weekly restock list sorted by urgency.

## Goals

- A volunteer can log an item in under 5 seconds, with gloves on.
- The weekly restock list is ready every Friday at 9:00 without anyone asking for it.
- Spoiled food drops by half within three months of launch.
- No account is needed to scan; only the kitchen lead signs in.

## Non-goals

- Recipe planning or menu suggestions.
- Supplier ordering. The list is printed or shared; nobody orders through the app.
- Tracking exact quantities in grams. Counts of packs are enough.

## Proposed design

### Scanning

Each shelf gets a printed QR code. Scanning it opens a list of that shelf's items with large
**+1** and **−1** buttons. Barcodes on packaging are ignored in the first version, because many
donated items arrive repacked in plain bags.

### Expiry tracking

When an item is added, the app asks for a "use by" week rather than a date. A week is good
enough and is faster to pick from a row of seven buttons.

### Restock scoring

Every item gets an urgency score each Friday:

| Signal                       | Weight | Notes                                  |
|------------------------------|-------:|----------------------------------------|
| Below minimum count          |   0.5  | Minimum set by the kitchen lead        |
| Used up in the last 2 weeks  |   0.3  | Counts how often it hit zero           |
| Expires within 7 days        |   0.2  | Pushes "use first" items, not restock  |

Items scoring above 0.4 go on the restock list; the rest are listed under "keep an eye on".

```yaml
restock:
  run_at: "Fri 09:00"
  threshold: 0.4
  weights:
    below_minimum: 0.5
    used_up_recently: 0.3
    expiring_soon: 0.2
  deliver_to: kitchen_lead
```

### Storage

All data lives in one SQLite file per kitchen on a shared server. Volunteers' phones keep a
local copy and sync when they reconnect, so a basement kitchen with no signal still works.

## Open decisions

1. **Anonymous scans.** Letting anyone scan without signing in keeps it fast, but a prankster
   could zero out the whole pantry. We propose an undo log the lead can roll back, instead of
   requiring accounts.
2. **Expiry by week, not date.** Simpler to enter, but dairy often lasts only three or four
   days. We could special-case a "dairy" shelf with day buttons.
3. **Friday only.** Some kitchens shop on Mondays. A configurable day adds a settings screen we
   would rather not build yet.
4. **No barcodes.** Skipping barcodes keeps the first version small, but it means every new
   product must be added to a shelf by hand.

## Rollout

- Week 1: pilot in one kitchen with two shelves.
- Week 3: all shelves in the pilot kitchen; collect feedback from volunteers.
- Week 6: open to three more kitchens if spoilage is visibly down.

## Risks

- Volunteers forget to scan items out, so counts drift upward. A monthly "recount" prompt may
  be needed.
- Printed QR codes get wet and smudged near the sinks. Laminated labels add a small cost.
- The restock score weights are guesses; they should be tuned after the pilot.
