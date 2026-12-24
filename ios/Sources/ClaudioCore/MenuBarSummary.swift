import Foundation

/// The text of the Mac's menu bar item (MenuBarContent): pure, so the PC can test it.
public enum MenuBarSummary {
    /// How many open questions the menu lists before pointing at the Inbox.
    public static let questionLimit = 5

    /// "3 tasks running", summed over every app.
    public static func runningLine(apps: [AppSummary]) -> String {
        let running = apps.reduce(0) { $0 + $1.running }
        switch running {
        case 0: return "No tasks running"
        case 1: return "1 task running"
        default: return "\(running) tasks running"
        }
    }

    /// The question on one line (runs of whitespace and newlines become one space), cut to
    /// `limit` characters with "…" when longer.
    public static func questionTitle(_ question: Question, limit: Int = 48) -> String {
        let line = question.question.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        guard line.count > limit, limit > 1 else { return line }
        let cut = line.prefix(limit - 1).trimmingCharacters(in: .whitespaces)
        return cut + "…"
    }

    /// The open questions the menu shows, in the Inbox's order.
    public static func questions(_ open: [Question]) -> [Question] {
        Array(open.prefix(questionLimit))
    }

    /// "2 more in the Inbox" when the menu leaves some out.
    public static func moreQuestionsLine(_ open: [Question]) -> String? {
        let more = open.count - questionLimit
        return more > 0 ? "\(more) more in the Inbox" : nil
    }

    /// The status item's SF Symbol: filled while questions or reviews wait.
    public static func symbol(badgeCount: Int) -> String {
        badgeCount > 0 ? "tray.full.fill" : "tray"
    }
}
