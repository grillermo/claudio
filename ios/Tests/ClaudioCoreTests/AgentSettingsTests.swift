import Foundation
import Testing
import ClaudioCore

@Test func agentSettingsDecodeTheServerJSON() throws {
    let s = try JSON.decoder.decode(AgentSettings.self, from: Data(#"{"max_agents":3,"effective":3,"source":"setting"}"#.utf8))
    #expect(s == AgentSettings(maxAgents: 3, effective: 3, source: "setting"))
    #expect(s.isSet)
    #expect(s.capSource == .setting)
}

@Test func agentSettingsDecodeUnsetAndMissingKeys() throws {
    let env = try JSON.decoder.decode(AgentSettings.self, from: Data(#"{"max_agents":0,"effective":4,"source":"env"}"#.utf8))
    #expect(!env.isSet)
    #expect(env.capSource == .env)
    #expect(env.effectiveText == "4 (from CLAUDIO_MAX_AGENTS on the server)")
    let partial = try JSON.decoder.decode(AgentSettings.self, from: Data(#"{"effective":4,"extra":true}"#.utf8))
    #expect(partial == AgentSettings(maxAgents: 0, effective: 4, source: ""))
}

@Test func agentCapSourcesHaveLabels() {
    #expect(AgentCapSource("default") == .default)
    #expect(AgentCapSource("default").label == "the server default")
    #expect(AgentCapSource("setting").label == "this setting")
    #expect(AgentCapSource("cluster") == .other("cluster"))
    #expect(AgentCapSource("cluster").label == "cluster")
    #expect(AgentCapSource("").label == "unknown")
}

@Test func agentSettingsUpdateEncodesMaxAgents() throws {
    #expect(String(data: try JSON.encoder.encode(AgentSettingsUpdate(maxAgents: 5)), encoding: .utf8) == #"{"max_agents":5}"#)
    #expect(String(data: try JSON.encoder.encode(AgentSettingsUpdate.useServerDefault), encoding: .utf8) == #"{"max_agents":0}"#)
}

@Test func agentLimitClampsTo1Through32() {
    #expect(AgentSettingsEdit.clamp(-3) == 1)
    #expect(AgentSettingsEdit.clamp(0) == 1)
    #expect(AgentSettingsEdit.clamp(1) == 1)
    #expect(AgentSettingsEdit.clamp(17) == 17)
    #expect(AgentSettingsEdit.clamp(32) == 32)
    #expect(AgentSettingsEdit.clamp(99) == 32)
}

@Test func agentLimitValidation() throws {
    #expect(try AgentSettingsEdit.update(for: 1).get() == AgentSettingsUpdate(maxAgents: 1))
    #expect(try AgentSettingsEdit.update(for: 32).get() == AgentSettingsUpdate(maxAgents: 32))
    #expect(AgentSettingsEdit.update(for: 0) == .failure(.outOfRange(0)))
    #expect(AgentSettingsEdit.update(for: 33) == .failure(.outOfRange(33)))
    #expect(AgentSettingsEdit.update(for: -1) == .failure(.outOfRange(-1)))
    #expect(AgentSettingsEdit.Failure.outOfRange(40).localizedDescription.contains("1 to 32"))
}

@Test func agentLimitInitialValue() {
    #expect(AgentSettingsEdit.initialValue(AgentSettings(maxAgents: 6, effective: 6, source: "setting")) == 6)
    #expect(AgentSettingsEdit.initialValue(AgentSettings(maxAgents: 0, effective: 4, source: "default")) == 4)
    #expect(AgentSettingsEdit.initialValue(AgentSettings(maxAgents: 0, effective: 50, source: "env")) == 32)
    #expect(AgentSettingsEdit.initialValue(AgentSettings()) == 1)
}

@Test func saveIsEnabledOnlyForANewValidValue() {
    let saved = AgentSettings(maxAgents: 3, effective: 3, source: "setting")
    #expect(!AgentSettingsEdit.canSave(saved, value: 3, saving: false))
    #expect(AgentSettingsEdit.canSave(saved, value: 4, saving: false))
    #expect(!AgentSettingsEdit.canSave(saved, value: 4, saving: true))
    #expect(!AgentSettingsEdit.canSave(saved, value: 0, saving: false))
    #expect(!AgentSettingsEdit.canSave(saved, value: 33, saving: false))
    // With nothing saved, pinning the current env cap is a real change.
    let unset = AgentSettings(maxAgents: 0, effective: 4, source: "env")
    #expect(AgentSettingsEdit.canSave(unset, value: 4, saving: false))
}

@Test func useServerDefaultNeedsASavedSetting() {
    #expect(AgentSettingsEdit.canUseServerDefault(AgentSettings(maxAgents: 3, effective: 3, source: "setting"), saving: false))
    #expect(!AgentSettingsEdit.canUseServerDefault(AgentSettings(maxAgents: 3, effective: 3, source: "setting"), saving: true))
    #expect(!AgentSettingsEdit.canUseServerDefault(AgentSettings(maxAgents: 0, effective: 4, source: "default"), saving: false))
}
