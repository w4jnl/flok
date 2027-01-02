import Foundation
import Testing
import UIKit
@testable import Flok

struct LogTests {
    @Test func sentPicturesAreNamedAndFetchedOnce() async throws {
        let item = try Wire.decoder.decode(FeedItem.self, from: Data(#"{"id":"p1","kind":"images","text":"The page","images":[{"name":"a.png"},{"name":"b.png"}]}"#.utf8))
        #expect(item.kind == FeedItem.Kind.images && item.images?.map(\.name) == ["a.png", "b.png"])
        let a = try Wire.decoder.decode(LogAnswer.self, from: Data(#"{"image":{"mime":"image/png","data":"AQID"}}"#.utf8))
        #expect(a.image?.data == Data([1, 2, 3]))

        let t = Target(instance: "home", pane: "%1")
        let pictures = await Pictures(most: 3, atOnce: 1)
        let count = Count()
        func get(_ i: Int, small: Bool = true) async throws {
            _ = try await pictures.get(PictureKey(target: t, item: "p1", index: i, small: small)) { await count.up(); try await Task.sleep(for: .milliseconds(5)); await count.down(); return UIImage() }
        }
        async let one: Void = get(0)
        async let same: Void = get(0)
        async let other: Void = get(1)
        _ = try await (one, same, other)
        let (total, most) = await (count.total, count.most)
        #expect(total == 2 && most == 1, "one at a time, the same one once")
        try await get(0)
        try await get(2)
        try await get(3) // the one looked at longest ago goes
        #expect(await pictures.held(PictureKey(target: t, item: "p1", index: 1, small: true)) == nil)
        #expect(await pictures.held(PictureKey(target: t, item: "p1", index: 0, small: true)) != nil)
        await #expect(throws: PictureError.self) {
            _ = try await pictures.get(PictureKey(target: t, item: "p1", index: 9, small: true)) { throw PictureError.old }
        }
        try await get(9) // a failure is not kept
        await pictures.clear()
        #expect(await pictures.held(PictureKey(target: t, item: "p1", index: 9, small: true)) == nil)
    }

    private actor Count {
        var total = 0, now = 0, most = 0
        func up() { total += 1; now += 1; most = max(most, now) }
        func down() { now -= 1 }
    }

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
