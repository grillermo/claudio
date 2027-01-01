import Foundation
import Testing
@testable import ClaudioCore

@Suite struct RFC3339Tests {
    private func formatter(_ s: String) -> Date? {
        let withFraction = ISO8601DateFormatter()
        withFraction.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return withFraction.date(from: s) ?? ISO8601DateFormatter().date(from: s)
    }

    @Test(arguments: [
        "2026-12-20T12:00:00Z", "2026-12-20T12:00:00.5Z", "2026-12-24T13:27:26.15-06:00",
        "2026-12-24T13:27:24.095-06:00", "2026-12-20T12:00:00.123456789Z", "2026-12-20T12:00:00.999999999Z",
        "2024-02-29T23:59:59+05:30", "2024-03-01T00:00:00Z", "2000-02-29T00:00:00Z", "2100-02-28T23:00:00-11:00",
        "1970-01-01T00:00:00Z", "1969-12-31T23:59:59.25Z", "2027-01-01T00:30:00+01:00", "2023-08-31T00:00:00Z",
    ])
    func agreesWithTheFormatter(_ s: String) throws {
        let date = try #require(RFC3339.parse(s))
        let expected = try #require(formatter(s))
        #expect(abs(date.timeIntervalSince(expected)) < 0.00001, "\(date.timeIntervalSince(expected))")
    }

    @Test func everyDayOfEightYearsIsInOrder() throws {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = try #require(TimeZone(identifier: "UTC"))
        for day in 0..<(366 * 8) {
            let date = Date(timeIntervalSince1970: 1_700_006_400 + Double(day) * 86_400)
            let c = calendar.dateComponents([.year, .month, .day], from: date)
            let text = String(format: "%04d-%02d-%02dT00:00:00Z", c.year!, c.month!, c.day!)
            #expect(RFC3339.parse(text) == date)
        }
    }

    @Test(arguments: [
        "", "2026-12-20", "2026-12-20T12:00:00", "2026-12-20 12:00:00Z", "2026-13-20T12:00:00Z",
        "2026-02-29T12:00:00Z", "2026-12-20T24:00:00Z", "2026-12-20T12:00:00.Z", "2026-12-20T12:00:00Zx",
        "2026-12-20T12:00:00-0600", "2026-12-2OT12:00:00Z", "0000-12-20T12:00:00Z",
    ])
    func otherFormsAreLeftToTheFormatter(_ s: String) {
        #expect(RFC3339.parse(s) == nil)
    }
}
