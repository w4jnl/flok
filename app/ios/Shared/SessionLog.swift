// The log of an agent's session (GET /api/log): its turns, a prompt with its time and the answer
// in a line each, and one turn in full as feed items. The relay keeps none of it: every page is
// read on the agent's machine when it is asked for.
import Foundation

struct LogPrompt: Decodable, Sendable, Equatable {
    var at: Date?
    /// Another agent's name when it sent the prompt; nil for the user's own.
    var from: String?
    var text: String
}

struct LogTurn: Decodable, Sendable, Equatable, Identifiable {
    /// Names the turn to its flok; not to be read.
    var cursor: String
    var prompts: [LogPrompt]?
    var reply: String?
    /// The last thing the agent said after the answer, when background work woke it.
    var later: String?
    var laterAt: Date?
    var ended: Date?
    var state: String
    var tools: Int?
    /// An open turn's last tool line.
    var doing: String?
    /// The conversation was cleared just before this turn.
    var cleared: Date?

    var id: String { cursor }
    var at: Date? { prompts?.first?.at }
    var open: Bool { state == "open" }
    var interrupted: Bool { state == "interrupted" }

    /// "6m · 12 tools": how long it took and how many tools it ran, what is known of it.
    func measure(running: Bool) -> String {
        var out: [String] = []
        if !running, let at, let ended, ended >= at { out.append(Self.took(ended.timeIntervalSince(at))) }
        if let tools, tools > 0 { out.append(tools == 1 ? "1 tool" : "\(tools) tools") }
        return out.joined(separator: " · ")
    }

    /// A duration in the fewest words: "40s", "6m", "1h 27m".
    static func took(_ s: TimeInterval) -> String {
        let s = Int(s)
        if s < 60 { return "\(s)s" }
        if s < 3600 { return "\(s / 60)m" }
        return "\(s / 3600)h \(s % 3600 / 60)m"
    }
}

struct LogAnswer: Decodable, Sendable {
    struct Page: Decodable, Sendable {
        var turns: [LogTurn]?
        var more: Bool?
    }

    struct Detail: Decodable, Sendable {
        var turn: LogTurn
        var items: [FeedItem]?
        var cut: Bool?
    }

    struct Picture: Decodable, Sendable {
        var mime: String
        var data: Data
    }

    /// The agent's state as the log was read: an open last turn runs only while it works.
    var state: String?
    var reason: String?
    var tag: String?
    var same: Bool?
    var page: Page?
    var detail: Detail?
    var image: Picture?
    var note: String?
}

/// What the app holds of a log: the newest turns as they change, and the earlier ones asked for.
struct LogPages: Equatable, Sendable {
    private(set) var turns: [LogTurn] = []
    private(set) var more = false
    private(set) var loaded = false
    private(set) var note: String?
    private(set) var tag: String?
    private(set) var state: String?
    private(set) var reason: String?

    /// Takes the newest page; the turns before it that are already here stay when the two meet.
    mutating func take(newest a: LogAnswer) {
        loaded = true
        if a.same == true { return }
        (note, tag, state, reason) = (a.note, a.tag, a.state, a.reason)
        let page = a.page?.turns ?? []
        if let first = page.first, let i = turns.firstIndex(where: { $0.cursor == first.cursor }) {
            turns = Array(turns[..<i]) + page
        } else {
            turns = page
            more = a.page?.more ?? false
        }
    }

    /// Takes the page before `cursor`, unless the turns were replaced while it was on its way.
    mutating func take(older a: LogAnswer, before cursor: String) {
        guard turns.first?.cursor == cursor, let page = a.page else { return }
        turns = (page.turns ?? []) + turns
        more = (page.more ?? false) && !(page.turns ?? []).isEmpty
    }

    /// Whether the agent works on this turn right now.
    func running(_ t: LogTurn) -> Bool { t.open && t.id == turns.last?.id && (state == "working" || state == "blocked") }
}

extension RelayAPI {
    /// A page of an agent's session log: the newest turns (`same` when nothing changed since
    /// `tag`), those before a turn, or one turn in full (GET /api/log).
    func log(instance: String, pane: String, before: String? = nil, turn: String? = nil, tag: String? = nil, session: URLSession = .shared) async throws -> LogAnswer {
        let words = [("instance", instance), ("pane", pane), ("before", before), ("turn", turn), ("tag", tag), ("n", "40")]
        let query = words.compactMap { k, v in v.map { URLQueryItem(name: k, value: $0) } }
        let data = try await send("GET", "/api/log", query: query, timeout: 20, session: session)
        return try Wire.decoder.decode(LogAnswer.self, from: data)
    }

    /// A picture an agent sent, by the feed item it came with; nil from a relay that does not
    /// know the question and answers with the log.
    func picture(instance: String, pane: String, item: String, index: Int, small: Bool, session: URLSession = .shared) async throws -> Data? {
        let words = [("instance", instance), ("pane", pane), ("item", item), ("index", String(index)), ("size", small ? "small" : "large")]
        let data = try await send("GET", "/api/log", query: words.map { URLQueryItem(name: $0, value: $1) }, timeout: 20, session: session)
        return try Wire.decoder.decode(LogAnswer.self, from: data).image?.data
    }
}
