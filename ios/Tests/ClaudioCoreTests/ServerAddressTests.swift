import Foundation
import Testing
import ClaudioCore

@Test(arguments: [
    "http://192.168.1.1:4610",
    "http://192.168.1.1:4610/",
    " HTTP://192.168.1.1:4610\n",
    "http://100.113.180.3:4610",
    "http://100.113.180.3:4610//",
])
func retiredServerAddressIsReplaced(stored: String) {
    #expect(ServerAddress.replacement(for: stored) == "http://192.168.1.3:4610")
}

@Test(arguments: [
    nil,
    "",
    "http://192.168.1.3:4610",
    "http://100.88.253.119:4610",
    "http://192.168.1.1:4699",
    "http://192.168.1.1",
    "http://192.168.1.10:4610",
    "https://192.168.1.1:4610",
    "http://192.168.1.1:4610/claudio",
    "http://claudio.example.com",
])
func otherServerAddressIsLeftAlone(stored: String?) {
    #expect(ServerAddress.replacement(for: stored) == nil)
}

private func withDefaults(_ body: (UserDefaults) throws -> Void) throws {
    let suite = "ServerAddressTests-\(UUID().uuidString)"
    let defaults = try #require(UserDefaults(suiteName: suite))
    defer { defaults.removePersistentDomain(forName: suite) }
    try body(defaults)
}

@Test func savedOldAddressMovesOnce() throws {
    try withDefaults { defaults in
        defaults.set("http://100.113.180.3:4610", forKey: ServerAddress.settingKey)
        ServerAddress.migrate(defaults)
        #expect(defaults.string(forKey: ServerAddress.settingKey) == ServerAddress.defaultURLString)

        // Typed in again on purpose, for example while rolling back.
        defaults.set("http://192.168.1.1:4610", forKey: ServerAddress.settingKey)
        ServerAddress.migrate(defaults)
        #expect(defaults.string(forKey: ServerAddress.settingKey) == "http://192.168.1.1:4610")
    }
}

@Test func customAddressSurvivesTheMove() throws {
    try withDefaults { defaults in
        defaults.set("http://10.0.0.5:4610", forKey: ServerAddress.settingKey)
        ServerAddress.migrate(defaults)
        #expect(defaults.string(forKey: ServerAddress.settingKey) == "http://10.0.0.5:4610")
    }
}

@Test func unsavedAddressStaysUnsaved() throws {
    try withDefaults { defaults in
        ServerAddress.migrate(defaults)
        #expect(defaults.string(forKey: ServerAddress.settingKey) == nil)
    }
}
