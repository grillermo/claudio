import Foundation
import Testing
import ClaudioCore

@Suite struct LoopFormTests {
    @Test func extractsUniquePlaceholdersInFirstAppearanceOrder() {
        #expect(LoopPlaceholders.extract(from: "Investigate {{issue_id}} in {{repo}} ({{issue_id}})").elementsEqual(["issue_id", "repo"]))
        #expect(LoopPlaceholders.extract(from: "No placeholders here").isEmpty)
        #expect(LoopPlaceholders.extract(from: "Ignore {{123bad}} and {{ spaced }} keep {{ok_1}}") == ["ok_1"])
    }

    @Test func slugPreviewMatchesServerSlugify() {
        #expect(LoopPlaceholders.slugPreview(from: "Sentry investigations") == "sentry-investigations")
        #expect(LoopPlaceholders.slugPreview(from: "  My---Loop!! 2027  ") == "my-loop-2027")
        #expect(LoopPlaceholders.slugPreview(from: "!!!") == "")
    }

    @Test func validatesEditFormFieldsForScheduleAndEventLoops() {
        var empty = LoopFormState()
        let emptyErrors = LoopFormValidation.validate(empty, isNew: true)
        #expect(emptyErrors.contains(.emptyName))
        #expect(emptyErrors.contains(.emptyApp))
        #expect(emptyErrors.contains(.emptyPrompt))

        // Reserved slug "tasks" or punctuation-only name rejected on create.
        empty.name = "Tasks"
        empty.app = "server"
        empty.prompt = "Check apps"
        #expect(LoopFormValidation.validate(empty, isNew: true) == [.invalidSlug])
        // Editing an existing loop does not change slug, so name "Tasks" is allowed if server already gave it a slug.
        #expect(LoopFormValidation.validate(empty, isNew: false).isEmpty)

        // Weekly requires at least one weekday.
        var weekly = LoopFormState(name: "Weekly", trigger: .schedule, scheduleKind: .weekly, hour: 9, minute: 0, weekdays: [], app: "server", prompt: "Run")
        #expect(LoopFormValidation.validate(weekly, isNew: true) == [.emptyWeekdays])
        weekly.weekdays = [1, 4]
        #expect(LoopFormValidation.validate(weekly, isNew: true).isEmpty)

        // Monthly requires day 1...31.
        var monthly = LoopFormState(name: "Monthly", trigger: .schedule, scheduleKind: .monthly, hour: 9, minute: 0, dayOfMonth: 0, app: "server", prompt: "Run")
        #expect(LoopFormValidation.validate(monthly, isNew: true) == [.invalidDayOfMonth])
        monthly.dayOfMonth = 31
        #expect(LoopFormValidation.validate(monthly, isNew: true).isEmpty)

        // Invalid model identifier rejected; valid alias or full id accepted.
        var badModel = LoopFormState(name: "App updates", trigger: .schedule, scheduleKind: .daily, hour: 9, minute: 0, app: "server", prompt: "Run", model: "Claude Sonnet", taskModel: "bad model")
        #expect(LoopFormValidation.validate(badModel, isNew: true) == [.invalidModel, .invalidTaskModel])
        badModel.model = "claude-sonnet-4-6[1m]"
        badModel.taskModel = "sonnet"
        #expect(LoopFormValidation.validate(badModel, isNew: true).isEmpty)

        // Event loop does not fail on empty weekly days.
        let event = LoopFormState(name: "Sentry", trigger: .event, scheduleKind: .weekly, weekdays: [], app: "daisolar-chat", prompt: "Investigate {{issue_id}}")
        #expect(LoopFormValidation.validate(event, isNew: true).isEmpty)
    }

    @Test func formBuildsCreateAndUpdateRequestsCorrectly() {
        let form = LoopFormState(
            name: "  App updates  ",
            trigger: .schedule,
            scheduleKind: .weekly,
            hour: 9,
            minute: 30,
            weekdays: [4, 1],
            app: " server ",
            prompt: " Check apps ",
            model: " sonnet ",
            taskModel: ""
        )
        let create = form.createRequest()
        #expect(create.name == "App updates")
        #expect(create.trigger == .schedule)
        #expect(create.schedule == LoopSchedule(kind: .weekly, hour: 9, minute: 30, weekdays: [1, 4]))
        #expect(create.app == "server")
        #expect(create.prompt == "Check apps")
        #expect(create.model == "sonnet")
        #expect(create.taskModel == nil)

        // Switching to event omits schedule and sends empty string when clearing model.
        var eventForm = form
        eventForm.trigger = .event
        eventForm.model = ""
        let update = eventForm.updateRequest()
        #expect(update.enabled == nil)
        #expect(update.trigger == .event)
        #expect(update.schedule == nil)
        #expect(update.model == "")
        #expect(update.taskModel == "")
    }

    @Test func runNowValidationRejectsMissingMultilineAndOverlongValues() {
        let prompt = "Investigate {{issue_id}} in {{env}}"
        #expect(RunNowForm.validate(prompt: prompt, values: ["issue_id": "7922990008", "env": "prod"]).isEmpty)

        let missing = RunNowForm.validate(prompt: prompt, values: ["issue_id": "  ", "env": "prod"])
        #expect(missing["issue_id"] != nil)
        #expect(missing["env"] == nil)

        let multiline = RunNowForm.validate(prompt: prompt, values: ["issue_id": "123\n456", "env": "prod"])
        #expect(multiline["issue_id"] != nil)

        let tooLong = RunNowForm.validate(prompt: prompt, values: [
            "issue_id": String(repeating: "a", count: LoopPlaceholders.maxVarLength + 1),
            "env": "prod",
        ])
        #expect(tooLong["issue_id"] != nil)

        // Single placeholder automatically populates subject when subject is empty.
        let singleReq = RunNowForm.makeRequest(placeholders: ["issue_id"], values: ["issue_id": " 7922990008 "])
        #expect(singleReq.vars == ["issue_id": "7922990008"])
        #expect(singleReq.subject == "7922990008")

        // Multiple placeholders leave subject nil unless explicitly provided.
        let multiReq = RunNowForm.makeRequest(placeholders: ["issue_id", "env"], values: ["issue_id": "1", "env": "prod"])
        #expect(multiReq.subject == nil)
    }

    // MARK: - Parity with the Go server's rules

    @Test func modelNameIsCappedAt128CharactersLikeTheServer() {
        #expect(LoopPlaceholders.isValidModelName(String(repeating: "a", count: 128)))
        #expect(!LoopPlaceholders.isValidModelName(String(repeating: "a", count: 129)))
    }

    @Test(arguments: ["new-app", "New App", " NEW-APP "])
    func newAppEntryIsNotAValidLoopApp(app: String) {
        let form = LoopFormState(name: "Loop", app: app, prompt: "Run")
        #expect(LoopFormValidation.validate(form, isNew: true) == [.emptyApp])
    }

    @Test func slugPreviewLowercasesDottedCapitalILikeGo() {
        #expect(LoopPlaceholders.slugPreview(from: "\u{130}stanbul") == "istanbul")
    }

    @Test(arguments: ["a\r\nb", "a\tb", "a\u{0}b", "a\u{85}b", "a\u{2028}b", "a\u{2029}b"])
    func runNowRejectsControlCharactersAndLineSeparators(value: String) {
        let errors = RunNowForm.validate(prompt: "{{v}}", values: ["v": value])
        #expect(errors["v"] == "Must be a single line, without control characters.")
    }

    @Test func runNowChecksTheTrimmedValueThatIsSent() {
        let padded = " " + String(repeating: "a", count: LoopPlaceholders.maxVarLength) + "\n"
        #expect(RunNowForm.validate(prompt: "{{v}}", values: ["v": padded]).isEmpty)
    }

    @Test func runNowAsksForPlaceholdersOnlyOnEventLoops() {
        var loop = ClaudioLoop(id: 1, slug: "l", name: "L", trigger: .event, app: "server",
                               prompt: "Fix {{id}}", placeholders: ["id"])
        #expect(RunNowForm.placeholders(for: loop) == ["id"])
        loop.trigger = .schedule
        #expect(RunNowForm.placeholders(for: loop).isEmpty)
    }

    @Test func selectableAppsLeaveOutNewApp() {
        #expect(LoopFormValidation.selectableApps(["server", "New App", "new-app", "web"]) == ["server", "web"])
    }

    // MARK: - Prompt-only editor

    @Test func promptEditValidatesBlankAndRespectsSavingAndDictating() {
        var state = LoopPromptEditState(prompt: "Check apps")
        #expect(state.isValid)
        #expect(!state.hasChanges)
        #expect(state.canSave(isSaving: false, isDictating: false))
        #expect(!state.canSave(isSaving: true, isDictating: false))
        #expect(!state.canSave(isSaving: false, isDictating: true))

        state.prompt = "   \n\t  "
        #expect(!state.isValid)
        #expect(state.hasChanges)
        #expect(!state.canSave(isSaving: false, isDictating: false))
    }

    @Test func promptEditSendsOnlyTrimmedPromptInUpdateRequest() throws {
        let loop = ClaudioLoop(
            id: 1,
            slug: "app-updates",
            name: "App updates",
            enabled: true,
            trigger: .schedule,
            schedule: LoopSchedule(kind: .daily, hour: 9, minute: 0),
            app: "server",
            prompt: "Old prompt",
            model: "sonnet",
            taskModel: "opus"
        )
        var state = LoopPromptEditState(loop: loop)
        state.prompt = "  \nCheck Node and Caddy.\n  "

        let request = state.updateRequest()
        #expect(request == UpdateLoopRequest(prompt: "Check Node and Caddy."))
        #expect(request.name == nil)
        #expect(request.enabled == nil)
        #expect(request.trigger == nil)
        #expect(request.schedule == nil)
        #expect(request.app == nil)
        #expect(request.model == nil)
        #expect(request.taskModel == nil)

        // Encoded JSON contains only the "prompt" key so concurrent edits to other fields are safe.
        let data = try JSONEncoder().encode(request)
        let json = try JSONSerialization.jsonObject(with: data) as? [String: Any]
        #expect(json?.keys.sorted() == ["prompt"])
        #expect(json?["prompt"] as? String == "Check Node and Caddy.")
    }
}
