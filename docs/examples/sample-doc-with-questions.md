# Lanternfly Export: choices to make

> **This is a fake document.** It shows the question blocks a document under review can have:
> tap your picks, then **Decide → Send feedback**.

## Storage

Exports are kept for a week so a crew can download one again.

```radio
Where do we keep the **finished exports**?
- Local disk (recommended)
  No new service; the weekly cleanup is one cron line.
- An S3 bucket
- Inside SQLite, as `BLOB` columns
```

## Formats

```checkbox
Which formats ship in the first version?
- CSV
- PDF
- JSON, for the [public API](https://example.com/api)
```

## Rollout

- [ ] A plain task list like this one stays a list
- [ ] It is not a question

```radio
Who gets it first?
- One crew, for a week
- Everyone at once
```
