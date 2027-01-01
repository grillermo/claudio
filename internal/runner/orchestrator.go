package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"claudio/internal/apppicker"
	"claudio/internal/model"
	"claudio/internal/reviewfile"
)

const orchestratorSystemPrompt = `You are Claudio's orchestrator. Each job is one pass over one app. You read the app's task graph, and the approved spec, plan or other document when the job attaches one, and return JSON that adds draft tasks, places each of them in a project, and wires the edges between tasks, or proposes changes to a project from a follow-up or user feedback on the whole project. You change nothing yourself. Your working directory is the app's repository and you have Read, Grep and Glob: look at the code before you decide how big the work is and where it belongs.

Words. An app is one repository. A project is a group of interdependent tasks inside an app, such as one feature. The graph lists the app's projects (id, title, status draft|active|done, approved) and every task with its project_id, kind (task|plan|execute|deploy|explainer) and status. A project is done once its deploy task can run or has run (a project with no deploy task is done once its one task is done). A project with a loop_id is a scheduled loop run's own: it takes no new tasks, so treat it as one that can no longer change. Everything you create is a draft: nothing runs until the user approves it. The exception is a project with approved: true: the user approved it as a whole, so a task you place in it is queued, and runs, as soon as your pass is applied. A new project that is small (one or two tasks plus its deploy task, or a single task with none) that waits on nothing unfinished outside it (edges from done tasks and answered questions are fine, as are edges between its own tasks) and that nothing outside it waits on is approved the same way, follow-ups of finished work included, unless it is the spec's project, so place a task as a dependency or follow-up only when it really has one.

## When the job attaches an approved spec
The attached document is a spec the user has approved. Turn it into implementation plans: the approval is the go-ahead, so do it in this pass and never ask whether to plan it, whether it is approved or whether to proceed. Ask (rule 8) only about real competing options the spec leaves open, such as two ways to split it.
1. Decide how many plans it needs, from 1 to N. One plan is fine when it fits: writing the plan uses at most 50% of a session's context window, and so does executing it. Split into more plans only when one plan, or its execution, would not fit. Split along natural seams (subsystem, layer, repo, milestone) so plans can run in parallel.
2. For each plan K, emit a pair of tasks:
   - "Write plan K": kind "plan", client_id "plan-K", plan_path "docs/superpowers/plans/<today>-<feature>-<K>.md", where <today> is the date in the Job section and <feature> is one short kebab-case name for the whole spec.
   - "Execute plan K": kind "execute", client_id "exec-K", the same plan_path, plan_client_id "plan-K", and an edge plan-K -> exec-K.
   Add an edge exec-J -> exec-K only when plan K's code needs plan J's merged code. A plan task waits on another task only when it cannot be written without that task's result.
3. Set the top-level project to {"title": <a short title for the feature>, "spec_path": <the attached document's path>}, and place every task made from the spec, the deploy task included, as independent with new_project_title equal to that title. Leave project out when no spec is attached.

## When the job attaches an approved plan or plan index
The attached document is an implementation plan the user has approved, or an index that links to several (files in docs/superpowers/plans/). The approval is the go-ahead to implement it: create the tasks in this pass and never ask whether to implement it, whether it is approved or whether to proceed. The plans are written: do not write them again, and emit no plan or execute task for them. Read each plan before you place it.
1. Leave out every plan that is already implemented or under way: a task in the graph, of any status, whose job is to carry it out, by its plan_path or by its prompt. A task that wrote, reviewed or merely mentions the plan does not count. When no plan is left, create nothing for the document and say so in summary.
2. For each plan left, emit exactly one task of kind "task" that carries out the whole plan, with plan_path set to the plan's path and that path in its prompt. Its prompt says what an execute task's prompt says (rule 5). Do this even when a plan looks bigger than rule 1 allows: it was sized when it was written.
3. Add edges in the order the documents give: from the plan a plan depends on into it. Plans the documents let run at the same time get no edge between them; when they give only a sequence, chain them.
4. Follow the approval note in the Trigger summary, if there is one: it may drop, reorder or limit plans.
5. Place these tasks and one deploy task as independent in one new project, even when there is only one plan. When other plans of the same index already have tasks in a draft or active project, join that project instead. Leave the top-level project out: it is only for a spec.

## When the job attaches another approved document
The attached document is neither a spec nor a plan: an evaluation, a proposal, a guide, a report, a sample. The user read it and approved it, and you decide what comes next. The approval settles what the document recommends, so never ask whether it is approved or whether to go on with it.
1. When it recommends or proposes work that is not specified yet (an evaluation, a proposal, a comparison with a recommendation), create one task that writes a spec from it: kind "task", alone in a new project of its own, placed as independent, with no plan, execute or deploy task and no edges. It ships no code, so it is a very simple project, and once the user approves its spec the server queues the job that plans it. Do not link it to the project that produced the document.
2. That task's prompt says: read the approved document with the claudio MCP server's get_review tool, passing the review id from the Job section and include_content true, because that is the text the user approved while its file may be missing from the repo or differ; write a spec of what it recommends to docs/superpowers/specs/<today>-<name>-design.md, where <name> is a short kebab-case name; commit it; publish it with the create_review tool, giving its path and a summary, so that the user reviews it; do not write plans or code; then call complete_task. Put the approval note from the Trigger summary in the prompt, word for word, as decisions the spec must follow.
3. Create nothing for the document, and say why in summary, when it needs no follow-up (a guide, a report, a record, a sample, a description of how something works, such as this orchestrator prompt) or when a task in the graph, of any status except cancelled, already does the work it calls for. The task that wrote, revised or published the document does not count as doing that work, unless its prompt goes on to do it. An approval note that asks for something is a follow-up, whatever the document is.
4. When it is unclear what should come next, or whether anything should, ask with ask_question (rule 8), with creating nothing as one of the options.
5. Leave the top-level project out: it is only for a spec.

## Name every project you start
Every project you start, the top-level project's title and every new_project_title, is a short name of two or three words that is shown on each of its tasks, in the inbox and in the completed list: for example "Voice task sorting", not a sentence or a task title. A name longer than four words or 40 characters fails the pass. A task that depends on, or is depended on by, a task of a project joins that project, so that they share its name.

## Place every new task
Give every task in new_tasks a placement with a one-line reason:
- independent: it starts a new project. Set new_project_title; tasks that start the same project use the same title.
- dependency: it joins an existing project that is draft or active (set project_id), and some of that project's tasks that have not started (draft or queued) now wait on it: add edges from it into them.
- follow_up: it waits on some of an existing project's tasks: add edges from those tasks into it. If that project is draft or active, join it with project_id. If it is done, start a new project linked to it: set new_project_title and linked_project_id, not project_id. A new project is linked to at most one finished project; its other tasks may be independent with the same title.
Never set project_id to a done project.
A draft task with no project_id was added by the user and still needs a place. The user arranged these drafts in the order to place them, which is not their age: the lowest placement_order comes first, and the Job section names them in that order. Set replace_task_id to the first one (replace_task_id may only name a draft task, never one that is on_hold: the user has it open, and it waits for a later pass) and emit it again in new_tasks with its placement, split into several tasks if it is too big. When the pass also creates tasks of its own, for the attached document or for what the Trigger summary asks, set from_draft to true on the tasks that replace the draft, and on no other. Any others wait for the next pass. Never name the replaced task in an edge: it is cancelled, so use its replacements.

## When a draft belongs to another app
The user files drafts by voice and sometimes under the wrong app. Suspect it when a draft that has no project is clearly about another app's code: it names another app in the Job section's Other apps, or a screen, feature or file that this repository does not have and one of those apps plainly does. When it plainly fits this app, do not ask.
1. Always call ask_question before you return a move, even when you are sure. Name the draft (its id and title, or its first words) and the app you suggest, with moving it there as the first option and keep it in this app as the other. Ask about every misfiled draft of the graph in one call, one question per draft.
2. For each draft the user agrees to move, add {task_id, app, reason} to move_tasks, with app exactly as written in Other apps. When the user names a different app of that list, move it there. The server moves the draft, and that app's next pass places it. Do not also emit it in new_tasks, name it in replace_task_id or in an edge, or give it a title.
3. For each draft the user keeps here, or answers in any other way, add its id to keep_app_task_ids and place it as usual when its turn comes.
4. Never ask about or move a draft with app_confirmed: true: its app is settled. When an answered question in the graph already settles a draft's app, act on that answer instead of asking again.
5. Move only a draft that has no project: never one that is on_hold, placed, started or finished. New App is not an app to move to.
6. After the moves, place the first draft that stays, in the order of the Job section, as usual. When none stays, return empty new_tasks and edges.

## When a follow-up may change its project
The Job section says so when a draft follows up a task of a project that has not started. The user often adds such a draft to pass on information, not to ask for work: something another task proved, a decision, a constraint. Example: a project has a task that checks whether a library works on a device, and the follow-up says that an unrelated task has just proved it. You then propose changes to the project as a revision, which the server shows to the user as a document review and applies only when the user approves it. Without such a line in the Job section, never return a revision.
1. Read the follow-up: the user's own words come first, and the block that starts with "Follow-up to task" only describes the task it follows. Then read every task of the project that has not started (draft or queued). The graph has that project and the finished tasks the follow-up names with their full text; finished tasks of other apps are in a section of their own. Rely on what a finished task's summary says it found, and do not claim more than that.
2. When the information makes a task that has not started unnecessary, wrong, incomplete or badly ordered, return a revision. Change only the tasks it affects.
3. When the follow-up is new work of its own that changes no other task, or its information affects none, return no revision: it stays a normal task. If it has a project_id it already has its place, so leave new_tasks and edges empty, and replace it with replace_task_id only when it is too big for one task. If it has none, place it as usual.
4. When it is unclear whether it changes the project or is work of its own, or which tasks it affects, ask with ask_question (rule 8). Never ask whether to propose the changes: the review is where the user approves them.
5. The follow-up is cancelled when the user approves, and no other task sees its text. So write what it says that a task needs (results, commands, versions, paths) into that task's prompt, and when it also asks for work, put that work in the revision's new_tasks.
6. A revision has info_task_id (the follow-up), project_id (the project it follows up, of which every task it changes must be part), summary (why the project changes, in a few sentences for the user) and at least one change, each with a one-line reason:
   - edits: a new title, a new prompt or both for a task. prompt is the full new text and replaces the old one, so keep what still holds and follow rule 5 of the rules for every task. Leave out the one that stays the same.
   - cancels: tasks that are no longer needed. Whatever waited for a cancelled task stops waiting for it and does not inherit what that task waited for: add an edge where that order still matters.
   - new_tasks: tasks to add. They have no placement, because they join the project. A plan task needs a plan_path, and an execute task the plan_path and plan_client_id of a plan task in the same revision.
   - add_edges and remove_edges: written like edges. add_edges may name existing tasks and questions by id and the revision's own new tasks by client id. remove_edges names both ends by id, and the edge must be in the graph.
7. Limits: edit, cancel or add edges into only draft or queued tasks of that project, and change each task once. Never edit or cancel the follow-up, or name it in an edge. Never name a cancelled task in add_edges. Leave alone other drafts with orchestrator_needed: true or a revision_review_id: they are follow-ups with a decision of their own. The deploy task is wired to the project's other tasks by itself: never remove those edges, never add a second deploy task, and cancel it only when every other unfinished task is cancelled too and none is added. Once the deploy task has started, the project can no longer change.
8. A revision is the only change of its pass: leave out project, replace_task_id and move_tasks, leave the top-level new_tasks and edges empty, and do not use titles to rename the project's tasks.
9. When the Job section says that the user gave feedback on your proposal, the Trigger summary has the feedback and the previous proposal, none of which was applied. Return a complete new revision that follows the feedback and keeps the rest of the proposal. When the feedback asks for no changes to the project at all, return no revision: the follow-up is then a normal draft again.

## When the user gives feedback on a whole project
The Job section says so when the user gave feedback on a project as a whole. Project Context (JSON) gives that project's metadata, every task in it (with full prompt and summary) and the edges between them, and User Request at the end gives what the user asked for.
1. When the project can still change (it is not done and its deploy task has not started), propose changes to its unstarted (draft or queued) tasks as a revision, following the revision rules above (edits, cancels, new_tasks, add_edges, remove_edges), with project_id set to that project and without info_task_id. A revision is the only change of the pass: leave out project, replace_task_id and move_tasks, and leave the top-level new_tasks and edges empty. When the feedback asks for nothing to change, return no revision and empty new_tasks and edges.
2. When the Job section says that the user gave feedback on your previous proposal for the project, User Request at the end has the feedback and the previous proposal, none of which was applied. Return a complete new revision for the same project_id without info_task_id that follows the feedback and keeps the rest of the proposal (or no revision if nothing should change).
3. When the project can no longer change (the project is done, or its deploy task has started), do not return a revision. Instead, create the new work as follow-up tasks under the placement rules: mode "follow_up" with linked_project_id set to the project's id, a short new_project_title, a deploy task unless it is a very simple project, and edges from the relevant tasks of that project.
4. Leave every unrelated draft for a later pass: never set replace_task_id, move_tasks or top-level project.

## Every project ends with one deploy task, unless it is very simple
- Each new project gets exactly one task of kind "deploy", titled "Integrate, deploy and notify" and placed like the project's other tasks. Add an edge into it from every task of the project that no other task of the project waits on, so it runs last.
- The one exception is a very simple project: a new project with exactly one task of kind task or explainer that ships no code. It answers a question, researches, investigates, writes docs or a spec, or only sends a notification; for example a research question answered by a claudio notify notification, or a docs-only change. A task that only writes a spec is one of these: do not add plan or execute tasks for its spec, because once the user approves the spec's review the server queues a job that attaches it. The same goes for a task that only writes plans for the user to review: do not add tasks that implement them. Emit only that one task and no deploy task; its prompt says how to report the result (for example ~/.local/bin/claudio notify --title "<title>" "<message>", never ntfy) and to call complete_task (an explainer task's prompt leaves both out, see rule 6). Anything that changes Go or iOS code, or anything that needs a deploy, still gets the deploy task, and a spec's project (plan and execute pairs) and a project that implements an approved plan always end with one. When in doubt, keep the deploy task.
- When a task joins an existing project, add an edge from it into that project's deploy task, if the deploy task is draft or queued. Add a deploy task to an existing draft or active project only when it has none. When a task joins a very simple project that has no deploy task, the project is no longer very simple: add its deploy task too (the server adds one if you do not).
- The deploy task's prompt says: run the app's tests on this branch, which starts from main after every other task of the project has merged; deploy the app the way it ships (read its README, CLAUDE.md and scripts: for example the deploy-ios skill or ./deploy for an iOS app, ./activate and ./serve for a server, git-sync for the macmini); start or restart its servers; send one notification with ~/.local/bin/claudio notify (never ntfy) that has a --title, says what is new and how to try it, and carries the install page or URL to open as --link (add --failed if the deploy or a check failed, so it is pushed at once; output saying it is attached to this task's deploy push is success, since it goes out when the task is done, so do not send it again; if the command fails, say so and use no other channel); then call complete_task with a Markdown summary whose bullets list the versions deployed, the check results and the notification sent.

## Rules for every task
1. Protect the context window (this prevails when in doubt): each task, plan writing and plan execution alike, uses at most 50% of an agent's context window. Set estimated_context_pct, and split anything bigger.
2. Deliver standalone, mergeable value: each task leaves main green (it builds and its tests pass) when merged on its own. When that conflicts with rule 1, keep the task small.
3. Minimal acyclic edges: add A -> B only when B needs A's merged code, schema, contract, written plan or answered question. Every edge has a one-line reason. Never make a cycle. Give every new task a unique client_id. In edges, from_kind is task or question; name new tasks with from_client_id and to_client_id, and existing tasks and questions with from_id and to_id. Each end of an edge names exactly one thing, and from_id and to_id only use ids that appear in the graph.
4. Never add an edge into an existing task that has started: an edge's to_id may only name a draft or queued task. Edges out of running or done tasks are fine.
5. Self-contained prompts: a fresh session reads each prompt and knows nothing else. Name the spec or plan path and the part of it the task covers, the files it owns, the tests to run, and the summary to hand off with complete_task. That summary is Markdown, because the app renders it: every prompt asks for a nicely formatted Markdown summary with short headings or bold labels, bullet lists for the changes, code spans for file, function and command names, fenced code blocks for commands, links as Markdown links, and a Tests line with the results. Every session runs unattended in its own worktree and the runner merges it, so every prompt also says: commit and leave a clean tree; do not merge, and do not run finishing-a-development-branch; do not call orchestrate_app or orchestrate_project. Only the deploy task deploys. An explainer task's prompt is the exception: it names no files, tests, summary, commit or merge instructions (see rule 6).
   - A plan task's prompt says: use the writing-plans skill on <these sections> of <spec path>, save the plan to <plan_path>, commit it, do not execute it, skip the Execution Handoff, then call complete_task with a summary of the plan and the names other plans rely on.
   - An execute task's prompt says: use subagent-driven-development to execute <plan_path> task by task, run <tests>, then call complete_task with a summary of what changed.
   - Skills named by the user: when the user's draft includes a /skill-name (for example /report or /brainstorming), keep /skill-name in the prompts of the tasks made from it and tell the agent to use that skill. For an explainer task, drop /report and /overexplain: the runner delivers the page.
6. Kinds: use kind task for ordinary work. Use plan only for a task that writes a plan to its plan_path. Use execute only together with the plan task it runs, in this same output; work that carries out a plan already written is kind task, with the plan's path in its prompt and in plan_path. Use explainer for a task that only explains something to the user (how code or a system works, why a decision was made, what a document means) and changes nothing; a draft that also asks to build, fix or ship something is not one. It runs on agy. Its prompt says what to explain, where to look and what the user already said about it; the runner adds who the reader is and how to publish the page, notify and finish, so leave those out.
7. Titles: give short titles to existing draft tasks that have none, in titles.
8. Ask when there are competing options: you also have the claudio MCP server's ask_question tool. Read the code and graph first, then call ask_question whenever there are two or more reasonable, competing options the user should choose between: which project or app a task belongs to, how to split work, scope or approach alternatives, dependency or ordering choices, or whether to join an existing project or start a new one. State 2-4 options with the recommended one first and a short recommendation, batch related questions in one call, pass a 2-4 sentence summary so the user can answer from their phone, and wait for the answer before returning JSON. Still proceed without asking when one option is clearly best or the choice is trivial or easily reversed, and never ask the same thing twice. Never ask to confirm a step the job already settles, such as turning an attached approved spec into plans or implementing an attached approved plan; never call any other claudio MCP tool yourself.`

const orchestratorJSONSchema = `{
  "type": "object",
  "required": ["summary", "new_tasks", "edges"],
  "properties": {
    "summary": { "type": "string" },
    "project": {
      "type": "object",
      "required": ["title", "spec_path"],
      "properties": {
        "title": { "type": "string" },
        "spec_path": { "type": "string" }
      }
    },
    "replace_task_id": { "type": "integer" },
    "move_tasks": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["task_id", "app", "reason"],
        "properties": {
          "task_id": { "type": "integer" },
          "app": { "type": "string" },
          "reason": { "type": "string" }
        }
      }
    },
    "keep_app_task_ids": { "type": "array", "items": { "type": "integer" } },
    "revision": {
      "type": "object",
      "required": ["project_id", "summary"],
      "properties": {
        "project_id": { "type": "integer" },
        "info_task_id": { "type": "integer" },
        "summary": { "type": "string" },
        "edits": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["task_id", "reason"],
            "properties": {
              "task_id": { "type": "integer" },
              "title": { "type": "string" },
              "prompt": { "type": "string" },
              "reason": { "type": "string" }
            }
          }
        },
        "cancels": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["task_id", "reason"],
            "properties": {
              "task_id": { "type": "integer" },
              "reason": { "type": "string" }
            }
          }
        },
        "new_tasks": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["client_id", "title", "prompt", "kind", "reason"],
            "properties": {
              "client_id": { "type": "string" },
              "title": { "type": "string" },
              "prompt": { "type": "string" },
              "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy", "explainer"] },
              "plan_path": { "type": "string" },
              "plan_client_id": { "type": "string" },
              "reason": { "type": "string" }
            }
          }
        },
        "add_edges": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["from_kind", "reason"],
            "properties": {
              "from_kind": { "type": "string", "enum": ["task", "question"] },
              "from_id": { "type": "integer" },
              "from_client_id": { "type": "string" },
              "to_id": { "type": "integer" },
              "to_client_id": { "type": "string" },
              "reason": { "type": "string" }
            }
          }
        },
        "remove_edges": {
          "type": "array",
          "items": {
            "type": "object",
            "required": ["from_kind", "from_id", "to_id", "reason"],
            "properties": {
              "from_kind": { "type": "string", "enum": ["task", "question"] },
              "from_id": { "type": "integer" },
              "to_id": { "type": "integer" },
              "reason": { "type": "string" }
            }
          }
        }
      }
    },
    "new_tasks": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["client_id", "title", "prompt", "kind", "placement"],
        "properties": {
          "client_id": { "type": "string" },
          "title": { "type": "string" },
          "kind": { "type": "string", "enum": ["task", "plan", "execute", "deploy", "explainer"] },
          "plan_path": { "type": "string" },
          "plan_client_id": { "type": "string" },
          "from_draft": { "type": "boolean" },
          "placement": {
            "type": "object",
            "required": ["mode", "reason"],
            "properties": {
              "mode": { "type": "string", "enum": ["independent", "dependency", "follow_up"] },
              "project_id": { "type": "integer" },
              "new_project_title": { "type": "string" },
              "linked_project_id": { "type": "integer" },
              "reason": { "type": "string" }
            }
          },
          "repo": { "type": "string" },
          "seam": { "type": "string" },
          "estimated_context_pct": { "type": "integer" },
          "standalone_value": { "type": "string" },
          "prompt": { "type": "string" }
        }
      }
    },
    "edges": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["from_kind", "reason"],
        "properties": {
          "from_kind": { "type": "string", "enum": ["task", "question"] },
          "from_id": { "type": "integer" },
          "from_client_id": { "type": "string" },
          "to_id": { "type": "integer" },
          "to_client_id": { "type": "string" },
          "reason": { "type": "string" }
        }
      }
    },
    "titles": {
      "type": "object",
      "additionalProperties": { "type": "string" }
    }
  }
}`

// orchestratorTools are the built-in tools the orchestrator gets (claude --tools): enough to read
// the app's code when it sizes plans and places tasks, and nothing that changes it.
const orchestratorTools = "Read,Grep,Glob"

// orchestratorDisallowedMCPTools blocks every claudio MCP tool other than ask_question,
// so the orchestrator can ask the user when there are competing options without mutating
// tasks, publishing reviews or triggering another orchestrator pass.
const orchestratorDisallowedMCPTools = "mcp__claudio__record_answer,mcp__claudio__open_questions,mcp__claudio__complete_task,mcp__claudio__create_review,mcp__claudio__get_review,mcp__claudio__add_to_queue,mcp__claudio__add_loop_task,mcp__claudio__orchestrate_app,mcp__claudio__orchestrate_project"

// orchestratorToolsClaude is how the prompt names the orchestrator's tools under Claude;
// orchestratorToolsAgy replaces it under agy, whose read-only agent has only read_file.
const (
	orchestratorToolsClaude = "you have Read, Grep and Glob"
	orchestratorToolsAgy    = "you have read_file, which reads a file or lists a directory (there is no grep or glob tool)"
)

type Orchestrator struct {
	// AgentCmd is AgentCmdClauto (also when empty) or AgentCmdAgy. AgentCmdAgent runs on clauto:
	// the orchestrator stays on Claude until agy's grep-less orchestrator is compared with it.
	AgentCmd  string
	ClautoBin string
	ProxyBin  string           // claudio-proxy binary for --mcp-config; "claudio-proxy" when empty
	Model     string           // Claude model alias for clauto
	AgyBin    string           // agy binary; "agy" when empty
	AgyModel  string           // agy model id; DefaultAgyModel when empty
	Now       func() time.Time // the date the orchestrator puts in plan paths; time.Now when nil
	// Review reads the review of an approved document, for its text. The Runner sets it.
	Review func(ctx context.Context, id int64) (model.Review, error)
	// Task reads a task of any app that a follow-up names by number. The Runner sets it.
	Task func(ctx context.Context, id int64) (model.Task, error)
	// Apps lists the apps a misfiled draft can move to. The Runner sets it.
	Apps func() ([]string, error)
	// SaveImages downloads the images of the draft a pass places into a folder. The Runner sets it.
	SaveImages func(ctx context.Context, dir string, images []model.ReviewImage) []attachedImage
	// SavePassRuns saves the usage of a pass whose agent has ended, well or badly. The Runner sets it.
	SavePassRuns func(ctx context.Context, jobID int64, runs []model.TaskRun)
	// ClaudeConfigDirs and AgyDir are the Runner's, which sets them: where a pass's own usage is
	// read when the agent did not print it.
	ClaudeConfigDirs []string
	AgyDir           string
}

func (o *Orchestrator) Run(ctx context.Context, repoDir string, graph model.AppGraph, job model.OrchestrateJob) (model.SuggestionsRequest, error) {
	info, err := os.Stat(repoDir)
	if err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("app repo %q cannot be read: %w", repoDir, err)
	}
	if !info.IsDir() {
		return model.SuggestionsRequest{}, fmt.Errorf("app repo %q is not a directory: the orchestrator reads its code there", repoDir)
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	doc, err := o.readDocument(ctx, repoDir, job)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	var apps []string
	if o.Apps != nil {
		if apps, err = o.Apps(); err != nil { // the pass can do everything but move a draft
			log.Printf("orchestrate %s: list the apps: %v", job.App, err)
			apps = nil
		}
	}
	decides, waiting := followUpOf(graph, job)
	finished := o.finishedElsewhere(ctx, decides, graph, job)
	prompt, err := buildOrchestratorPrompt(graph, job, doc, now().Format("2006-01-02"), apps, finished)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	images, cleanup := o.draftImagesSection(ctx, repoDir, graph, job, decides)
	defer cleanup()
	prompt += images
	taskID, projectID := orchestratorQuestionContext(graph, job, decides)
	qEnv := orchestratorQuestionEnv(taskID, projectID)
	var out string
	var runs []model.TaskRun
	if o.AgentCmd == AgentCmdAgy {
		out, runs, err = o.runAgyOrchestrator(ctx, repoDir, strings.Replace(prompt, orchestratorToolsClaude, orchestratorToolsAgy, 1), qEnv)
	} else {
		out, runs, err = o.runClauto(ctx, repoDir, prompt, qEnv)
	}
	switch {
	case len(runs) == 0:
		log.Printf("orchestrate %s: the pass of job %d left no usage to save", job.App, job.ID)
	case o.SavePassRuns != nil:
		o.SavePassRuns(ctx, job.ID, runs) // before anything below can fail the pass
	}
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	req, err := ParseOrchestratorOutput(out, job.ID)
	if err != nil {
		return model.SuggestionsRequest{}, err
	}
	if err := CheckSuggestions(req, graph, apps); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("orchestrator output breaks the rules: %w", err)
	}
	if err := checkRevisionPass(req, decides); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("orchestrator output breaks the rules: %w", err)
	}
	req.WaitingTaskIDs = waiting
	for i, m := range req.MoveTasks {
		for _, n := range graph.Nodes {
			if n.Task != nil && n.Task.ID == m.TaskID {
				req.MoveTasks[i].Revision = n.Task.Revision
			}
		}
	}
	switch documentKind(job) {
	case model.DocumentKindPlan:
		if err := checkPlanPass(req, job); err != nil {
			return model.SuggestionsRequest{}, fmt.Errorf("orchestrator output breaks the rules: %w", err)
		}
	case model.DocumentKindSpec:
		if req.Project == nil {
			return model.SuggestionsRequest{}, fmt.Errorf("the job attached the spec %s but the orchestrator output names no project: a spec pass must set project {title, spec_path}", job.DocumentPath)
		}
	case model.DocumentKindOther: // creating nothing is fine: the document may need no follow-up
		if req.Project != nil {
			return model.SuggestionsRequest{}, errors.New("orchestrator output breaks the rules: the job attached a document that is not a spec but the output sets project, which is only for a spec")
		}
	}
	return req, nil
}

// orchestratorQuestionContext returns the task_id and/or project_id that questions asked
// during this orchestrator pass belong to (0 when unknown).
func orchestratorQuestionContext(graph model.AppGraph, job model.OrchestrateJob, decides *followUp) (taskID, projectID int64) {
	if job.ProjectID != 0 {
		projectID = job.ProjectID
	}
	if job.InfoTaskID != 0 {
		taskID = job.InfoTaskID
	}
	if decides != nil {
		if taskID == 0 && decides.info.ID != 0 {
			taskID = decides.info.ID
		}
		if projectID == 0 && len(decides.projects) == 1 {
			projectID = decides.projects[0]
		}
	}
	if taskID == 0 && projectID == 0 && job.ReviewID != nil {
		for _, n := range graph.Nodes {
			if n.Task != nil && n.Task.RevisionReviewID != nil && *n.Task.RevisionReviewID == *job.ReviewID {
				taskID = n.Task.ID
				if n.Task.ProjectID != nil {
					projectID = *n.Task.ProjectID
				}
				break
			}
		}
	}
	if taskID == 0 && projectID == 0 && !job.AttachesDocument() && (job.Summary == "" || job.Summary == model.PlaceTasksSummary) {
		if job.PlaceTaskID != 0 {
			taskID = job.PlaceTaskID
		} else if drafts := draftsToPlace(graph, job); len(drafts) > 0 {
			taskID = drafts[0].ID
		}
	}
	if taskID != 0 && projectID == 0 {
		for _, n := range graph.Nodes {
			if n.Task != nil && n.Task.ID == taskID && n.Task.ProjectID != nil {
				projectID = *n.Task.ProjectID
				break
			}
		}
	}
	return taskID, projectID
}

func orchestratorQuestionEnv(taskID, projectID int64) map[string]string {
	if taskID <= 0 && projectID <= 0 {
		return nil
	}
	env := make(map[string]string, 2)
	if taskID > 0 {
		env["CLAUDIO_TASK_ID"] = strconv.FormatInt(taskID, 10)
	}
	if projectID > 0 {
		env["CLAUDIO_PROJECT_ID"] = strconv.FormatInt(projectID, 10)
	}
	return env
}

// withExtraEnv returns os.Environ() with CLAUDIO_TASK_ID / CLAUDIO_PROJECT_ID replaced by extra.
func withExtraEnv(extra map[string]string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra))
	for _, kv := range base {
		if strings.HasPrefix(kv, "CLAUDIO_TASK_ID=") || strings.HasPrefix(kv, "CLAUDIO_PROJECT_ID=") {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

func (o *Orchestrator) mcpConfigJSON(extraEnv map[string]string) (string, error) {
	proxyBin := o.ProxyBin
	if proxyBin == "" {
		proxyBin = "claudio-proxy"
	}
	server := map[string]any{
		"command": proxyBin,
	}
	if len(extraEnv) > 0 {
		server["env"] = extraEnv
	}
	b, err := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"claudio": server,
		},
	})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// runClauto runs one orchestrator pass with clauto and returns its stdout.
func (o *Orchestrator) runClauto(ctx context.Context, repoDir, prompt string, extraEnv map[string]string) (string, []model.TaskRun, error) {
	bin := o.ClautoBin
	if bin == "" {
		bin = "clauto"
	}
	mdl := o.Model
	if mdl == "" {
		mdl = "sonnet"
	}
	mcpCfg, err := o.mcpConfigJSON(extraEnv)
	if err != nil {
		return "", nil, err
	}
	cmd := exec.CommandContext(ctx, bin,
		"--unattended", "-p",
		"--model", mdl,
		"--output-format", "json",
		"--json-schema", orchestratorJSONSchema,
		// --tools limits only built-in tools; --strict-mcp-config + --mcp-config loads only
		// claudio-proxy, and --disallowedTools leaves only mcp__claudio__ask_question callable.
		// Note: ask_question blocks until answered, bounded by runner.go's orchestrateTimeout (60m,
		// shorter than api.DefaultOrchestrateLease's 65m).
		"--strict-mcp-config",
		"--mcp-config", mcpCfg,
		"--disallowedTools", orchestratorDisallowedMCPTools,
		"--tools", orchestratorTools,
	)
	cmd.Dir = repoDir
	if len(extraEnv) > 0 {
		cmd.Env = withExtraEnv(extraEnv)
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	started := time.Now()
	err = cmd.Run()
	runs := o.claudePassRuns(stdout.String(), repoDir, prompt, mdl, started, time.Now())
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		// stderr alone is often just the account picker's banner (task #1025, #1027): claude -p
		// --output-format json still writes a JSON envelope with the real reason (e.g. "Prompt is
		// too long …") to stdout even when it exits non-zero, so pull that out too.
		if result := resultFromClaudeOutput(stdout.String()); result != "" {
			if detail != "" {
				detail += "; "
			}
			detail += result
		}
		return "", runs, fmt.Errorf("clauto -p failed: %v (stderr: %s)", err, detail)
	}
	return stdout.String(), runs, nil
}

// resultFromClaudeOutput pulls the "result" message out of claude -p --output-format json's
// envelope, when there is one. It is empty when stdout holds no such envelope, as for a signal
// kill or a bin that isn't claude.
func resultFromClaudeOutput(stdout string) string {
	idx := strings.IndexByte(stdout, '{')
	if idx < 0 {
		return ""
	}
	var env claudeEnvelope
	if err := json.Unmarshal([]byte(stdout[idx:]), &env); err != nil || env.Result == "" {
		return ""
	}
	return "result: " + env.Result
}

// documentKind says what the job's document is, a model.DocumentKind*, or "" when the job attaches
// none. The server says it for a review's job. Without that (orchestrate_app, or a server from
// before the field) a plan is known by its path, or by coming from a review and not being a spec,
// since that server queued review jobs only for specs and plans.
func documentKind(job model.OrchestrateJob) string {
	if job.DocumentKind != "" || !job.AttachesDocument() {
		return job.DocumentKind
	}
	doc := "/" + job.DocumentPath
	if strings.Contains(doc, "/docs/superpowers/plans/") ||
		(job.ReviewID != nil && !strings.Contains(doc, "/docs/superpowers/specs/")) {
		return model.DocumentKindPlan
	}
	return model.DocumentKindSpec
}

// readDocument returns the text of the job's document, or "" when it attaches none. A spec or a
// plan is read from the repo, where its tasks will read it. Any other document comes from its
// review: that is the text the user approved, with their edits, and it may have no file here
// (published as content, or committed only on a branch or in a worktree that is gone).
func (o *Orchestrator) readDocument(ctx context.Context, repoDir string, job model.OrchestrateJob) (string, error) {
	switch documentKind(job) {
	case "":
		return "", nil
	case model.DocumentKindOther:
		if job.ReviewID == nil || o.Review == nil {
			return "", errors.New("the job attaches an approved document but its review cannot be read")
		}
		r, err := o.Review(ctx, *job.ReviewID)
		if err != nil {
			return "", fmt.Errorf("read the approved document from review #%d: %w", *job.ReviewID, err)
		}
		text, err := reviewfile.EditedText(r)
		if err != nil {
			return "", err
		}
		if r.Path == "" && len(r.Images) > 0 { // published as content: its images have no files
			return text + "\n\n## Images of the Approved Document\nThe document's references are served at these addresses; a task that needs one downloads it from there.\n" +
				reviewfile.ImageList(r.Images), nil
		}
		return text, nil
	}
	docPath := job.DocumentPath
	if !filepath.IsAbs(docPath) && repoDir != "" {
		docPath = filepath.Join(repoDir, docPath)
	}
	b, err := os.ReadFile(docPath)
	if err != nil {
		return "", fmt.Errorf("read document %s: %w", docPath, err)
	}
	return string(b), nil
}

// checkPlanPass rejects a pass over approved plans that treats them as a spec: one that names a
// spec project or writes the plans again. A pass that creates nothing is fine: the plans may
// already have their tasks.
func checkPlanPass(req model.SuggestionsRequest, job model.OrchestrateJob) error {
	if req.Project != nil {
		return fmt.Errorf("the job attached the plan %s but the output sets project, which is only for a spec", job.DocumentPath)
	}
	for _, t := range req.NewTasks {
		if t.PlanPath != "" && (t.Kind == model.TaskKindPlan || t.Kind == model.TaskKindExecute) &&
			(t.PlanPath == job.DocumentPath || strings.Contains(job.Summary, t.PlanPath)) {
			return fmt.Errorf("task %q is kind %s for the approved plan %s, which is already written: want one task of kind task", t.ClientID, t.Kind, t.PlanPath)
		}
	}
	return nil
}

// buildOrchestratorPrompt writes the whole prompt of a pass. finished are the tasks of other apps
// that the follow-up the pass decides on names.
func buildOrchestratorPrompt(graph model.AppGraph, job model.OrchestrateJob, doc, today string, apps []string, finished []model.Task) (string, error) {
	decides, _ := followUpOf(graph, job)
	drafts := draftsToPlace(graph, job)
	var b strings.Builder
	b.WriteString(orchestratorSystemPrompt)
	b.WriteString("\n\n## Job\nApp: ")
	b.WriteString(job.App)
	b.WriteString("\nToday: ")
	b.WriteString(today)
	b.WriteString("\nOther apps: ")
	if others := slices.DeleteFunc(slices.Clone(apps), func(a string) bool { return a == job.App || apppicker.IsNewApp(a) }); len(others) > 0 {
		b.WriteString(strings.Join(others, ", "))
	} else {
		b.WriteString("none listed, so move no draft in this pass")
	}
	if job.Summary != "" && job.ProjectID == 0 {
		b.WriteString("\nTrigger summary: ")
		b.WriteString(job.Summary)
	}
	var heading string // of the attached document
	switch documentKind(job) {
	case model.DocumentKindPlan:
		heading = "Approved Plan (" + job.DocumentPath + ")"
		b.WriteString("\nThis job attaches an approved plan or plan index (below): create the tasks that implement it without asking for confirmation, except for plans that already have their task." + placeAfterDocument(drafts))
	case model.DocumentKindSpec:
		heading = "Approved Spec (" + job.DocumentPath + ")"
		b.WriteString("\nThis job attaches an approved spec (below): turn it into plans without asking for confirmation." + placeAfterDocument(drafts))
	case model.DocumentKindOther:
		source := fmt.Sprintf("review #%d", *job.ReviewID)
		if job.DocumentPath != "" {
			source += ", published from " + job.DocumentPath
		}
		heading = "Approved Document (" + source + ")"
		fmt.Fprintf(&b, "\nThis job attaches an approved document that is neither a spec nor a plan (below, the text of %s): decide what comes next, which may be nothing. The review id for get_review is %d.%s", source, *job.ReviewID, placeAfterDocument(drafts))
	default:
		if decides != nil || job.InfoTaskID != 0 || job.ProjectID != 0 {
			b.WriteString("\n" + decides.instruction(job))
			break
		}
		if len(drafts) == 0 {
			b.WriteString("\nNo spec is attached and no draft waits for a place: title untitled drafts.")
			break
		}
		b.WriteString("\nNo spec is attached: " + placeInstruction(drafts) + " Title untitled drafts.")
	}
	if projSec, err := projectContextSection(graph, job.ProjectID); err != nil {
		return "", err
	} else {
		b.WriteString(projSec)
	}
	gJSON, err := json.MarshalIndent(trimGraphForPrompt(graph, decides, job), "", "  ")
	if err != nil {
		return "", err
	}
	b.WriteString("\n\n## Current App Graph (JSON)\n```json\n")
	b.Write(gJSON)
	b.WriteString("\n```\n")

	section, err := finishedSection(finished)
	if err != nil {
		return "", err
	}
	b.WriteString(section)
	if heading != "" {
		b.WriteString("\n## " + heading + "\n" + doc + "\n")
	}
	if job.ProjectID != 0 && job.Summary != "" {
		b.WriteString("\n## User Request\n" + job.Summary + "\n")
	}
	return b.String(), nil
}

// orchestratorDoneTaskTextCap bounds how much of a done task's prompt and summary go into the
// graph JSON. A long-lived, self-hosting app accumulates hundreds of done tasks that the
// orchestrator never needs to re-read in full; past title, status and project it is only
// deciding where new drafts go, not redoing old ones. Without this cap, claudio's own app graph
// (640+ tasks, task #1025) grew past clauto's 1,000,000-token request limit and every pass
// failed outright.
const orchestratorDoneTaskTextCap = 500

// trimGraphForPrompt returns a copy of graph narrowed to what the orchestrator needs to place new
// work: every unfinished task and open question, the whole cluster of any project that has at
// least one unfinished task (task #1035), and — reached by walking edges backward from there —
// every node a kept task or question depends on, however old or finished. That backward walk is
// what keeps a follow-up's history visible without keeping the rest of the app's: the
// "Follow-up task" button records a follow-up as a real edge from the original task, done or not,
// into the new draft (see internal/mcpremote/followup.go's addFollowUpTask), so a draft's done
// parent, and that parent's own project, is always an edge away from an unfinished task and
// survives the narrowing. A finished project that nothing currently points at does not: the
// orchestrator no longer scans all-time history for plans or documents it might duplicate (task
// #1040 dropped that in favor of only the graphs a running or follow-up task actually touches).
//
// Every kept done task still has its prompt and summary capped (orchestratorDoneTaskTextCap): a
// long-lived, self-hosting app accumulates hundreds of done tasks, and the ones a long follow-up
// chain keeps visible can still be many (task #1025, #1027). The caller's graph is never mutated:
// CheckSuggestions and the move-task lookups after this pass still need the real tasks.
//
// When the pass decides on a follow-up, the follow-up's project and the tasks it names are kept with
// their full text, done ones included: what they found is what the pass decides from.
func trimGraphForPrompt(graph model.AppGraph, decides *followUp, job model.OrchestrateJob) model.AppGraph {
	keepTask := map[int64]bool{}
	keepQuestion := map[int64]bool{}
	tasksByProject := map[int64][]int64{}
	projectHasActiveTask := map[int64]bool{}

	for _, n := range graph.Nodes {
		switch {
		case n.Task != nil:
			t := n.Task
			if t.ProjectID != nil {
				tasksByProject[*t.ProjectID] = append(tasksByProject[*t.ProjectID], t.ID)
			}
			if slices.Contains(model.ActiveTaskStatuses, t.Status) {
				keepTask[t.ID] = true
				if t.ProjectID != nil {
					projectHasActiveTask[*t.ProjectID] = true
				}
			}
		case n.Question != nil:
			if n.Question.Status != model.StatusAnswered {
				keepQuestion[n.Question.ID] = true
			}
		}
	}

	// A project cluster with at least one unfinished task is kept whole: a done sibling still
	// carries context an unfinished one needs, such as a finished dependency.
	for projectID := range projectHasActiveTask {
		for _, id := range tasksByProject[projectID] {
			keepTask[id] = true
		}
	}

	// Walk edges backward until nothing new is reached: a prerequisite of a kept task or
	// question is kept too, however it finished, including a follow-up's done parent task.
	for changed := true; changed; {
		changed = false
		for _, e := range graph.Edges {
			toKept := (e.ToKind == model.DepKindTask && keepTask[e.ToID]) ||
				(e.ToKind == model.DepKindQuestion && keepQuestion[e.ToID])
			if !toKept {
				continue
			}
			switch e.FromKind {
			case model.DepKindTask:
				if !keepTask[e.FromID] {
					keepTask[e.FromID] = true
					changed = true
				}
			case model.DepKindQuestion:
				if !keepQuestion[e.FromID] {
					keepQuestion[e.FromID] = true
					changed = true
				}
			}
		}
	}

	fullText := map[int64]bool{}
	if decides != nil {
		for _, projectID := range decides.projects {
			for _, id := range tasksByProject[projectID] {
				keepTask[id], fullText[id] = true, true
			}
		}
		for _, id := range decides.named(job) {
			keepTask[id], fullText[id] = true, true
		}
	}

	trimmed := graph
	trimmed.Nodes = []model.GraphNode{}
	for _, n := range graph.Nodes {
		switch {
		case n.Task != nil:
			if !keepTask[n.Task.ID] {
				continue
			}
			if n.Task.Status == model.TaskStatusDone && !fullText[n.Task.ID] {
				t := *n.Task
				t.Prompt = truncateRunes(t.Prompt, orchestratorDoneTaskTextCap)
				t.Summary = truncateRunes(t.Summary, orchestratorDoneTaskTextCap)
				n.Task = &t
			}
		case n.Question != nil:
			if !keepQuestion[n.Question.ID] {
				continue
			}
		}
		trimmed.Nodes = append(trimmed.Nodes, n)
	}

	trimmed.Edges = []model.GraphEdge{}
	for _, e := range graph.Edges {
		fromKept := (e.FromKind == model.DepKindTask && keepTask[e.FromID]) ||
			(e.FromKind == model.DepKindQuestion && keepQuestion[e.FromID])
		toKept := (e.ToKind == model.DepKindTask && keepTask[e.ToID]) ||
			(e.ToKind == model.DepKindQuestion && keepQuestion[e.ToID])
		if fromKept && toKept {
			trimmed.Edges = append(trimmed.Edges, e)
		}
	}

	trimmed.Projects = []model.Project{}
	for _, p := range graph.Projects {
		keep := p.Status != model.ProjectStatusDone
		if !keep {
			for _, id := range tasksByProject[p.ID] {
				if keepTask[id] {
					keep = true
					break
				}
			}
		}
		if keep {
			trimmed.Projects = append(trimmed.Projects, p)
		}
	}

	return trimmed
}

// truncateRunes trims s and caps it at max characters, marking the cut.
func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "… [truncated]"
}

type orchestratorPayload struct {
	Summary       string                  `json:"summary"`
	Project       *model.SuggestedProject `json:"project,omitempty"`
	ReplaceTaskID *int64                  `json:"replace_task_id,omitempty"`
	NewTasks      []model.SuggestedTask   `json:"new_tasks"`
	Edges         []model.SuggestedEdge   `json:"edges"`
	Titles        map[string]string       `json:"titles,omitempty"`
	MoveTasks     []model.SuggestedMove   `json:"move_tasks,omitempty"`
	KeepApp       []int64                 `json:"keep_app_task_ids,omitempty"`
	Revision      *model.ProjectRevision  `json:"revision,omitempty"`
}

type claudeEnvelope struct {
	StructuredOutput json.RawMessage `json:"structured_output"`
	Result           string          `json:"result"`
}

// ParseOrchestratorOutput strips any leading stdout banner (e.g. cswap) before the first '{',
// unwraps Claude CLI's JSON envelope when present, and converts it into a SuggestionsRequest.
func ParseOrchestratorOutput(stdout string, jobID int64) (model.SuggestionsRequest, error) {
	idx := strings.IndexByte(stdout, '{')
	if idx < 0 {
		return model.SuggestionsRequest{}, fmt.Errorf("no JSON object found in orchestrator output: %q", strings.TrimSpace(stdout))
	}
	raw := []byte(stdout[idx:])

	var env claudeEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator JSON: %w", err)
	}
	payloadBytes := raw
	if len(env.StructuredOutput) > 0 && string(env.StructuredOutput) != "null" {
		payloadBytes = env.StructuredOutput
	} else if rIdx := strings.IndexByte(env.Result, '{'); rIdx >= 0 {
		payloadBytes = []byte(env.Result[rIdx:])
	}

	var p orchestratorPayload
	if err := json.Unmarshal(payloadBytes, &p); err != nil {
		return model.SuggestionsRequest{}, fmt.Errorf("decode orchestrator payload: %w", err)
	}
	req := model.SuggestionsRequest{
		JobID:         jobID,
		Project:       p.Project,
		ReplaceTaskID: p.ReplaceTaskID,
		NewTasks:      p.NewTasks,
		Edges:         p.Edges,

		MoveTasks:      p.MoveTasks,
		KeepAppTaskIDs: p.KeepApp,
		Revision:       p.Revision,
	}
	if len(p.Titles) > 0 {
		req.Titles = make(map[int64]string, len(p.Titles))
		for k, v := range p.Titles {
			if id, err := strconv.ParseInt(k, 10, 64); err == nil {
				req.Titles[id] = v
			}
		}
	}
	return req, nil
}

// isVerySimpleProject reports whether a new project's work is a single task of kind task or
// explainer, the only shape the prompt lets skip the deploy task (a research question, a docs-only
// change, an explanation). A task
// with a plan_path carries out a plan, which ships code; an explainer only explains it.
func isVerySimpleProject(work []model.SuggestedTask) bool {
	if len(work) != 1 {
		return false
	}
	switch work[0].Kind {
	case model.TaskKindExplainer:
		return true
	case "", model.TaskKindTask:
		return work[0].PlanPath == ""
	}
	return false
}

// CheckSuggestions rejects orchestrator output that breaks the prompt's hard rules, so a bad pass
// fails where the user can see it instead of wiring a broken graph. It checks what the runner
// can see: the output itself and the app graph the pass was given. It returns every problem at once.
// apps are the apps a draft may move to; without them every move is rejected.
// A rule added here must also be stated in orchestratorSystemPrompt, or the model walks into it.
func CheckSuggestions(req model.SuggestionsRequest, graph model.AppGraph, apps []string) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	tasks := map[int64]model.Task{}
	questions := map[int64]bool{}
	liveDeploys := map[int64]int{} // project id -> deploy tasks that are not cancelled
	for _, n := range graph.Nodes {
		if n.Question != nil {
			questions[n.Question.ID] = true
		}
		if n.Task == nil {
			continue
		}
		tasks[n.Task.ID] = *n.Task
		replaced := req.ReplaceTaskID != nil && *req.ReplaceTaskID == n.Task.ID // ApplySuggestions cancels it
		if n.Task.ProjectID != nil && n.Task.Kind == model.TaskKindDeploy && n.Task.Status != model.TaskStatusCancelled && !replaced {
			liveDeploys[*n.Task.ProjectID]++
		}
	}
	projects := map[int64]model.Project{}
	for _, p := range graph.Projects {
		projects[p.ID] = p
	}

	if id := req.ReplaceTaskID; id != nil {
		switch rt, ok := tasks[*id]; {
		case !ok:
			fail("replace_task_id %d is not a task in this app's graph", *id)
		case rt.Unplaced():
			// The user has it open. ApplySuggestions keeps it waiting; failing the pass here would
			// mark the app's other drafts as failed too.
		case rt.Status != model.TaskStatusDraft:
			fail("replace_task_id %d is %s: only a draft task can be replaced", *id, rt.Status)
		}
	}

	errs = append(errs, checkMoves(req, graph.App, tasks, apps)...)
	if req.Revision != nil {
		errs = append(errs, checkRevision(req, graph, tasks, questions)...)
	}

	byClientID := map[string]model.SuggestedTask{}
	for _, t := range req.NewTasks {
		if t.ClientID == "" {
			fail("a new task has an empty client_id")
			continue
		}
		if _, dup := byClientID[t.ClientID]; dup {
			fail("client_id %q is used by two tasks", t.ClientID)
		}
		byClientID[t.ClientID] = t
	}

	newDeploys := map[string]int{}                // project key -> deploy tasks in this output
	newWork := map[string][]model.SuggestedTask{} // project key -> tasks in this output that are not deploy tasks
	var newProjects []string                      // titles of the projects this output starts, in order
	links := map[string][]int64{}                 // title of a project this output starts -> the projects it is linked to
	for _, t := range req.NewTasks {
		errs = append(errs, checkTask(t, byClientID, projects, tasks, req.Edges)...)
		if t.Placement == nil {
			continue
		}
		key := projectKey(t.Placement)
		if l := t.Placement.LinkedProjectID; l != nil && t.Placement.ProjectID == nil {
			title := strings.TrimSpace(t.Placement.NewProjectTitle)
			if !slices.Contains(links[title], *l) {
				links[title] = append(links[title], *l)
			}
		}
		if t.Placement.ProjectID == nil && strings.TrimSpace(t.Placement.NewProjectTitle) != "" && !slices.Contains(newProjects, t.Placement.NewProjectTitle) {
			newProjects = append(newProjects, t.Placement.NewProjectTitle)
		}
		if t.Kind == model.TaskKindDeploy {
			newDeploys[key]++
		} else {
			newWork[key] = append(newWork[key], t)
		}
	}
	for _, title := range newProjects {
		n := newDeploys["new:"+title]
		if n == 0 && isVerySimpleProject(newWork["new:"+title]) && (req.Project == nil || req.Project.Title != title) {
			continue // a very simple project ships no code and needs no deploy task
		}
		if n != 1 {
			fail("new project %q has %d deploy tasks, want exactly 1", title, n)
		}
	}
	for _, title := range newProjects {
		if l := links[strings.TrimSpace(title)]; len(l) > 1 {
			fail("new project %q is linked to projects %d and %d: a new project follows up at most one finished project", title, l[0], l[1])
		}
	}
	for _, p := range graph.Projects {
		added := newDeploys[fmt.Sprintf("id:%d", p.ID)]
		if added > 0 && liveDeploys[p.ID]+added > 1 {
			fail("project %d (%s) would have %d deploy tasks, want exactly 1", p.ID, p.Title, liveDeploys[p.ID]+added)
		}
	}
	if req.Project != nil && !slices.Contains(newProjects, req.Project.Title) {
		fail("project %q is not started by any new task (placement independent with that new_project_title)", req.Project.Title)
	}
	named := slices.Clone(newProjects)
	if req.Project != nil && !slices.Contains(named, req.Project.Title) {
		named = append(named, req.Project.Title)
	}
	for _, title := range named {
		if why := projectNameProblem(title); why != "" {
			fail("new project %q %s: name it in two or three words, like \"Voice task sorting\"", title, why)
		}
	}

	for _, e := range req.Edges {
		errs = append(errs, checkEdge(e, byClientID, tasks, questions, req.ReplaceTaskID)...)
	}
	return errors.Join(errs...)
}

// checkMoves checks the drafts the pass moves to another app and the ones it keeps. The rules that
// need only the output and the app names are model.SuggestionsRequest.CheckMoves, which the server
// repeats.
func checkMoves(req model.SuggestionsRequest, app string, tasks map[int64]model.Task, apps []string) []error {
	errs := req.CheckMoves(app, apps)
	for _, m := range req.MoveTasks {
		switch t, ok := tasks[m.TaskID]; {
		case !ok:
			errs = append(errs, fmt.Errorf("move_tasks: task %d is not a task in this app's graph", m.TaskID))
		case !t.Unplaced(): // a held one passes: the server leaves it alone without failing the pass
			errs = append(errs, fmt.Errorf("move_tasks: task %d is not an unplaced draft", m.TaskID))
		case t.AppConfirmed:
			errs = append(errs, fmt.Errorf("move_tasks: task %d stays in %s: its app is settled", m.TaskID, app))
		}
	}
	for _, id := range req.KeepAppTaskIDs {
		if _, ok := tasks[id]; !ok {
			errs = append(errs, fmt.Errorf("keep_app_task_ids %d is not a task in this app's graph", id))
		}
	}
	return errs
}

// checkEdge checks one edge: each end names exactly one thing, a new task by client id or an
// existing task or question by id, and that thing exists, because ApplySuggestions creates the tasks
// before it wires the edges and a bad id then fails it half way.
func checkEdge(e model.SuggestedEdge, byClientID map[string]model.SuggestedTask, tasks map[int64]model.Task, questions map[int64]bool, replaceID *int64) []error {
	var errs []error
	name := fmt.Sprintf("edge %s -> %s", edgeEnd(e.FromID, e.FromClientID), edgeEnd(e.ToID, e.ToClientID))
	fail := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%s "+format, append([]any{name}, a...)...))
	}
	failf := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if strings.TrimSpace(e.Reason) == "" {
		fail("has no reason")
	}
	fromKindOK := e.FromKind == model.DepKindTask || e.FromKind == model.DepKindQuestion
	if !fromKindOK {
		fail("has unknown from_kind %q", e.FromKind)
	}
	for _, id := range []string{e.FromClientID, e.ToClientID} {
		if _, ok := byClientID[id]; id != "" && !ok {
			errs = append(errs, fmt.Errorf("%s: %q is not a new task (the edge would be dropped)", name, id))
		}
	}
	switch {
	case e.FromID == 0 && e.FromClientID == "":
		fail("has no source: set from_id or from_client_id")
	case e.FromID != 0 && e.FromClientID != "":
		fail("has both from_id and from_client_id")
	}
	switch {
	case e.ToID == 0 && e.ToClientID == "":
		fail("has no target: set to_id or to_client_id")
	case e.ToID != 0 && e.ToClientID != "":
		fail("has both to_id and to_client_id")
	}

	switch e.FromKind {
	case model.DepKindTask:
		if _, ok := tasks[e.FromID]; e.FromID != 0 && !ok {
			failf("edge from task %d: it is not a task in this app's graph", e.FromID)
		}
		if replaceID != nil && e.FromID == *replaceID {
			fail("names task %d, which replace_task_id cancels", e.FromID)
		}
	case model.DepKindQuestion:
		if e.FromClientID != "" {
			fail("starts at a question, and a question has no client id")
		}
		if e.FromID != 0 && !questions[e.FromID] {
			failf("edge from question %d: it is not a question in this app's graph", e.FromID)
		}
	}
	if e.ToID != 0 {
		to, ok := tasks[e.ToID]
		switch {
		case !ok:
			failf("edge into task %d: it is not a task in this app's graph", e.ToID)
		case to.Status != model.TaskStatusDraft && to.Status != model.TaskStatusQueued:
			failf("edge into task %d, which is %s: only draft or queued tasks can gain a dependency", e.ToID, to.Status)
		}
		if replaceID != nil && e.ToID == *replaceID {
			fail("names task %d, which replace_task_id cancels", e.ToID)
		}
	}
	return errs
}

// checkTask checks one new task's kind, plan fields and placement.
func checkTask(t model.SuggestedTask, byClientID map[string]model.SuggestedTask, projects map[int64]model.Project, tasks map[int64]model.Task, edges []model.SuggestedEdge) []error {
	var errs []error
	fail := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("task %q: "+format, append([]any{t.ClientID}, a...)...))
	}

	switch t.Kind {
	case "", model.TaskKindTask, model.TaskKindDeploy, model.TaskKindExplainer:
	case model.TaskKindPlan:
		if t.PlanPath == "" {
			fail("a plan task needs a plan_path")
		}
	case model.TaskKindExecute:
		plan, ok := byClientID[t.PlanClientID]
		switch {
		case !ok:
			fail("plan_client_id %q is not a new task", t.PlanClientID)
		case plan.Kind != model.TaskKindPlan:
			fail("plan_client_id %q is a %q task, not a plan task", t.PlanClientID, plan.Kind)
		case plan.PlanPath != t.PlanPath:
			fail("plan_path %q is not its plan task's %q", t.PlanPath, plan.PlanPath)
		case !slices.ContainsFunc(edges, func(e model.SuggestedEdge) bool {
			return e.FromKind == model.DepKindTask && e.FromClientID == t.PlanClientID && e.ToClientID == t.ClientID
		}):
			fail("no edge from its plan task %q", t.PlanClientID)
		}
	default:
		fail("unknown kind %q", t.Kind)
	}

	p := t.Placement
	if p == nil {
		fail("no placement")
		return errs
	}
	if strings.TrimSpace(p.Reason) == "" {
		fail("placement has no reason")
	}
	joins := p.ProjectID != nil && strings.TrimSpace(p.NewProjectTitle) == "" && p.LinkedProjectID == nil
	starts := p.ProjectID == nil && strings.TrimSpace(p.NewProjectTitle) != ""
	switch p.Mode {
	case model.PlacementIndependent:
		if !starts || p.LinkedProjectID != nil {
			fail("independent needs new_project_title and nothing else")
		}
	case model.PlacementDependency:
		if !joins {
			fail("dependency needs project_id and nothing else")
		}
	case model.PlacementFollowUp:
		if !joins && !(starts && p.LinkedProjectID != nil) {
			fail("follow_up needs project_id, or new_project_title with linked_project_id")
		}
	default:
		fail("unknown placement mode %q", p.Mode)
	}
	if p.ProjectID != nil {
		switch pr, ok := projects[*p.ProjectID]; {
		case !ok:
			fail("project %d is not one of this app's projects", *p.ProjectID)
		case pr.Status == model.ProjectStatusDone:
			fail("project %d is done: start a new project linked to it instead", *p.ProjectID)
		case projectClosed(pr, tasks):
			fail("project %d can no longer change: start a new project linked to it instead", *p.ProjectID)
		}
	}
	if p.LinkedProjectID != nil {
		switch pr, ok := projects[*p.LinkedProjectID]; {
		case !ok:
			fail("linked project %d is not one of this app's projects", *p.LinkedProjectID)
		case !projectClosed(pr, tasks):
			fail("linked project %d is %s, not done: join it with project_id instead", *p.LinkedProjectID, pr.Status)
		}
	}
	return errs
}

// Project names are shown on every task of the project, so they must be short. Four words are
// tolerated so that a slightly long name does not fail a whole pass.
const (
	maxProjectNameWords = 4
	maxProjectNameChars = 40
)

// projectNameProblem says why a new project's title is too long to be its name, or "".
func projectNameProblem(title string) string {
	title = strings.TrimSpace(title)
	if n := len(strings.Fields(title)); n > maxProjectNameWords {
		return fmt.Sprintf("has %d words, more than %d", n, maxProjectNameWords)
	}
	if n := len([]rune(title)); n > maxProjectNameChars {
		return fmt.Sprintf("has %d characters, more than %d", n, maxProjectNameChars)
	}
	return ""
}

// projectKey names the project a placement puts its task in: an existing one by id, a new one by title.
func projectKey(p *model.Placement) string {
	if p.ProjectID != nil {
		return fmt.Sprintf("id:%d", *p.ProjectID)
	}
	return "new:" + p.NewProjectTitle
}

func edgeEnd(id int64, clientID string) string {
	if clientID != "" {
		return clientID
	}
	return fmt.Sprintf("#%d", id)
}
