import Foundation

/// Reads the dates Go writes ("2026-12-20T12:00:00.123456789Z", "2026-12-24T13:27:26.15-06:00")
/// without a formatter. Any other form is nil. Fractions are cut to milliseconds, as
/// `ISO8601DateFormatter` does.
enum RFC3339 {
    static func parse(_ text: String) -> Date? {
        var text = text
        return text.withUTF8 { parse($0) }
    }

    private static func parse(_ b: UnsafeBufferPointer<UInt8>) -> Date? {
        /// The number in `count` digits from `start`; nil if one is not a digit.
        func number(_ start: Int, _ count: Int) -> Int? {
            guard start + count <= b.count else { return nil }
            var value = 0
            for i in start..<(start + count) {
                guard let digit = digit(i) else { return nil }
                value = value * 10 + digit
            }
            return value
        }
        func digit(_ i: Int) -> Int? {
            guard i < b.count, (48...57).contains(b[i]) else { return nil }
            return Int(b[i]) - 48
        }
        func has(_ character: Unicode.Scalar, at i: Int) -> Bool {
            i < b.count && b[i] == UInt8(ascii: character)
        }

        guard let year = number(0, 4), has("-", at: 4), let month = number(5, 2), has("-", at: 7),
              let day = number(8, 2), has("T", at: 10), let hour = number(11, 2), has(":", at: 13),
              let minute = number(14, 2), has(":", at: 16), let second = number(17, 2),
              year > 0, (1...12).contains(month), (1...daysInMonth(month, year: year)).contains(day),
              hour < 24, minute < 60, second < 60
        else { return nil }

        var i = 19
        var milliseconds = 0
        if has(".", at: i) {
            i += 1
            let start = i
            var scale = 100
            while let d = digit(i) {
                milliseconds += d * scale
                scale /= 10
                i += 1
            }
            guard i > start else { return nil }
        }

        var offset = 0
        if has("Z", at: i) {
            i += 1
        } else {
            guard has("+", at: i) || has("-", at: i), let hours = number(i + 1, 2), has(":", at: i + 3),
                  let minutes = number(i + 4, 2), hours < 24, minutes < 60 else { return nil }
            offset = (hours * 60 + minutes) * (has("-", at: i) ? -60 : 60)
            i += 6
        }
        guard i == b.count else { return nil }

        let seconds = daysSince1970(year, month, day) * 86_400 + hour * 3_600 + minute * 60 + second - offset
        return Date(timeIntervalSince1970: Double(seconds) + Double(milliseconds) / 1_000)
    }

    private static func daysInMonth(_ month: Int, year: Int) -> Int {
        switch month {
        case 2: year % 4 == 0 && (year % 100 != 0 || year % 400 == 0) ? 29 : 28
        case 4, 6, 9, 11: 30
        default: 31
        }
    }

    /// Days from 1970-01-01 in the Gregorian calendar, counting years from March so that the leap
    /// day comes last.
    private static func daysSince1970(_ year: Int, _ month: Int, _ day: Int) -> Int {
        let y = month > 2 ? year : year - 1
        let dayOfYear = (153 * (month > 2 ? month - 3 : month + 9) + 2) / 5 + day - 1
        return y * 365 + y / 4 - y / 100 + y / 400 + dayOfYear - 719_468
    }
}
