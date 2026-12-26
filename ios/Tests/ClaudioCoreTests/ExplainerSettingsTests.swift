import Foundation
import Testing
import ClaudioCore

@Test func explainerSettingsRoundTripKeepsParagraphs() throws {
    let s = try JSON.decoder.decode(ExplainerSettings.self, from: Data(#"{"profile":"Knows Rails.\n\nNew to Swift."}"#.utf8))
    #expect(s.profile == "Knows Rails.\n\nNew to Swift.")
    let body = try #require(JSONSerialization.jsonObject(with: JSON.encoder.encode(s)) as? [String: String])
    #expect(body == ["profile": "Knows Rails.\n\nNew to Swift."])
}

@Test func explainerSettingsTreatAMissingProfileAsEmpty() throws {
    let s = try JSON.decoder.decode(ExplainerSettings.self, from: Data(#"{"extra":1}"#.utf8))
    #expect(s == ExplainerSettings(profile: ""))
}

@Test func profileUpdateTrimsOnlyTheEnds() throws {
    #expect(ExplainerProfileEdit.update(for: "\n One.\n\nTwo. \n").profile == "One.\n\nTwo.")
    // Clearing the profile is a real update: the key must be sent, empty.
    let cleared = try JSON.encoder.encode(ExplainerProfileEdit.update(for: "  \n"))
    #expect(String(data: cleared, encoding: .utf8) == #"{"profile":""}"#)
}

@Test func profileChangesIgnoreBlankSpaceAroundTheText() {
    let saved = ExplainerSettings(profile: "Knows Rails.")
    #expect(!ExplainerProfileEdit.hasChanges("Knows Rails.\n", from: saved))
    #expect(ExplainerProfileEdit.hasChanges("Knows Rails and Go.", from: saved))
    #expect(ExplainerProfileEdit.hasChanges("", from: saved))
}

@Test func anUntouchedProfileFollowsTheServerAndADraftStays() {
    let old = ExplainerSettings(profile: "Old.")
    let new = ExplainerSettings(profile: "New.")
    #expect(ExplainerProfileEdit.following("Old.", from: old, to: new) == "New.")
    #expect(ExplainerProfileEdit.following("My draft.", from: old, to: new) == "My draft.")
}
