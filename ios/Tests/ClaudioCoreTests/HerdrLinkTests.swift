import Foundation
import Testing
@testable import ClaudioCore

/// Mirrors HerdrLink's own quoting, so a test can build the expected multiply-nested ssh/tmux
/// command without a hand-written string of escaped quotes.
private func shq(_ value: String) -> String {
    "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
}

struct HerdrLinkTests {
    @Test
    func canOpenNeedsBothMachineAndSession() {
        #expect(HerdrLink.canOpen(machine: "macmini", tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: nil, tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: "macmini", tmuxSession: nil))
        #expect(!HerdrLink.canOpen(machine: "  ", tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: "macmini", tmuxSession: ""))
    }

    @Test
    func attachCommandOnTheHerdrMachineIsJustTmuxAttach() {
        #expect(
            HerdrLink.attachCommand(machine: "immunemac", session: "claudio-38", worktreePath: "/Users/grillermo/c/claudio")
                == "tmux attach-session -t '=claudio-38'"
        )
    }

    @Test
    func attachCommandOnAnotherMachineSshesFirst() {
        let command = HerdrLink.attachCommand(machine: "macmini", session: "claudio-7", worktreePath: "/Users/grillermo/c/claudio")
        let tmuxAttach = shq("tmux attach-session -t '=claudio-7'")
        let remote = "cd \(shq("/Users/grillermo/c/claudio")) 2>/dev/null; exec \"$SHELL\" -lic \(tmuxAttach)"
        #expect(command == "ssh -t \(shq("macmini")) \(shq(remote))")
    }

    @Test
    func attachCommandOnAnotherMachineWithNoWorktreeFallsBackHome() {
        #expect(
            HerdrLink.attachCommand(machine: "macmini", session: "claudio-7", worktreePath: nil)
                == HerdrLink.attachCommand(machine: "macmini", session: "claudio-7", worktreePath: "~")
        )
    }

    @Test
    func sessionNamesWithQuotesSurviveTheRoundTrip() {
        let command = HerdrLink.attachCommand(machine: "immunemac", session: "it's", worktreePath: nil)
        #expect(command == #"tmux attach-session -t '=it'\''s'"#)
    }

    @Test
    func cwdOnlyAppliesOnTheHerdrMachine() {
        #expect(HerdrLink.cwd(machine: "immunemac", worktreePath: "/Users/grillermo/c/claudio") == "/Users/grillermo/c/claudio")
        #expect(HerdrLink.cwd(machine: "macmini", worktreePath: "/Users/grillermo/c/claudio") == nil)
        #expect(HerdrLink.cwd(machine: "immunemac", worktreePath: nil) == nil)
    }

    @Test
    func taskHelpersUseItsRunnerMachineSessionAndWorktree() {
        let running = ClaudioTask(id: 9, app: "claudio", prompt: "p", status: "running",
                                  runnerMachine: "immunemac", worktreePath: "/Users/grillermo/c/claudio",
                                  tmuxSession: "claudio-9")
        #expect(HerdrLink.canOpen(for: running))
        #expect(HerdrLink.attachCommand(for: running) == "tmux attach-session -t '=claudio-9'")

        let queued = ClaudioTask(id: 10, app: "claudio", prompt: "p", status: "queued")
        #expect(!HerdrLink.canOpen(for: queued))
        #expect(HerdrLink.attachCommand(for: queued) == nil)
    }
}
