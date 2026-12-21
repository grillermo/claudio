import SwiftUI
import ClaudioCore

struct InboxView: View {
    private enum AppTab: Hashable {
        case open, projects, answered, settings
    }

    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @State private var selectedTab: AppTab = .open
    @State private var openPath: [Question] = []

    var body: some View {
        TabView(selection: $selectedTab) {
            Tab("Open", systemImage: "tray", value: AppTab.open) {
                NavigationStack(path: $openPath) {
                    QuestionList(questions: store.open, empty: "No open questions")
                        .navigationTitle("Inbox")
                        .toolbar { ConnectionBadge(connected: store.connected) }
                }
            }
            .badge(store.open.count)
            Tab("Projects", systemImage: "point.3.connected.trianglepath.dotted", value: AppTab.projects) {
                NavigationStack {
                    ProjectsView()
                }
            }
            Tab("Answered", systemImage: "checkmark.circle", value: AppTab.answered) {
                NavigationStack {
                    QuestionList(questions: store.answered, empty: "Nothing answered yet")
                        .navigationTitle("Answered")
                }
            }
            Tab("Settings", systemImage: "gear", value: AppTab.settings) {
                NavigationStack { SettingsView() }
            }
        }
        .onChange(of: scenePhase) {
            if scenePhase == .active {
                Task {
                    try? await store.refresh()
                    #if canImport(UIKit)
                    await PushManager.shared.refreshAuthorizationStatus()
                    #endif
                }
            }
        }
        #if canImport(UIKit)
        .task(id: PushManager.shared.pendingQuestionID) {
            await openPendingQuestion()
        }
        #endif
    }

    #if canImport(UIKit)
    private func openPendingQuestion() async {
        guard let id = PushManager.shared.pendingQuestionID else { return }
        if !store.open.contains(where: { $0.id == id }) {
            try? await store.refresh()
        }
        guard !Task.isCancelled else { return }
        selectedTab = .open
        if let question = store.open.first(where: { $0.id == id })
            ?? store.answered.first(where: { $0.id == id }) {
            openPath = [question]
        }
        if PushManager.shared.pendingQuestionID == id {
            PushManager.shared.pendingQuestionID = nil
        }
    }
    #endif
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
