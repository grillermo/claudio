# Dictation audit: which text fields have a mic

Date: 2026-12-22. Scope: every `TextField`, `TextEditor`, `SecureField` and `.searchable` in
`ios/Sources` (ClaudioCore has no views). The mic is `MicButton`, added with
`.dictation($binding)` (`ios/Sources/Claudio/MicButton.swift`).

## Audit

| Screen | Field | Mic before | Mic now | Mic makes sense? |
|---|---|---|---|---|
| Task details (`TaskDetailsView.swift:192`) | Title | yes | yes | yes |
| Task details (`TaskDetailsView.swift:195`) | Prompt | yes | yes | yes |
| Task details, Complete Task (`TaskDetailsView.swift:277`) | Summary (optional) | yes | yes | yes |
| Question detail (`QuestionDetailView.swift:69`) | Note (optional) on a choice | yes | yes | yes |
| Question detail (`QuestionDetailView.swift:74`) | Free text answer | yes | yes | yes |
| **Fix this problem** (`FixProblemSheet.swift:40`) | Instructions | **no** | **yes (fixed)** | yes: free text, same as Prompt |
| New Task (`VoiceTaskSheet.swift:147`) | Task text | own voice flow | unchanged | exempt: the sheet records itself |
| New Task and Task details, app dropdown (`AppDropdown.swift`) | Filter apps | no | no | no: a few letters to narrow a list |
| New Task, "Which app?" (`VoiceTaskSheet.swift:463`) | Filter apps | no | no | no: same |
| Completed tab (`InboxView.swift:310`) | `.searchable` "Search completed tasks" | no | no | no: system search bar, keyboard dictation is there; a mic in the nav drawer would need a custom bar |
| Settings, Server (`SettingsView.swift:15`) | Server URL | no | no | no: URL |
| Settings, mema (`SettingsView.swift:92`) | mema URL | no | no | no: URL |
| Settings, mema (`SettingsView.swift:98`) | Token (`SecureField`) | no | no | no: secret |
| Settings, models (`SettingsView.swift:204`) | Default model name (shown when the server lists no models) | no | no | no: identifier |
| Settings, Explainer Profile (`ExplainerProfileSection.swift`) | Profile | n/a (new) | yes | yes: free text |
| Settings, agents (`SettingsView.swift:315`) | Max agents (`Stepper`, not a text field) | n/a | n/a | no: number |

The only gap was the Fix this problem instructions field; it now has `.dictation($instructions)`,
placed before `.disabled(creating)` so the mic is disabled with the field while the fix task
is being created.

## The guard now in place

`scripts/check-dictation`, run by `.claudio/check` (with its self-test
`scripts/check-dictation-test`), scans `ios/Sources` for `TextField(` / `TextEditor(` and fails
unless the field's modifier chain contains `.dictation(` or the field is listed in
`ios/dictation-allowlist.txt` with a reason. A stale allowlist entry (one that matches no
mic-less field) fails too, so the list stays exact. `SecureField` and `.searchable` are not
checked. The rule is also written in `ios/README.md`.

What it costs: a heuristic over source text (a field whose chain is built in a helper, or a
custom wrapper that hides `TextField`, is not followed). It runs on Linux with only bash, find
and awk, so it works in the runner without the iOS toolchain.

## Options to prevent regressions

1. **Grep check with an allowlist (implemented).** Cheapest, catches the exact mistake that
   happened (a new raw `TextField` with no mic), and the allowlist documents every exemption.
   Trade-off: textual, so it can be fooled by unusual formatting, and it says "you forgot"
   after the fact instead of making the right thing the default.

2. **Shared `DictationTextField` / `DictationTextEditor` wrappers.** One view takes a title, a
   binding and `axis`, and always shows the mic; an opt-out init (`dictation: false`) or a
   separate `PlainTextField` is used for URLs and filters. Then tighten the check to "no raw
   `TextField(` outside `DictationTextField.swift` and the allowlist". Trade-off: touches every
   field (about 6 call sites today), and modifiers such as `.focused`, `.lineLimit` and
   `.onKeyPress` must still reach the inner field, which means passing them through or
   keeping the wrapper thin (`DictationTextField(...) { field in field.lineLimit(3...10) }`).

3. **Mic by default through a custom `TextFieldStyle`.** Set `.textFieldStyle(.dictation)` once
   at the root so every field gets a mic. Trade-off: `TextFieldStyle` has no public way to
   read the field's binding (`_body(configuration:)` hides it), so the style cannot write
   dictated text back; it would need a binding stashed in the environment per field, which
   brings back the per-field step it was meant to remove. Not recommended.

4. **Documented rule only (`ios/README.md`).** Free, and now in place alongside option 1, but
   on its own it is what already failed: the Fix this problem field was added without a mic.

**Recommendation:** keep option 1 (it is cheap and already guarding main) and move to option 2
the next time a text field is added or restyled, so a mic becomes the default rather than a
check. Skip option 3.

## Unit tests

There is no new testable logic for ClaudioCore: the fix is one SwiftUI modifier, and the guard
is a shell script with its own fixture test (`scripts/check-dictation-test`), not Swift.
