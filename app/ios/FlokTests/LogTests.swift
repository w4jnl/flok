import Foundation
import Testing
@testable import Flok

struct LogTests {
    private func answer(_ cursors: [Int], more: Bool = false, tag: String = "t", state: String = "working", last: String = "open") throws -> LogAnswer {
        let turns = cursors.map { c in
            #"{"cursor":"s@\#(c)","prompts":[{"at":"2027-01-01T09:00:00.5Z","text":"p\#(c)"}],"state":"\#(c == cursors.last ? last : "done")","ended":"2027-01-01T09:06:10Z","tools":12}"#
        }
        let json = #"{"kind":"claude","state":"\#(state)","tag":"\#(tag)","page":{"turns":[\#(turns.joined(separator: ","))],"more":\#(more)}}"#
        return try Wire.decoder.decode(LogAnswer.self, from: Data(json.utf8))
    }

    @Test func pagesMeet() throws {
        var log = LogPages()
        log.take(newest: try answer([3, 4, 5], more: true))
        #expect(log.more && log.turns.map(\.cursor) == ["s@3", "s@4", "s@5"])
        log.take(older: try answer([1, 2], last: "done"), before: "s@3")
        #expect(!log.more && log.turns.count == 5)
        log.take(newest: try answer([4, 5, 6], more: true)) // one more came: the earlier ones stay
        #expect(log.turns.map(\.cursor) == ["s@1", "s@2", "s@3", "s@4", "s@5", "s@6"] && !log.more)
        log.take(newest: try Wire.decoder.decode(LogAnswer.self, from: Data(#"{"tag":"t","same":true}"#.utf8)))
        #expect(log.turns.count == 6 && log.tag == "t")
        log.take(older: try answer([0]), before: "s@3") // asked before the turns were others
        #expect(log.turns.first?.cursor == "s@1")
        log.take(newest: try answer([20, 21], more: true)) // far ahead: the two do not meet
        #expect(log.turns.count == 2 && log.more)
    }

    @Test func anOpenTurnRunsOnlyWhileTheAgentWorks() throws {
        var log = LogPages()
        log.take(newest: try answer([1, 2]))
        #expect(log.running(log.turns[1]) && !log.running(log.turns[0]))
        log.take(newest: try answer([1, 2], state: "idle"))
        #expect(!log.running(log.turns[1]), "its session ended in the middle")
    }

    @Test func measuresAndDays() throws {
        let t = try answer([1]).page!.turns![0]
        #expect(t.measure(running: false) == "6m · 12 tools" && t.measure(running: true) == "12 tools")
        #expect(LogTurn.took(40) == "40s" && LogTurn.took(5240) == "1h 27m")
        let next = t.at!.addingTimeInterval(86400 * 2)
        #expect(LogView.day(t, after: nil, now: t.at!) == "Today" && LogView.day(t, after: t, now: next) == nil)
        #expect(LogView.day(t, after: nil, now: t.at!.addingTimeInterval(86400)) == "Yesterday")
    }

    @Test func aNoteInsteadOfALog() throws {
        var log = LogPages()
        log.take(newest: try Wire.decoder.decode(LogAnswer.self, from: Data(#"{"note":"flok cannot read the sessions of copilot yet"}"#.utf8)))
        #expect(log.loaded && log.turns.isEmpty && log.note != nil)
    }
}
