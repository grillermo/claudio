import Testing
import ClaudioCore

@Test func triggerWordsAreWholeWordsInAnyCase() {
    #expect(VoiceAppAutoPick.containsTrigger("fix the login in the yosubee app"))
    #expect(VoiceAppAutoPick.containsTrigger("In the PROJECT claudio, add a button"))
    #expect(VoiceAppAutoPick.containsTrigger("App: claudio"))
    #expect(VoiceAppAutoPick.containsTrigger("the app's settings"))
    #expect(VoiceAppAutoPick.containsTrigger("line one\nproject\n"))
    #expect(!VoiceAppAutoPick.containsTrigger("list my apps"))
    #expect(!VoiceAppAutoPick.containsTrigger("make it happen"))
    #expect(!VoiceAppAutoPick.containsTrigger("the projects page"))
    #expect(!VoiceAppAutoPick.containsTrigger("apply the patch"))
    #expect(!VoiceAppAutoPick.containsTrigger(""))
}

@Test func asksOnlyAfterTheTriggerAndWhenTheTextChanged() {
    var s = VoiceAppAutoPick.State()
    #expect(!s.shouldAsk("fix the login"))
    #expect(s.shouldAsk("fix the login in the app"))
    let t = s.begin("fix the login in the app ")
    // One request in flight: nothing else starts until it returns.
    #expect(!s.shouldAsk("fix the login in the app yosubee"))
    let okt = s.finish(t)
    #expect(okt)
    // The same text (trimmed) is not asked twice; new text is.
    #expect(!s.shouldAsk("fix the login in the app"))
    #expect(s.shouldAsk("fix the login in the app yosubee"))
    // Too long to send is not asked either.
    #expect(!s.shouldAsk("app " + String(repeating: "a", count: VoicePrompt.maxCharacters)))
}

@Test func staleAnswersAreDropped() {
    var s = VoiceAppAutoPick.State()
    let first = s.begin("the app")
    s.invalidate()
    let okfirst = s.finish(first)
    #expect(!okfirst)
    // It no longer counts as in flight once it returned.
    #expect(s.inFlight == nil)
    #expect(s.shouldAsk("the app claudio"))
}

@Test func aManualPickIsNeverOverwritten() {
    var s = VoiceAppAutoPick.State()
    let t = s.begin("the app")
    s.choose("claudio")
    #expect(s.manual)
    let okt = s.finish(t)
    #expect(!okt)
    #expect(!s.shouldAsk("the app yosubee"))
    // Choosing Automatic turns auto-picking back on and re-asks the same text.
    s.choose(nil)
    #expect(!s.manual)
    #expect(s.shouldAsk("the app"))
    let t2 = s.begin("the app")
    let okt2 = s.finish(t2)
    #expect(okt2)
}

@Test func menuListsTheSelectedAppEvenWhenMissing() {
    #expect(VoiceAppAutoPick.menuApps(folders: ["a", "b"], selected: nil) == ["a", "b"])
    #expect(VoiceAppAutoPick.menuApps(folders: ["a", "b"], selected: "b") == ["a", "b"])
    #expect(VoiceAppAutoPick.menuApps(folders: ["a", "b"], selected: "c") == ["c", "a", "b"])
}

@Test func filterWithAnEmptyQueryKeepsEveryApp() {
    let apps = ["claudio", "yosubee", "patatube"]
    #expect(VoiceAppAutoPick.filteredApps(apps, query: "") == apps)
    #expect(VoiceAppAutoPick.filteredApps(apps, query: "   ") == apps)
}

@Test func filterIgnoresCaseAndMatchesSubstrings() {
    let apps = ["claudio", "Yosubee", "patatube", "vvterm"]
    #expect(VoiceAppAutoPick.filteredApps(apps, query: "YOSU") == ["Yosubee"])
    #expect(VoiceAppAutoPick.filteredApps(apps, query: "ube") == ["Yosubee", "patatube"])
    #expect(VoiceAppAutoPick.filteredApps(apps, query: "  Term\n") == ["vvterm"])
}

@Test func filterWithNoMatchIsEmpty() {
    #expect(VoiceAppAutoPick.filteredApps(["claudio", "yosubee"], query: "zzz").isEmpty)
    #expect(VoiceAppAutoPick.filteredApps([], query: "a").isEmpty)
}

@Test func automaticShowsOnlyWhenTheFilterAllowsIt() {
    #expect(VoiceAppAutoPick.showsAutomatic(query: ""))
    #expect(VoiceAppAutoPick.showsAutomatic(query: " auto "))
    #expect(VoiceAppAutoPick.showsAutomatic(query: "MATIC"))
    #expect(!VoiceAppAutoPick.showsAutomatic(query: "claudio"))
}

@Test func initialAppUsesRememberedWhenPresentInFolders() {
    let folders = ["claudio", "yosubee", "patatube"]
    #expect(VoiceAppAutoPick.initialApp(remembered: "yosubee", folders: folders, followUpApp: nil) == "yosubee")
    #expect(VoiceAppAutoPick.initialApp(remembered: "  claudio \n", folders: folders, followUpApp: nil) == "claudio")
}

@Test func initialAppIgnoresStaleOrEmptyRememberedApp() {
    let folders = ["claudio", "yosubee"]
    #expect(VoiceAppAutoPick.initialApp(remembered: "deleted-app", folders: folders, followUpApp: nil) == nil)
    #expect(VoiceAppAutoPick.initialApp(remembered: "claudio", folders: [], followUpApp: nil) == nil)
    #expect(VoiceAppAutoPick.initialApp(remembered: nil, folders: folders, followUpApp: nil) == nil)
    #expect(VoiceAppAutoPick.initialApp(remembered: "", folders: folders, followUpApp: nil) == nil)
    #expect(VoiceAppAutoPick.initialApp(remembered: "   \n", folders: folders, followUpApp: nil) == nil)
}

@Test func initialAppNeverDefaultsToNewApp() {
    let folders = ["claudio", "yosubee", VoiceAppAutoPick.newAppName]
    #expect(VoiceAppAutoPick.newAppName == "New App")
    #expect(VoiceAppAutoPick.initialApp(remembered: "New App", folders: folders, followUpApp: nil) == nil)
    // The dropdown still lists it.
    #expect(VoiceAppAutoPick.menuApps(folders: folders, selected: nil).contains("New App"))
    #expect(VoiceAppAutoPick.filteredApps(folders, query: "new") == ["New App"])
}

@Test func initialAppGivesFollowUpPrecedenceOverRememberedAndFolders() {
    let folders = ["claudio", "yosubee"]
    #expect(VoiceAppAutoPick.initialApp(remembered: "claudio", folders: folders, followUpApp: "yosubee") == "yosubee")
    // Follow-up keeps its app even if the folder list is empty or lacks it.
    #expect(VoiceAppAutoPick.initialApp(remembered: "claudio", folders: folders, followUpApp: "other-app") == "other-app")
    #expect(VoiceAppAutoPick.initialApp(remembered: "claudio", folders: [], followUpApp: "  patatube ") == "patatube")
    // Blank follow-up app falls back to the remembered app.
    #expect(VoiceAppAutoPick.initialApp(remembered: "claudio", folders: folders, followUpApp: "   ") == "claudio")
}

@Test func rememberedDefaultStillAllowsAutoPickUntilUserOrAutoPickActs() {
    var s = VoiceAppAutoPick.State()
    #expect(s.canApplyDefault)
    #expect(!s.manual)
    #expect(s.shouldAsk("fix the bug in the yosubee app"))

    // Once auto-pick starts, applying defaults stops.
    let ticket = s.begin("fix the bug in the yosubee app")
    #expect(!s.canApplyDefault)
    let ok = s.finish(ticket)
    #expect(ok)

    // A follow-up preselection starts manual and does not allow defaults.
    let followUp = VoiceAppAutoPick.State(preselectedApp: "claudio")
    #expect(!followUp.canApplyDefault)
    #expect(followUp.manual)

    // Manually choosing Automatic also stops applying the remembered default.
    var pickedAuto = VoiceAppAutoPick.State()
    pickedAuto.choose(nil)
    #expect(!pickedAuto.canApplyDefault)
    #expect(!pickedAuto.manual)
}
