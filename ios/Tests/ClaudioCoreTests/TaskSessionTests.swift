import Foundation
import Testing
@testable import ClaudioCore

struct TaskSessionTests {
    private func task(_ status: String, tmux: String? = "claudio-53", waiting: Bool = false) -> ClaudioTask {
        ClaudioTask(id: 53, app: "claudio", prompt: "p", status: status, waitingForAnswer: waiting, tmuxSession: tmux)
    }

    @Test(arguments: ["draft", "queued", "running", "completing", "needs_review"])
    func unfinishedStatusesShowTheSession(status: String) {
        #expect(task(status).isUnfinished)
        #expect(task(status).resumeSessionLabel == "claudio-53")
    }

    @Test(arguments: ["done", "cancelled"])
    func finishedStatusesHideTheSession(status: String) {
        #expect(!task(status).isUnfinished)
        #expect(task(status).resumeSessionLabel == nil)
    }

    @Test
    func waitingTaskShowsTheSession() {
        #expect(task("running", waiting: true).resumeSessionLabel == "claudio-53")
    }

    @Test
    func missingOrBlankSessionShowsNothing() {
        #expect(task("running", tmux: nil).resumeSessionLabel == nil)
        #expect(task("running", tmux: "").resumeSessionLabel == nil)
        #expect(task("running", tmux: "  \n").resumeSessionLabel == nil)
    }

    @Test
    func sessionIsTrimmed() {
        #expect(task("queued", tmux: " claudio-9 \n").resumeSessionLabel == "claudio-9")
    }
}
