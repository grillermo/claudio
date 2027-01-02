import Foundation

/// Placeholder extraction, slug preview, and variable validation matching `internal/model/loops.go`.
public enum LoopPlaceholders {
    /// Maximum length in Unicode scalars (Go runes, `MaxLoopVarLength = 200`).
    public static let maxVarLength = 200

    private static let placeholderRegex = try! NSRegularExpression(pattern: #"\{\{([a-zA-Z_][a-zA-Z0-9_]*)\}\}"#)
    private static let nonSlugRegex = try! NSRegularExpression(pattern: #"[^a-z0-9]+"#)
    private static let slugRegex = try! NSRegularExpression(pattern: #"^[a-z0-9]+(?:-[a-z0-9]+)*$"#)
    private static let modelRegex = try! NSRegularExpression(pattern: #"^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,127}$"#)

    /// Unique `{{name}}` placeholders in `prompt`, in order of first appearance.
    public static func extract(from prompt: String) -> [String] {
        let ns = prompt as NSString
        let matches = placeholderRegex.matches(in: prompt, range: NSRange(location: 0, length: ns.length))
        var seen: Set<String> = []
        var out: [String] = []
        for match in matches where match.numberOfRanges > 1 {
            let name = ns.substring(with: match.range(at: 1))
            if seen.insert(name).inserted {
                out.append(name)
            }
        }
        return out
    }

    /// Preview of the immutable slug the server generates from `name` at creation.
    public static func slugPreview(from name: String) -> String {
        // Go lowercases U+0130 to a plain "i"; Swift would add a combining dot, which splits the slug.
        let lower = name.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "\u{130}", with: "i")
            .lowercased()
        let ns = lower as NSString
        let replaced = nonSlugRegex.stringByReplacingMatches(
            in: lower,
            range: NSRange(location: 0, length: ns.length),
            withTemplate: "-"
        )
        return replaced.trimmingCharacters(in: CharacterSet(charactersIn: "-"))
    }

    public static func isValidSlug(_ slug: String) -> Bool {
        guard slug != "tasks", !slug.isEmpty else { return false }
        let ns = slug as NSString
        return slugRegex.firstMatch(in: slug, range: NSRange(location: 0, length: ns.length)) != nil
    }

    public static func isValidModelName(_ model: String) -> Bool {
        let trimmed = model.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return true }
        let ns = trimmed as NSString
        return modelRegex.firstMatch(in: trimmed, range: NSRange(location: 0, length: ns.length)) != nil
    }
}

/// Editable state for creating or editing a `ClaudioLoop`.
public struct LoopFormState: Equatable, Sendable {
    public var name: String
    public var enabled: Bool
    public var trigger: LoopTrigger
    public var scheduleKind: LoopScheduleKind
    public var hour: Int
    public var minute: Int
    /// Selected weekdays (0 = Sunday ... 6 = Saturday) for `.weekly`.
    public var weekdays: Set<Int>
    /// Day of month (1 ... 31) for `.monthly`.
    public var dayOfMonth: Int
    public var app: String
    public var prompt: String
    public var model: String
    public var taskModel: String

    public init(
        name: String = "",
        enabled: Bool = true,
        trigger: LoopTrigger = .schedule,
        scheduleKind: LoopScheduleKind = .daily,
        hour: Int = 9,
        minute: Int = 0,
        weekdays: Set<Int> = [1],
        dayOfMonth: Int = 1,
        app: String = "",
        prompt: String = "",
        model: String = "",
        taskModel: String = ""
    ) {
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.scheduleKind = scheduleKind
        self.hour = hour
        self.minute = minute
        self.weekdays = weekdays
        self.dayOfMonth = dayOfMonth
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }

    public init(loop: ClaudioLoop) {
        self.name = loop.name
        self.enabled = loop.enabled
        self.trigger = loop.trigger
        self.scheduleKind = loop.schedule?.kind ?? .daily
        self.hour = loop.schedule?.hour ?? 9
        self.minute = loop.schedule?.minute ?? 0
        let days = Set(loop.schedule?.weekdays ?? [])
        self.weekdays = days.isEmpty ? [1] : days
        self.dayOfMonth = loop.schedule?.day ?? 1
        self.app = loop.app
        self.prompt = loop.prompt
        self.model = loop.model
        self.taskModel = loop.taskModel
    }

    public var placeholders: [String] {
        LoopPlaceholders.extract(from: prompt)
    }

    public var slugPreview: String {
        LoopPlaceholders.slugPreview(from: name)
    }

    public var builtSchedule: LoopSchedule? {
        guard trigger == .schedule else { return nil }
        switch scheduleKind {
        case .daily:
            return LoopSchedule(kind: .daily, hour: hour, minute: minute)
        case .weekly:
            return LoopSchedule(kind: .weekly, hour: hour, minute: minute, weekdays: weekdays.sorted())
        case .monthly:
            return LoopSchedule(kind: .monthly, hour: hour, minute: minute, day: dayOfMonth)
        }
    }

    public func createRequest() -> CreateLoopRequest {
        let trimmedModel = model.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedTaskModel = taskModel.trimmingCharacters(in: .whitespacesAndNewlines)
        return CreateLoopRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            enabled: enabled,
            trigger: trigger,
            schedule: builtSchedule,
            app: app.trimmingCharacters(in: .whitespacesAndNewlines),
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            model: trimmedModel.isEmpty ? nil : trimmedModel,
            taskModel: trimmedTaskModel.isEmpty ? nil : trimmedTaskModel
        )
    }

    /// The edit form has no on/off switch, so `enabled` is left out: saving must not turn back
    /// on a loop that was paused elsewhere while the form was open.
    public func updateRequest() -> UpdateLoopRequest {
        UpdateLoopRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            trigger: trigger,
            schedule: builtSchedule,
            app: app.trimmingCharacters(in: .whitespacesAndNewlines),
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            model: model.trimmingCharacters(in: .whitespacesAndNewlines),
            taskModel: taskModel.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }
}

/// Editable state for the focused prompt-only editor opened from a loop's detail screen.
public struct LoopPromptEditState: Equatable, Sendable {
    public let initialPrompt: String
    public var prompt: String

    public init(prompt: String) {
        self.initialPrompt = prompt
        self.prompt = prompt
    }

    public init(loop: ClaudioLoop) {
        self.init(prompt: loop.prompt)
    }

    /// Trimmed prompt matching `LoopFormState.updateRequest()`.
    public var trimmedPrompt: String {
        prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// False when the prompt is empty or whitespace-only.
    public var isValid: Bool {
        !trimmedPrompt.isEmpty
    }

    public var hasChanges: Bool {
        prompt != initialPrompt
    }

    /// Whether Save should be enabled given current save and dictation state.
    public func canSave(isSaving: Bool, isDictating: Bool) -> Bool {
        !isSaving && !isDictating && isValid
    }

    /// Builds a prompt-only `UpdateLoopRequest` with the same trimming as `LoopFormState`.
    /// Every other field stays `nil` so only `prompt` is sent.
    public func updateRequest() -> UpdateLoopRequest {
        UpdateLoopRequest(prompt: trimmedPrompt)
    }
}

public enum LoopFormError: Equatable, Hashable, Sendable, LocalizedError {
    case emptyName
    case invalidSlug
    case emptyApp
    case emptyPrompt
    case invalidTime
    case emptyWeekdays
    case invalidDayOfMonth
    case invalidModel
    case invalidTaskModel

    public var errorDescription: String? {
        switch self {
        case .emptyName: "Enter a name for the loop."
        case .invalidSlug: "Use letters or numbers in the name (\"tasks\" is reserved)."
        case .emptyApp: "Choose an app for the loop to run in."
        case .emptyPrompt: "Enter an action prompt."
        case .invalidTime: "Choose a valid time of day."
        case .emptyWeekdays: "Choose at least one day of the week."
        case .invalidDayOfMonth: "Day of month must be between 1 and 31."
        case .invalidModel: "Model name may only contain letters, numbers, dots, dashes, underscores, or brackets (128 at most)."
        case .invalidTaskModel: "Model of created tasks may only contain letters, numbers, dots, dashes, underscores, or brackets (128 at most)."
        }
    }
}

public enum LoopFormValidation {
    /// The app folders a loop can run in: all but the New App entry, which the server refuses
    /// under both of its names (`apppicker.IsNewApp`).
    public static func selectableApps(_ apps: [String]) -> [String] {
        apps.filter { !isNewApp($0) }
    }

    private static func isNewApp(_ app: String) -> Bool {
        ["new app", "new-app"].contains(app.lowercased())
    }

    public static func validate(_ form: LoopFormState, isNew: Bool) -> [LoopFormError] {
        var errors: [LoopFormError] = []
        let trimmedName = form.name.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedName.isEmpty {
            errors.append(.emptyName)
        } else if isNew && !LoopPlaceholders.isValidSlug(form.slugPreview) {
            errors.append(.invalidSlug)
        }
        let app = form.app.trimmingCharacters(in: .whitespacesAndNewlines)
        if app.isEmpty || isNewApp(app) {
            errors.append(.emptyApp)
        }
        if form.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            errors.append(.emptyPrompt)
        }
        if form.trigger == .schedule {
            if !(0...23).contains(form.hour) || !(0...59).contains(form.minute) {
                errors.append(.invalidTime)
            }
            if form.scheduleKind == .weekly {
                let validDays = form.weekdays.filter { (0...6).contains($0) }
                if validDays.isEmpty || validDays.count != form.weekdays.count {
                    errors.append(.emptyWeekdays)
                }
            }
            if form.scheduleKind == .monthly && !(1...31).contains(form.dayOfMonth) {
                errors.append(.invalidDayOfMonth)
            }
        }
        if !LoopPlaceholders.isValidModelName(form.model) {
            errors.append(.invalidModel)
        }
        if !LoopPlaceholders.isValidModelName(form.taskModel) {
            errors.append(.invalidTaskModel)
        }
        return errors
    }
}

/// Validation and request construction for the **Run now** placeholder sheet.
public enum RunNowForm {
    /// The values to ask for before running `loop`. The server requires and substitutes
    /// placeholders only on event loops; a schedule loop's prompt is used as written.
    public static func placeholders(for loop: ClaudioLoop) -> [String] {
        loop.trigger == .event ? LoopPlaceholders.extract(from: loop.prompt) : []
    }

    /// Returns per-placeholder validation error messages (empty when all values are valid).
    public static func validate(prompt: String, values: [String: String]) -> [String: String] {
        let placeholders = LoopPlaceholders.extract(from: prompt)
        var errors: [String: String] = [:]
        for name in placeholders {
            // Checked as `makeRequest` sends it. Scalars, because "\r\n" is a single Character.
            let value = (values[name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if value.unicodeScalars.contains(where: isLineBreakOrControl) {
                errors[name] = "Must be a single line, without control characters."
            } else if value.unicodeScalars.count > LoopPlaceholders.maxVarLength {
                errors[name] = "At most \(LoopPlaceholders.maxVarLength) characters."
            } else if value.isEmpty {
                errors[name] = "Required."
            }
        }
        return errors
    }

    /// Go's `unicode.IsControl` (category Cc) plus the line and paragraph separators.
    private static func isLineBreakOrControl(_ scalar: Unicode.Scalar) -> Bool {
        scalar.properties.generalCategory == .control || scalar == "\u{2028}" || scalar == "\u{2029}"
    }

    public static func makeRequest(
        placeholders: [String],
        values: [String: String],
        subject: String? = nil
    ) -> RunLoopRequest {
        var cleaned: [String: String] = [:]
        for name in placeholders {
            cleaned[name] = (values[name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let explicitSubject = subject?.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSubject: String?
        if let explicitSubject, !explicitSubject.isEmpty {
            resolvedSubject = explicitSubject
        } else if placeholders.count == 1, let only = placeholders.first, let val = cleaned[only], !val.isEmpty {
            resolvedSubject = val
        } else {
            resolvedSubject = nil
        }
        return RunLoopRequest(vars: cleaned.isEmpty ? nil : cleaned, subject: resolvedSubject)
    }
}
