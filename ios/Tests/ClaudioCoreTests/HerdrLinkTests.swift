import Foundation
import Testing
@testable import ClaudioCore

/// Mirrors HerdrLink's own quoting, so a test can build the expected multiply-nested ssh/tmux
/// command without a hand-written string of escaped quotes.
private func shq(_ value: String) -> String {
    "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
}

/// What follows the attach in every tab: hold a failure on screen, then a shell.
private let failurePauseThenShell =
    " || read -r '?Could not attach to the tmux session (see above). Press Return for a shell. '; exec /bin/zsh -li"

struct HerdrLinkTests {
    @Test
    func canOpenNeedsBothMachineAndSession() {
        #expect(HerdrLink.canOpen(machine: "macmini", tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: nil, tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: "macmini", tmuxSession: nil))
        #expect(!HerdrLink.canOpen(machine: "  ", tmuxSession: "claudio-1"))
        #expect(!HerdrLink.canOpen(machine: "macmini", tmuxSession: ""))
    }

    private func task(machine: String? = "PC", session: String? = "claudio-9", title: String = "Fix it") -> ClaudioTask {
        ClaudioTask(id: 9, app: "fonos", title: title, prompt: "p", status: "running", runnerMachine: machine,
                    worktreePath: "/Users/grillermo/c/fonos", tmuxSession: session)
    }

    private func listing(_ spaces: String) -> Data { Data(#"{"spaces":[\#(spaces)],"recent":[]}"#.utf8) }

    @Test
    func localOrRemoteFollowsTheMacTheAppRunsOn() {
        #expect(HerdrLink.isLocal(machine: "immunemac", thisMachine: "immunemac"))
        #expect(HerdrLink.isLocal(machine: "macmini", thisMachine: "Macmini.local"))
        #expect(!HerdrLink.isLocal(machine: "immunemac", thisMachine: "macmini"))
        #expect(!HerdrLink.isLocal(machine: "PC", thisMachine: ""))
        #expect(!HerdrLink.isLocal(machine: nil, thisMachine: "immunemac"))
    }

    @Test
    func localSessionAttachesAndLeavesAShell() {
        #expect(
            HerdrLink.argv(machine: "immunemac", session: "claudio-38", thisMachine: "immunemac.local")
                == ["/bin/zsh", "-lic", "tmux attach-session -t '=claudio-38'\(failurePauseThenShell)"]
        )
    }

    @Test
    func remoteSessionGoesOverSshAndLeavesALocalShell() {
        let remote = "exec \"$SHELL\" -lic \(shq("tmux attach-session -t '=claudio-7'"))"
        #expect(
            HerdrLink.argv(machine: "PC", session: "claudio-7", thisMachine: "immunemac")
                == ["/bin/zsh", "-lic", "ssh -t -- 'pc' \(shq(remote))\(failurePauseThenShell)"]
        )
        #expect(HerdrLink.argv(machine: "macmini.local", session: "s", thisMachine: "immunemac")[2].hasPrefix("ssh -t -- 'macmini' "))
    }

    /// Runs the built command through real shells, with stand-ins for ssh and tmux, so the
    /// nested quoting is checked by what tmux receives.
    @Test(arguments: ["immunemac", "PC"])
    func quotingSurvivesEveryShell(machine: String) throws {
        let session = #"it's "a" $HOME `b`"#
        let command = HerdrLink.argv(machine: machine, session: session, thisMachine: "immunemac")[2]
            .replacingOccurrences(of: failurePauseThenShell, with: "")
            .replacingOccurrences(of: "-lic", with: "-c")
        let bin = FileManager.default.temporaryDirectory.appendingPathComponent("herdr-link-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: bin, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: bin) }
        // ssh -t -- host command: the remote login shell runs the command string.
        for (name, body) in [("ssh", #"exec /bin/sh -c "$4""#), ("tmux", #"printf '%s' "$3""#)] {
            let file = bin.appendingPathComponent(name)
            try Data("#!/bin/sh\n\(body)\n".utf8).write(to: file)
            try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: file.path)
        }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", command]
        p.environment = ["PATH": "\(bin.path):/usr/bin:/bin", "SHELL": "/bin/sh", "HOME": "/nowhere"]
        let out = Pipe()
        p.standardOutput = out
        try p.run()
        let received = out.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        #expect(String(decoding: received, as: UTF8.self) == "=" + session)
    }

    @Test
    func tabNameHasAppIdAndAShortTitle() {
        #expect(HerdrLink.tabName(for: task(title: "Fix\n the  link")) == "fonos #9 Fix the link")
        #expect(HerdrLink.tabName(for: task(title: " ")) == "fonos #9")
        let long = HerdrLink.tabName(for: task(title: String(repeating: "x", count: 80)))
        #expect(long == "fonos #9 " + String(repeating: "x", count: 31) + "…")
    }

    @Test
    func opensATabInTheExistingClaudioSpace() throws {
        let spaces = listing(#"{"id":"sp1","name":"fonos","machine":null},{"id":"sp2","name":"claudio","machine":null}"#)
        let arguments = try #require(try HerdrLink.openArguments(
            for: task(machine: "immunemac"), listing: spaces, folder: "/tmp/a b", thisMachine: "immunemac"))
        #expect(Array(arguments.dropLast()) == [
            "do", "tab.new", "--space", "sp2", "--name", "fonos #9 Fix it", "--folder", "/tmp/a b", "--argv",
        ])
        let argv = try JSONDecoder().decode([String].self, from: Data(arguments.last!.utf8))
        #expect(argv == HerdrLink.argv(machine: "immunemac", session: "claudio-9", thisMachine: "immunemac"))
    }

    @Test
    func createsTheClaudioSpaceWhenMissing() throws {
        // A claudio space on another machine would start the tab there, so it doesn't count.
        for spaces in ["", #"{"id":"sp1","name":"fonos"}"#, #"{"id":"sp2","name":"claudio","machine":"pc"}"#] {
            let arguments = try #require(try HerdrLink.openArguments(
                for: task(), listing: listing(spaces), folder: "/tmp", thisMachine: "immunemac"))
            #expect(Array(arguments.dropLast()) == [
                "do", "space.new", "--name", "claudio", "--tab", "fonos #9 Fix it", "--folder", "/tmp", "--argv",
            ])
        }
    }

    @Test
    func unreadableListingIsAnErrorNotANewSpace() {
        #expect(throws: HerdrLink.ListingError.self) {
            try HerdrLink.openArguments(for: task(), listing: Data("oops".utf8), folder: "/tmp", thisMachine: "immunemac")
        }
    }

    @Test
    func taskWithoutASessionOpensNothing() throws {
        #expect(!HerdrLink.canOpen(for: task(session: nil)))
        #expect(try HerdrLink.openArguments(
            for: task(session: nil), listing: listing(""), folder: "/tmp", thisMachine: "immunemac") == nil)
    }

    @Test
    func worktreeIsOnlyAFolderOnItsOwnMachine() {
        #expect(HerdrLink.localWorktree(for: task(machine: "immunemac"), thisMachine: "immunemac") == "/Users/grillermo/c/fonos")
        #expect(HerdrLink.localWorktree(for: task(machine: "PC"), thisMachine: "immunemac") == nil)
    }
}
