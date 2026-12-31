import ClaudioCore
import SwiftUI

/// Lists all open questions belonging to a multi-question card (a project or a standalone session),
/// reusing `QuestionRow` and `QuestionDetailView`.
struct QuestionGroupView: View {
    var route: QuestionGroupRoute

    @Environment(InboxStore.self) private var store

    private var questions: [Question] {
        route.openQuestions(in: store.open, tasks: store.tasks)
    }

    var body: some View {
        Group {
            if questions.isEmpty {
                ContentUnavailableView(
                    "All questions answered",
                    systemImage: "checkmark.circle",
                    description: Text("There are no open questions left for this card.")
                )
            } else {
                Form {
                    Section("Open questions") {
                        ForEach(questions) { q in
                            NavigationLink(value: InboxRoute.question(q)) {
                                QuestionRow(question: q)
                            }
                        }
                    }
                }
                #if os(macOS)
                .formStyle(.grouped)
                #endif
            }
        }
        .navigationTitle(route.title)
        .statusToolbar()
    }
}
