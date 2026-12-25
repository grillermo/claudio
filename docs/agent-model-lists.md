# How each agent lists its models

Researched on the PC (PC-linux) on 2026-12-22 with **Claude Code 2.1.346** and **agy 1.6.2**.
`claude`, `clauton` and `agy` are zsh functions in an interactive shell (claude-menu and the
agy tmux wrapper). The runner calls the real binaries: `claude` (on `PATH`, via
`~/.local/bin/claude` → mise) and `~/.local/bin/agy`.

The runner code is `internal/runner/models.go`; the parsers are tested against the output
quoted below in `internal/runner/models_test.go`.

## agy: `agy models` (authoritative)

```bash
agy models
```

```
Fetching available models...
gemini-4-neon-high	Gemini Neon (High)
gemini-4-neon-xhigh	Gemini Neon (XHigh)
…
claude-opus-5-5-high	Claude Opus 5.5 (High)
claude-sonnet-5-5-low	Claude Sonnet 5.5 (Low)
claude-sonnet-5-5-medium	Claude Sonnet 5.5 (Medium)
claude-sonnet-5-5-high	Claude Sonnet 5.5 (High)
```

One `<id>\t<label>` line per model after a `Fetching…` line; exit 0. It has no flags other than
`-h` (`--output-format json` gives `flags provided but not defined`). `ParseAgyModels` keeps the
first tab-separated field of each line. The ids are what `--model` takes.

Effort levels: the `--effort` line of `agy --help`,
`Reasoning effort for the current CLI session (none|low|medium|high|xhigh|max)`.
`ParseEffortLevels` reads the parentheses. Fallback: `none, low, medium, high, xhigh, max`.

An unknown model fails at once, before any tokens, with **exit 1**:

```
error: invalid model selection (--model "bogus-x" --effort ""): model bogus-x is not recognized as a known model or custom model in settings
Available models:
  Gemini Neon (High)
  …
```

With `--output-format json` the same text is in `"error"` with `"status":"ERROR"`. agy also
accepts "custom models in settings" (its `settings.json`), which `agy models` may not list; set
those through the runner flags rather than the Settings screen if you use any.

## Claude Code: `/model` picker via `model-catalog` cache (with alias fallback)

Claude Code still has **no command or flag that lists models** (`claude models` is taken as a
prompt). However, Claude Code caches the exact catalog that drives its interactive `/model`
picker in `<claude-config-dir>/cache/model-catalog/*-cc.json` (excluding `*.badges.json` and
`published-*.json`).

The runner searches its configured `-claude-config-dirs` (`~/.claude`,
`~/.local/share/claude-swap/sessions/*`), parses every `*-cc.json` with
`ParseClaudeModelCatalog`, and picks the freshest one by `fetchedAt` (breaking ties by mtime).
This requires no interactive TUI, no prompt, no tokens, and never touches the user's saved
Claude model.

Each non-disabled, non-deprecated model in `catalog.config.models` appears in the exact order
of the `/model` picker (`main` section first, then `overflow` under "More models"), with
`"default"` (`Default (recommended)`) prepended. Verified on the PC on 2026-12-25 with
**Claude Code 2.1.357**:

| `/model` picker label | `--model` value | Section |
|---|---|---|
| `Default (recommended)` | `default` | default |
| `Opus 5.6` | `claude-opus-5-6` | main |
| `Sonnet 5.6` | `claude-sonnet-5-6` | main |
| `Fable 5.2` | `claude-fable-5-2` | main |
| `Haiku 5.5` | `claude-haiku-5-5` | main |
| `Opus 5.5` | `claude-opus-5-5` | overflow |
| `Sonnet 5.5` | `claude-sonnet-5-5` | overflow |
| `Fable 5.1` | `claude-fable-5-1` | overflow |
| `Haiku 4.5` | `claude-haiku-4-5-20251001` | overflow |
| `Sonnet 5` | `claude-sonnet-5` | overflow |
| `Opus 5` | `claude-opus-5` | overflow |
| `Fable 5` | `claude-fable-5` | overflow |
| `Opus 4.8` | `claude-opus-4-8` | overflow |
| `Opus 4.7` | `claude-opus-4-7` | overflow |
| `Opus 4.6` | `claude-opus-4-6` | overflow |

`claude-sonnet-4-6` has `"section": "deprecated", "disabled": true` and is omitted.
When read from the cache, `sources.claude` is `"claude model-catalog"`, `claude` carries the
ordered `--model` values, and the optional `claude_labels` map carries the picker display names
so the iOS/macOS Settings pickers show e.g. `Opus 5.6` while saving `claude-opus-5-6` (older
apps and servers ignore `claude_labels` and continue working).

When no `*-cc.json` cache file is readable, the runner falls back to:

1. the quoted aliases in the `--model` entry of `claude --help` (`ParseClaudeHelpModels`:
   `fable, opus, sonnet`), then
2. **fallback:** the aliases the docs list, `ClaudeFallbackModels`:
   `default, best, fable, opus, sonnet, haiku, opusplan, sonnet[1m], opus[1m]`.

In that fallback mode `sources.claude` is `"claude --help aliases + fallback aliases"`, or
`"fallback"` when `claude --help` could not be read. Efforts always come from the parentheses
on the `--effort` line of `claude --help` (`low, medium, high, xhigh, max`).

```bash
claude --help
```

```
  --effort <level>                      Effort level for the current session
                                        (low, medium, high, xhigh, max)
  --model <model>                       Model for the current session. Use an
                                        alias for the latest model (e.g.
                                        'fable', 'opus', or 'sonnet') or a
                                        model's full name.
```

A **full model name** (`claude-opus-5-5`) is always accepted by shape
(`model.IsClaudeModelID`) on `PUT /api/settings/models`. At launch, `ModelCatalog.Accepts`
accepts both the discovered `/model` list and the documented aliases in `ClaudeFallbackModels`
without probing — so a previously saved alias not shown in `/model` (such as `opusplan`,
`opus`, or `sonnet[1m]`) keeps working at launch and stays visible in Settings without being
silently replaced. Any other full model name is probed once and cached for 6 hours:

```bash
claude -p --model claude-opus-5-5 --output-format json --tools "" --strict-mcp-config --no-session-persistence "Reply with the single word OK."
```

An unknown or retired model fails in about 0.4 s with **exit 1**, no tokens spent, and:

```
There's an issue with the selected model (claude-bogus-9). It may not exist or you may not have access to it. Run --model to pick a different model.
```

(in JSON: `"is_error":true,"api_error_status":404,"result":"There's an issue with the selected model …"`).
Claude Code also prints `Claude Code doesn't recognize the model "…", so it assumes a context
window of 1m tokens` for any id it has no metadata for; that is only a warning and is **not**
treated as a rejection. A valid full name costs one tiny request per 6 hours. A probe that fails
for another reason (network, auth) does not block the launch and is not cached. Aliases are
never probed.

### Which model an alias means

The installed Claude Code decides, not Claudio. Checked on the PC on 2026-12-24 with
`claude -p --model sonnet --output-format json` (read the keys of `modelUsage`):

| Claude Code | `sonnet` runs |
|---|---|
| 2.1.346 | `claude-sonnet-5-5` |
| 2.1.357 | `claude-sonnet-5-6` |

So a new model needs a Claude Code update (`mise upgrade claude`), not a Claudio change. The
runner starts `claude` afresh for each job, so it needs no restart. The full id
`claude-sonnet-5-6` also works through `clauto` and `clauton`, but pinning it in Settings or a
flag stops the alias from moving to later models. agy 5.6 models: none in `agy models` on
2026-12-24, so `DefaultAgyModel` stays `claude-sonnet-5-5-medium`.

## What the runner publishes

Every `-models-ttl` (default 5 min) the runner rediscovers the lists and posts them:

```
POST /api/settings/models/available
{"claude":["default","claude-opus-5-6","claude-sonnet-5-6","…","claude-opus-4-6"],
 "claude_labels":{"default":"Default (recommended)","claude-opus-5-6":"Opus 5.6","…":"…"},
 "agy":["gemini-4-neon-high","…","claude-sonnet-5-5-high"],
 "efforts":{"claude":["low","medium","high","xhigh","max"],"agy":["none","low","medium","high","xhigh","max"]},
 "sources":{"claude":"claude model-catalog","agy":"agy models"},
 "fetched_at":"2026-12-25T16:00:00Z"}
```

`GET /api/settings/models/available` returns the same object plus `"model_warning"` (null, or
the last rejected model, see below). Before the runner has posted, every list is `[]` and
`fetched_at` is null. A POST that changes a list publishes `settings.updated` with
`available_models` set.

`PUT /api/settings/models` checks model keys against these lists: `plan_model` and
`execute_model` against `claude`, the `agy_*_model` keys against `agy`. A model that is not in a
**non-empty** list gets **422** with the choices; an empty list (nothing discovered, or agy
missing) accepts any value, and `""` always clears.

## Discontinued models

A model can disappear after it was saved. On each launch the runner checks the configured model
first (`Runner.vetModel`):

- **agy:** not in `agy models` → rejected.
- **Claude:** an alias in the list passes; any other name is probed as above.

A rejected model is replaced, for that launch only, by the runner's flag/env model for the task
kind (`-plan-model`, `-agy-plan-model`, …) when the agent accepts it, otherwise by no `--model`
(the agent's own default). The runner logs it and posts

```
POST /api/settings/models/warning
{"agent":"agy","model":"gemini-3-pro","fallback":"gemini-4-neon-low","task_id":8,
 "message":"agy does not offer model \"gemini-3-pro\" (not in `agy models`). Task #8 launched with gemini-4-neon-low instead; pick another model in Settings."}
```

which becomes `model_warning` (with `at`) on `GET /api/settings/models/available` and a
`settings.updated` event. Saving any model key with `PUT /api/settings/models` clears it. The
launch is never retried in a loop:

- if `clauton` itself exits with the rejection text, the runner launches once more with the
  fallback model and records the warning;
- if an agent rejects its model inside its tmux session anyway, the session goes idle (agy's
  pane is kept open on a non-zero exit), and the reaper, when it flags the task
  `needs_review`, reads the pane, adds "the agent rejected its model (…)" to the task's error and
  records the warning.
