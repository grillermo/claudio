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

## Claude Code: no list command (fallback list)

Claude Code has **no command or flag that lists models**. `claude --help` has no `models`
subcommand (`claude models` is taken as a prompt), and the docs
(<https://code.claude.com/docs/en/model-config>) only show models in the interactive `/model`
picker. What the CLI does report is the alias examples in its `--model` help:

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

So the Claude list is:

1. the quoted aliases in the `--model` entry of `claude --help` (`ParseClaudeHelpModels`:
   `fable, opus, sonnet` today), then
2. **fallback:** the aliases the docs list, `ClaudeFallbackModels`:
   `default, best, fable, opus, sonnet, haiku, opusplan, sonnet[1m], opus[1m]`.

`sources.claude` says `claude --help aliases + fallback aliases`, or `fallback` when the help
could not be read. Efforts come from the parentheses on the `--effort` line; fallback
`low, medium, high, xhigh, max`.

A **full model name** (`claude-opus-5-5`) is not in that list but is valid. The server accepts
any name shaped `claude-<…>` (`model.IsClaudeModelID`) for the Claude keys. Before launching
with one, the runner probes it once and caches the answer for 6 hours:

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
{"claude":["fable","opus","sonnet","default","best","haiku","opusplan","sonnet[1m]","opus[1m]"],
 "agy":["gemini-4-neon-high","…","claude-sonnet-5-5-high"],
 "efforts":{"claude":["low","medium","high","xhigh","max"],"agy":["none","low","medium","high","xhigh","max"]},
 "sources":{"claude":"claude --help aliases + fallback aliases","agy":"agy models"},
 "fetched_at":"2026-12-22T18:00:00Z"}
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
