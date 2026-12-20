import SwiftUI
import ClaudioCore

struct InboxView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        TabView {
            Tab("Open", systemImage: "tray") {
                NavigationStack {
                    QuestionList(questions: store.open, empty: "No open questions")
                        .navigationTitle("Inbox")
                        .toolbar { ConnectionBadge(connected: store.connected) }
                }
            }
            .badge(store.open.count)
            Tab("Answered", systemImage: "checkmark.circle") {
                NavigationStack {
                    QuestionList(questions: store.answered, empty: "Nothing answered yet")
                        .navigationTitle("Answered")
                }
            }
            Tab("Settings", systemImage: "gear") {
                NavigationStack { SettingsView() }
            }
        }
        .onChange(of: scenePhase) {
            if scenePhase == .active { Task { try? await store.refresh() } }
        }
    }
}

struct QuestionList: View {
    var questions: [Question]
    var empty: String

    var body: some View {
        List(questions) { q in
            NavigationLink(value: q) { QuestionRow(question: q) }
        }
        .overlay { if questions.isEmpty { ContentUnavailableView(empty, systemImage: "tray") } }
        .navigationDestination(for: Question.self) { QuestionDetailView(question: $0) }
    }
}

struct QuestionRow: View {
    var question: Question

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(question.header).font(.caption.bold())
                Text(question.label).font(.caption).foregroundStyle(.secondary)
                if question.stale {
                    Text("session gone").font(.caption2).padding(.horizontal, 4)
                        .background(.orange.opacity(0.2), in: .capsule)
                }
            }
            Text(question.question).lineLimit(2)
            if let a = question.answer {
                Text(AnswerSummary.text(a)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }
}

struct ConnectionBadge: View {
    var connected: Bool
    var body: some View {
        Image(systemName: connected ? "wifi" : "wifi.slash")
            .foregroundStyle(connected ? .green : .red)
            .accessibilityLabel(connected ? "Connected" : "Disconnected")
    }
}
