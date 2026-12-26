# A new task kind: `explainer`, always on agy

Status: draft, for review. No code changes in this pass — this spec only.

## What you asked for

A new kind of Claudio task whose only job is to explain something to you — in terms you
understand — that always runs on the agy harness rather than Claude. Two or three paragraphs
about you, pulled from `~/c/ai-job-search`, so the explainer can tailor its explanations. A
proposal for the orchestrator and task-to-model-selector changes this needs.

## 1. The profile paragraphs

Read from `~/c/ai-job-search/CLAUDE.md`, `.claude/skills/job-application-assistant/01-candidate-profile.md`
and `02-behavioral-profile.md`, nothing else; nothing there was changed. Every claim below is
attributed to those files; a bracketed note marks anything extrapolated rather than stated
outright. **Please correct this section** — it is the part of the design most worth your review.

> Guillermo Siliceo Trueba has spent about 14 years as a hands-on Ruby on Rails engineer, and was
> CTO or engineering lead at several startups (Bandtastic, Bebitos, Aliada, Tandem) before three
> years as Engineering Manager at Immunefi, leading a team that grew to 11 full-stack engineers;
> most recently he has taken short fractional-CTO engagements. He has no completed university
> degree (unfinished coursework in administrative information systems and graphic design) and
> built his career on shipped results rather than credentials. He is also the owner and main user
> of Claudio itself, and of a larger personal setup of Claude Code and agy-based tooling
> (`agents-configs`, `git-sync`, `gworktree`, and several other self-built CLIs) that he runs his
> own side projects and client work through — so an explainer feature here is, in effect,
> explaining his own infrastructure back to him.
>
> He is deeply fluent in Ruby/Rails, PostgreSQL, Sidekiq/Redis, CI/CD, automated testing, and
> engineering/team process — his primary professional depth. He is advanced in React/JavaScript
> and proficient in Python; he rates his own Go and Swift as side-project level, and his
> TypeScript as limited, never "advanced" or "years of experience." He has no production
> experience with large-scale distributed systems or microservices (his career has been
> well-structured Rails monoliths at startup scale) or with machine learning. *[Extrapolated,
> not stated directly: because he now runs a large share of his own code through Claude Code and
> other coding agents and reviews their output rather than writing all of it by hand, he likely
> reads and reasons about code across more languages than the list above suggests, even in ones
> he would not write idiomatically unaided.]*
>
> *[This whole paragraph is inferred, not stated: the source files describe his job-search
> positioning and working style, not explicitly how he wants technical explanations delivered.]*
> He has low tolerance for bureaucracy and process for its own sake, prefers direct, candid,
> low-fluff communication, and values concrete, evidence-based claims over hedged or vague ones —
> a preference echoed in his own standing rule that his coding agents show evidence before
> asserting something works. As a builder-leader who still codes daily but increasingly works
> through delegation and review rather than writing every line himself, an explanation probably
> lands best when it assumes solid general software-engineering judgment and ties unfamiliar
> concepts back to things he already knows well — Rails, Postgres, Sidekiq/Redis, CI/CD, his own
> agent-orchestration workflow — rather than assuming fluency in whatever specific framework or
> domain is being explained.

Left out on purpose, per your instruction: contact details, salary/compensation figures, employer
internals, and anything about specific job applications or clients.

## 2. Where the profile lives, and how it reaches the prompt

The spec itself is committed to the repo, so the paragraphs above must stay free of anything
sensitive — which they are. But the full, living profile (which may grow, and which you may want
to edit more freely than a committed file allows) should **not** default to living in the repo.

**Option A — a new Settings field, in the database (recommended).** Add `Profile string` to a new
`model.ExplainerSettings`, with `GET /api/settings/explainer` and
`PUT /api/settings/explainer` (`UpdateExplainerSettingsRequest{Profile string}`) next to the
existing `/api/settings/models` and `/api/settings/agents`. The runner fetches it at launch time,
the same way `launchTaskInfo` already fetches `ModelSettings` via `r.Client.ModelSettings(ctx)`
before every launch (`internal/runner/runner.go:518-526`). A Settings screen field
(multi-line text, like a note) lets you edit it from the app or from your phone, with no deploy
and no SSH. It is never written into `Task.Prompt`, so it never appears in the task list or graph
JSON — only the launched agent sees it, for that one run.

**Option B — a file outside the repo**, e.g. `~/.claudio/explainer-profile.md` on the runner
machine, read directly from disk at launch (the way `ClaudeConfigDirs` is read for usage stats).
Simpler to wire (no new table, no new endpoint), but it is only edit­able by hand on whichever
machine runs the task, doesn't follow you to the phone, and — since today only one machine
(the PC) actually runs `claudio-runner` — would need to be kept in sync by hand if that changes.

**Recommendation: Option A.** It mirrors the precedent `ModelSettings` already set (DB beats
flags beats env, fetched fresh per launch), it's editable from the Settings screen on any device,
and it keeps the profile out of both the repo and any one machine's filesystem.

**How it reaches the prompt:** a new helper, parallel to `ComposeTaskPrompt`
(`internal/runner/runner.go:606-642`), prepends a `## About the person you're explaining this to`
section built from `ExplainerSettings.Profile` to an explainer task's prompt, only when
`task.Kind == model.TaskKindExplainer`. Like the Upstream Context section, it is composed at
launch time and never written back to the stored `Task.Prompt`.

## 3. How a task becomes an `explainer`

Recommend **both**, because that's already how every other kind works today: you may set `kind`
explicitly on `POST /api/tasks` (`internal/model/model.go:613`, validated in
`internal/store/tasks.go:296-305`), *or* the orchestrator may choose it when it places an
untyped draft — the same two paths `task`/`plan`/`execute`/`deploy` already go through
(task #945's report, section 1). Adding a fifth value is no new conceptual surface, just:

- **In the app:** the task composer (`ios/Sources/Claudio/NewTaskButton.swift`,
  `ios/Sources/Claudio/Mac/NewTaskPanel.swift`) currently has no kind picker at all — you can't
  pick `plan`/`execute`/`deploy` by hand today either. Add a small toggle to the composer, e.g.
  "Explain" vs. "Do" (default "Do"), that sends `kind: "explainer"` on `POST /api/tasks` when set.
  This is the only case a human picks a kind directly, so it's a deliberate opt-in for "I want an
  explanation, not a change," useful when dictating by voice and you don't want to count on
  wording alone.
- **By the orchestrator:** add a rule to `orchestratorSystemPrompt` (`internal/runner/orchestrator.go:23`)
  alongside rule 6 ("Kinds"): a draft that asks to understand, explain, or walk through something
  — and does not ask to build, fix, or ship anything — gets `kind: "explainer"` instead of
  `task`. This reclassifies a kind-less voice memo like "explain how the deploy task decides
  what to run" the same way the orchestrator already decides `plan` vs. `execute` vs. `task` today.

## 4. Orchestrator changes

- **`orchestratorJSONSchema`** (`internal/runner/orchestrator.go:91-168`): add `"explainer"` to
  the `kind` enum (line 126).
- **`orchestratorSystemPrompt`**: extend the "Words" paragraph's kind list and rule 6 ("Kinds")
  with: *"Use kind explainer for a task that only explains something to the user — how code or a
  system works, why a decision was made, what a document means — and changes nothing. It always
  runs on agy."* Also extend the "very simple project" exception (the bullet that starts "Each
  new project gets exactly one task of kind deploy…") to name `explainer` alongside the existing
  "research question... investigates... writes docs" language, since an explainer ships no code
  by definition.
- **`checkTask`** (`internal/runner/orchestrator.go:719-747`): add a case for
  `model.TaskKindExplainer` to the kind switch (no `plan_path` required, same placement checks as
  `task`/`deploy` — it needs no special edge rules).
- **`isVerySimpleProject`** (`internal/runner/orchestrator.go:501-506`): extend the kind check
  from `work[0].Kind == "" || work[0].Kind == model.TaskKindTask` to also accept
  `model.TaskKindExplainer`, so a new project made of one explainer task skips the deploy task
  automatically, the same way a research or docs-only task does today.
- **Placement**: no new placement rules. An explainer can join an existing project as a
  `follow_up` (e.g., "explain what task #123 just shipped") exactly like any other kind; a
  standalone one is `independent` and, per the point above, gets no deploy task.
- **`orchestratorAgentFile`** (`internal/runner/agy.go:54-84`), the agy-side system prompt for
  the orchestrator's own read-only pass: mirror the same kind rule, so an orchestrator pass
  running on agy classifies explainer requests the same way a Claude-run pass does.

## 5. Task-to-model selector changes

**Forcing agy.** Today the agent (Claude vs. agy) is picked per launch by `pickAgent`
(`internal/runner/agy.go:155-177`), independent of kind. An explainer must bypass that pick
entirely: in `launchTaskInfo` (`internal/runner/runner.go:517-533`), add a check before
`agent := r.pickAgent(ctx)` — when `taskKind == model.TaskKindExplainer`, skip the picker and use
`AgentCmdAgy` unconditionally, regardless of `-agent-cmd`. This is a deliberate exception to
`-agent-cmd clauto` too: an operator who runs a Claude-only runner should still have explainer
tasks work, the same way they'd still want the orchestrator's own agent file installed (see
below) — unless you'd rather `-agent-cmd clauto` mean "no agy, ever, for anything," which the
next point lets you choose.

**Readiness.** `EnsureAgySetup` (`internal/runner/agy.go:91-147`, installs the orchestrator agent
file and checks agy's MCP config) is currently only called when `-agent-cmd` isn't `clauto`
(`cmd/claudio-runner/main.go:75-84`). Recommend calling it unconditionally at startup (log on
failure, don't fail the whole runner) so explainer tasks work even on a runner whose general
`-agent-cmd` is `agent` or `clauto`. If you'd rather `-agent-cmd clauto` mean "never touch agy,"
say so in review and this becomes a flag-gated exception instead.

**When agy is unavailable or out of quota — two options:**

- **A (recommended): fail the launch, same as any other launch failure.** If the `agy` binary is
  missing, its MCP config isn't set up, or the CLI itself refuses (bad auth, no quota), the error
  already bubbles up through `launchAgyWithSettings` → `failLaunch` → `needs_review`
  (`internal/runner/runner.go:443-449`), with the real message attached. No new code path: an
  explainer task simply fails visibly instead of silently, and you can retry later, or edit the
  task's kind to `task` by hand to run it on Claude instead. This keeps "exclusively agy"
  meaning what it says, and never spends Claude capacity on a kind you asked to keep off it.
- **B: fall back to Claude automatically**, recording a `ModelWarning` the way `vetModel` already
  does for a rejected model (`internal/runner/models.go:481-503`). Always produces an
  explanation, but quietly breaks "exclusively agy," and spends the Claude headroom you may have
  wanted explainer tasks to leave alone.

Recommend **A**.

**Model and effort.** Add a dedicated pair, parallel to the existing plan/execute agy overrides,
rather than reusing `agy_task_model`: `AgyExplainerModel`, `AgyExplainerEffort` on
`model.ModelSettings` (`internal/model/model.go:183-193`) and
`UpdateModelSettingsRequest` (lines 218-228), `-agy-explainer-model` /
`CLAUDIO_AGY_EXPLAINER_MODEL` and `-agy-explainer-effort` / `CLAUDIO_AGY_EXPLAINER_EFFORT` flags
in `cmd/claudio-runner/main.go` (next to `-agy-plan-model` etc., lines ~53-58), a case in
`agyConfigForKind` (`internal/runner/agy.go:233-242`) for `model.TaskKindExplainer`, and the same
field in `AgyTaskModels`/`mergeAgyConfig`. A dedicated setting, rather than falling back to
`agy_task_model`, lets you give explanations a stronger model or higher effort than routine agy
task-kind launches without changing those too — reasonable, since an explanation tailored to you
personally is arguably worth more reasoning than a routine task. Leave the default effort empty
(agy's own default) until you've seen a few real explainer tasks and have a view on it.

`modelKind()` (`internal/runner/modelkind.go:25-33`) needs **no change**: it already returns the
task's own kind unchanged whenever that kind isn't `""`/`task`, so `explainer` passes straight
through today.

## 6. What the explainer delivers, and what agy can't do for it

Every Claudio task — any kind, either agent — already reports back the same way: a Markdown
summary handed to `complete_task` (orchestrator rule 5: short headings or bold labels, bullet
lists, code spans, a Tests line), which the app renders in the task's detail view. **Recommend
explainer tasks use exactly this, with nothing new**, rather than building a second delivery
path. The explanation *is* the summary.

Two things agy does not load, that a task prompt must therefore not depend on
(`docs/agy-orchestrator-compat.md`, row 19 — verified on this machine, agy 1.6.1):

- **No `~/.claude` skills.** The `report`/`overexplain` skills (which write a styled HTML page
  and publish it via `file_server`) are Claude Code conventions an agy task never sees. If you
  want an explainer to produce a shareable HTML page instead of an inline Markdown summary, its
  prompt would have to spell out, by hand, the same steps those skills already encode (write the
  page, call `file_server`'s `upload_file` MCP tool directly, run
  `~/.local/bin/claudio notify` for the link) — the same way `agyTaskInstructions`
  (`internal/runner/agy.go:182-192`) already spells out commit-and-`complete_task` discipline
  because agy has no `finishing-a-development-branch` skill to fall back on. Whether a *plain*
  (non-custom-agent) agy task launch can actually call `file_server`'s MCP tool and a shell
  command the way a Claude task can is **not verified** by the compat doc — it only confirms the
  `claudio` MCP server (row 14) and the orchestrator's own heavily-restricted custom agent (row
  6). Test that before committing to an HTML-report path.
- **No `~/.claude/CLAUDE.md` rules.** Things like "always use the report skill for findings," "
  never notify through ntfy," or any other standing rule you rely on in interactive sessions
  don't apply to an agy-run explainer unless the prompt restates them. Given the recommendation
  above (plain Markdown summary via `complete_task`, which the orchestrator's prompt already
  mandates independent of `~/.claude`), none of this matters for the default path — it only
  becomes relevant if you later want the richer HTML-report option.

The `claudio` MCP server itself (`complete_task`, `ask_question`) is already configured and
verified for agy tasks (compat doc row 14), so nothing new is needed there.

## 7. Store, API, and app changes

**Store / model (Go):**
- `internal/model/model.go`: add `TaskKindExplainer = "explainer"` next to the other `TaskKind*`
  constants (line ~275); extend the doc comment.
- `internal/store/tasks.go`: add `model.TaskKindExplainer` to the valid-kind switch in
  `insertTaskWithStatus` (line ~296-301). No other change — the `deploy`-only project check
  stays as is, and `needsFinalTask` (`internal/store/projects.go:803-813`) is already kind-agnostic
  beyond excluding `deploy`, so a lone explainer task in its own project already correctly gets no
  forced deploy task without any change there.
- `internal/model/model.go`: add `ExplainerSettings{Profile string}` and
  `UpdateExplainerSettingsRequest{Profile string}`; extend `ModelSettings` /
  `UpdateModelSettingsRequest` with `AgyExplainerModel`/`AgyExplainerEffort` (section 5).
- New API routes: `GET /api/settings/explainer`, `PUT /api/settings/explainer` (wherever
  `/api/settings/models` and `/api/settings/agents` are routed — likely `internal/api`, not read
  in this pass; name it for the implementer to locate).

**Runner (Go):** `internal/runner/orchestrator.go`, `internal/runner/agy.go`,
`internal/runner/runner.go`, `cmd/claudio-runner/main.go` as detailed in sections 4-6.

**iOS/macOS app (Swift):**
- `ios/Sources/ClaudioCore/GraphModels.swift`: add `case explainer` to `TaskKind` (line 4-9).
- `ios/Sources/Claudio/GraphNodeViews.swift`: add an icon/case to `TaskKindBadge` (line 65-88),
  e.g. `.explainer: "text.bubble"`.
- `ios/Sources/ClaudioCore/ModelSettings.swift`: add `agyExplainerModel`/`agyExplainerEffort`
  fields, coding keys, and decode defaults, mirroring the existing agy plan/execute fields.
- `ios/Sources/Claudio/SettingsView.swift` (`ModelsSection`, line ~142-240): add the explainer
  model/effort controls next to the existing agy plan/execute/task-default controls.
- A new Settings section or screen for the profile text (a multi-line editor bound to the new
  `ExplainerSettings.Profile`), kept visually separate from the model settings since it's
  personal data, not a model knob.
- `ios/Sources/Claudio/NewTaskButton.swift` / `ios/Sources/Claudio/Mac/NewTaskPanel.swift`: add
  the "Explain" vs. "Do" toggle from section 3.
- `ios/Sources/ClaudioCore/APIRoutes.swift` (not read in this pass, but is where `ModelSettings`'s
  routes live today): add the explainer settings GET/PUT calls.

**Tests:**
- Go: extend `insertTaskWithStatus`'s table test with `explainer`; extend `CheckSuggestions`/
  `checkTask` tests in `orchestrator_test.go` with an explainer task (valid, and the
  very-simple-project no-deploy case); a `modelKind` test asserting `explainer` passes through
  unchanged; an `agyConfigForKind` test for the new case; a `launchTaskInfo`/`pickAgent` test
  asserting an explainer task always resolves to `AgentCmdAgy` regardless of the picker's answer
  (stub `PickerBin` to answer "claude" and assert the launch still goes to agy).
- iOS: `TaskKind` decode test for `"explainer"`; `ModelSettings` round-trip test with the new
  fields; a `ModelSettingsEdit` test covering the new fields' diffing, mirroring the existing ones.
- Manual, once implemented: run one explainer task end-to-end on the PC runner and confirm (a) it
  lands on an `agy-*` tmux session even when the picker would have chosen Claude, (b) the profile
  text reaches the launched prompt but never appears in `Task.Prompt` via `GET /api/tasks/{id}`,
  (c) `complete_task`'s Markdown summary renders correctly in the app.

## Open questions for your review

1. Section 3: is "both" (explicit toggle + orchestrator detection) right, or would you rather
   start with just one of the two?
2. Section 5: agy-unavailable behavior — fail visibly (A, recommended) or fall back to Claude
   with a warning (B)?
3. Section 5: should `-agent-cmd clauto` mean "no agy for anything, including explainers," or
   should explainer tasks always try agy regardless (the spec's default assumption)?
4. Section 6: start with the plain Markdown-summary delivery (recommended), or is a richer
   HTML-report path (file_server + notify, unverified for a plain agy task) worth building and
   testing now?
5. Section 1: anything in the profile paragraphs to correct, add, or cut before they're used to
   tailor real explanations?
