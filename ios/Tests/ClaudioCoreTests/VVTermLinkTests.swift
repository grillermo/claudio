import Foundation
import Testing
@testable import ClaudioCore

struct VVTermLinkTests {
    @Test
    func inputNamesTheMachineSessionAndAttachCommand() {
        #expect(
            VVTermLink.shortcutInput(machine: "macmini", tmuxSession: "claudio-38")
                == #"{"command":"tmux attach -t 'claudio-38'","machine":"macmini","session":"claudio-38"}"#
        )
    }

    @Test
    func urlRunsTheShortcutWithThePercentEncodedInput() throws {
        let url = try #require(VVTermLink.url(machine: "pc", tmuxSession: "claudio-7"))
        #expect(url.absoluteString.hasPrefix(
            "shortcuts://run-shortcut?name=Claudio%20Open%20in%20VVTerm&input=text&text="
        ))
        let components = try #require(URLComponents(url: url, resolvingAgainstBaseURL: false))
        #expect(components.scheme == "shortcuts")
        #expect(components.host == "run-shortcut")
        let items = Dictionary(uniqueKeysWithValues: (components.queryItems ?? []).map { ($0.name, $0.value) })
        #expect(items["name"] == VVTermLink.shortcutName)
        #expect(items["input"] == "text")
        #expect(items["text"] == VVTermLink.shortcutInput(machine: "pc", tmuxSession: "claudio-7"))
    }

    @Test
    func sessionNamesWithQuotesAndAmpersandsSurviveTheRoundTrip() throws {
        let session = "it's a&b=c"
        let url = try #require(VVTermLink.url(machine: "macmini", tmuxSession: session))
        let text = try #require(
            URLComponents(url: url, resolvingAgainstBaseURL: false)?
                .queryItems?.first(where: { $0.name == "text" })?.value
        )
        let decoded = try #require(
            JSONSerialization.jsonObject(with: Data(text.utf8)) as? [String: String]
        )
        #expect(decoded["session"] == session)
        #expect(decoded["command"] == #"tmux attach -t 'it'\''s a&b=c'"#)
    }

    @Test
    func missingMachineOrSessionGivesNoURL() {
        #expect(VVTermLink.url(machine: nil, tmuxSession: "claudio-1") == nil)
        #expect(VVTermLink.url(machine: "macmini", tmuxSession: nil) == nil)
        #expect(VVTermLink.url(machine: "  ", tmuxSession: "claudio-1") == nil)
        #expect(VVTermLink.url(machine: "macmini", tmuxSession: "") == nil)
    }

    @Test
    func taskURLUsesItsRunnerMachineAndTmuxSession() {
        let running = ClaudioTask(id: 9, app: "claudio", prompt: "p", status: "running",
                                  runnerMachine: "macmini", tmuxSession: "claudio-9")
        #expect(VVTermLink.url(for: running) == VVTermLink.url(machine: "macmini", tmuxSession: "claudio-9"))
        let queued = ClaudioTask(id: 10, app: "claudio", prompt: "p", status: "queued")
        #expect(VVTermLink.url(for: queued) == nil)
    }

    @Test
    func attachCommandQuotesTheSession() {
        #expect(VVTermLink.attachCommand(session: "claudio-task-241") == "tmux attach -t 'claudio-task-241'")
        #expect(VVTermLink.attachCommand(session: "it's") == #"tmux attach -t 'it'\''s'"#)
    }
}
