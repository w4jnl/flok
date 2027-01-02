// The relay's wire types, as the app reads them: the JSON the relay sends on /api/ws and
// /api/instances is flok's own snapshot plus a thin envelope (see app/API.md). Keys are
// snake_case on the wire; the decoder converts them.
import Foundation

enum Wire {
    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = Wire.parseDate(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "not a date: \(s)"))
        }
        return d
    }()

    static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        e.dateEncodingStrategy = .iso8601 // RFC 3339, as Go reads it (a mute's until)
        return e
    }()

    nonisolated(unsafe) private static let withFraction: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    nonisolated(unsafe) private static let plain: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    /// RFC 3339 as Go writes it: fractional seconds and a zone offset, or neither.
    static func parseDate(_ s: String) -> Date? {
        withFraction.date(from: s) ?? plain.date(from: s)
    }

    /// A time as RFC 3339 with its milliseconds, for what is echoed back to an instance.
    static func stamp(_ d: Date) -> String { withFraction.string(from: d) }
}

/// One message on the app's WebSocket.
struct Frame: Decodable, Sendable {
    var type: String
    var id: String?
    var instance: String?
    var instances: [InstanceState]?
    var inst: InstanceState?
    /// On the instances frame: the tenant they belong to (this phone's).
    var tenantInfo: TenantInfo?
    var event: AgentEvent?
    var screen: Screen?
    var feed: Feed?
    var error: String?
}

/// What the relay knows of one flok: name, whether its link is up, its last snapshot.
/// The tenant this phone belongs to: the set of floks and phones that see each other on the relay.
struct TenantInfo: Decodable, Sendable, Equatable {
    var id: String
    var name: String
}

struct InstanceState: Decodable, Sendable, Identifiable {
    var name: String
    var online: Bool
    /// Offline because its link was switched off there (`flok link off`), not an outage.
    var off: Bool?
    var since: Date
    var version: String?
    var hostname: String?
    /// What the instance's link can do (`long-text`, `files`); an older flok sends none.
    var features: [String]?
    var snap: Snapshot?
    /// Forgotten on the relay (flok link forget): the app drops it from the list.
    var gone: Bool?

    var id: String { name }
    var switchedOff: Bool { !online && off == true }
    var agents: [Agent] { snap?.agents ?? [] }
    var unseen: Int { snap?.unseen ?? 0 }
    /// Whether an answer may be long and multi-line there (else at most 200 characters on one line).
    var takesLongText: Bool { features?.contains(Feature.longText) ?? false }
    /// Whether an answer may carry a file there.
    var takesFiles: Bool { features?.contains(Feature.files) ?? false }
    /// Whether a question form may be answered as choices there (else with keys on the screen).
    var takesForms: Bool { features?.contains(Feature.form) ?? false }
    /// Whether a line of a list on an agent's screen may be picked there.
    var takesPicks: Bool { features?.contains(Feature.menu) ?? false }
    /// Whether a subscription brings an agent's feed besides its screen.
    var sendsFeed: Bool { features?.contains(Feature.feed) ?? false }
    /// Whether it answers questions about an agent's session log.
    var answersLog: Bool { features?.contains(Feature.log) ?? false }

    enum Feature {
        static let longText = "long-text"
        static let files = "files"
        static let form = "form"
        static let feed = "feed"
        static let log = "log"
        static let menu = "menu"
    }
}

/// The sidebar's published view (snapshot.json), the parts the app shows.
struct Snapshot: Decodable, Sendable {
    var updatedAt: Date?
    var focus: Focus?
    var agents: [Agent]?
    var sessions: [Session]?
    var unseen: Int?
    var hosts: [Host]?
    var frontHost: String?
    var keepAwake: Bool?
}

struct Focus: Decodable, Sendable {
    var host: String?
    var sessionName: String?
    var paneId: String?
}

struct Session: Decodable, Sendable, Identifiable {
    var id: String
    var host: String?
    var name: String
    var rollup: String?
    var agents: Int
}

struct Host: Decodable, Sendable, Identifiable {
    var name: String
    var mode: String
    var state: String
    var detail: String?
    var agents: Int
    var pending: Int
    var front: Bool

    var id: String { name }
}

/// One agent pane.
struct Agent: Decodable, Sendable, Identifiable, Hashable {
    var paneId: String
    var host: String?
    var sessionId: String?
    var sessionName: String?
    var windowId: String?
    var name: String
    var kind: String?
    var state: AgentState
    var reason: String?
    /// The question form a blocked agent waits on (reason "question"), when the instance's hook
    /// saw it; nil on an older flok, or for a question the hooks did not report.
    var form: QuestionForm?
    /// What the tool it asks permission for wants to do, whole; nil on an older flok.
    var ask: String?
    var tool: String?
    var detail: String?
    var unseen: Int
    var stateSince: Date?
    var hasHooks: Bool?
    /// Its host's connection was lost: this is the last that was heard of it.
    var stale: Bool?

    /// The pane ref the relay addresses: "%12" here, "beta:%12" on the instance's remote host.
    var paneRef: String { PaneRef.compose(host: host, pane: paneId) }
    var id: String { paneRef }
    /// Waiting on a question form the phone can fill in.
    var asksForm: Bool { state == .blocked && reason == "question" && form != nil }
    /// Waits for a yes or no to a tool.
    var asksPermission: Bool { state == .blocked && PromptWords.isPermission(reason) }
    /// Finished with an error.
    var failed: Bool { state == .done && reason == "error" }
}

extension AnswerExpect {
    /// The agent as it is shown right now: taken when a button is drawn, sent when it is tapped.
    init(_ a: Agent) {
        state = a.state.rawValue
        reason = (a.reason ?? "").isEmpty ? nil : a.reason
        since = a.stateSince.flatMap { $0.timeIntervalSince1970 > 0 ? Wire.stamp($0) : nil } // Go's zero time is no time
    }
}

/// A question form an agent put up (Claude Code's AskUserQuestion) as the instance's hook saw
/// it: the phone renders it natively and answers it with a FormAnswerBody, which the instance
/// types into the agent's own form.
struct QuestionForm: Decodable, Sendable, Hashable {
    var questions: [FormQuestion]
}

struct FormQuestion: Decodable, Sendable, Hashable {
    var header: String?
    var text: String
    var options: [FormOption]
    /// Several options may be picked; one otherwise.
    var multi: Bool?

    var isMulti: Bool { multi ?? false }
}

struct FormOption: Decodable, Sendable, Hashable {
    var label: String
    var description: String?
}

enum AgentState: String, Decodable, Sendable {
    case working, blocked, paused, done, idle, unknown

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = AgentState(rawValue: raw) ?? .unknown
    }

    /// Attention order, as the sidebar's priority sort: who needs you first.
    var priority: Int {
        switch self {
        case .blocked: 0
        case .done: 1
        case .working: 2
        case .paused: 3
        case .idle: 4
        case .unknown: 5
        }
    }
}

/// A transition the instance announced: an agent needs the user, finished, or failed.
struct AgentEvent: Decodable, Sendable, Identifiable {
    var pane: String
    var host: String?
    var agent: String
    var kind: String
    var reason: String?
    var at: Date

    var id: String { "\(pane) \(at.timeIntervalSince1970)" }
}

struct Screen: Decodable, Sendable {
    var pane: String
    var text: String
    var suggest: String? // what the agent proposes to say next (Claude Code's dim words); an older flok or relay sends none
    var menu: AgentMenu? // the list it shows, to pick a line of
}

/// A list an agent draws on its screen to pick a line from: a permission's choices, a plan to
/// approve, /model. The instance reads it from the screen and takes a MenuPick for it.
struct AgentMenu: Decodable, Sendable, Hashable {
    struct Option: Decodable, Sendable, Hashable {
        var label: String
        var detail: String?
        var current: Bool?
    }
    var title: String
    var text: String?
    var options: [Option]
    var cursor: Int

    func pick(_ i: Int) -> MenuPick { MenuPick(title: title, labels: options.map(\.label), option: i) }
}

/// One line of a menu, with the menu it was seen in: the instance presses nothing when another
/// one is on the screen by then.
struct MenuPick: Encodable, Sendable, Equatable {
    var title: String
    var labels: [String]
    var option: Int
}

/// One entry of an agent's feed: what the user typed (`prompt`), what the agent wrote (`text`,
/// markdown), a tool call in a line (`tool`, with the tool's name), pictures it sent (`images`),
/// or a word about the session (`note`). Nothing else of a tool's input or output.
struct FeedItem: Decodable, Sendable, Identifiable, Equatable {
    var id: String
    var kind: String
    var at: Date?
    var text: String
    var tool: String?
    /// A prompt another agent sent: its name. Nil for the user's own.
    var from: String?
    /// Pictures the agent sent, `text` their caption; each is fetched by this item's id.
    var images: [SentImage]?

    enum Kind {
        static let prompt = "prompt"
        static let text = "text"
        static let tool = "tool"
        static let note = "note"
        static let images = "images"
    }
}

struct SentImage: Decodable, Sendable, Equatable {
    var name: String
}

/// A pane's feed as it travels: a `reset` carries the items so far and replaces what the app
/// has, a frame without it adds to them; `note` says why there is none (an agent without a
/// transcript, a host whose flok is older).
struct Feed: Decodable, Sendable {
    var pane: String
    var reset: Bool?
    var note: String?
    var items: [FeedItem]?
}

enum PaneRef {
    /// "%12" for the instance's own tmux, "beta:%12" for a pane on its remote host beta.
    static func compose(host: String?, pane: String) -> String {
        guard let host, !host.isEmpty else { return pane }
        return "\(host):\(pane)"
    }

    /// The host of a ref: "beta" of "beta:%12", nil for the instance's own.
    static func host(_ ref: String) -> String? {
        guard let i = ref.lastIndex(of: ":"), i != ref.startIndex else { return nil }
        return String(ref[..<i])
    }
}

/// What the app sends: an answer, a seen mark, a subscription (JSON bodies, snake_case).
struct AnswerBody: Encodable, Sendable {
    var instance: String
    var pane: String
    var text: String?
    var keys: [String]?
    var files: [AttachedFile]?
    /// The agent's question form answered; on its own, without text, keys or files.
    var form: FormAnswerBody?
    /// A line of the list on the agent's screen; on its own as well.
    var pick: MenuPick?
    /// What the user saw when they answered; the instance refuses it when the agent moved on.
    var expect: AnswerExpect?
    /// A text and Enter into a permission prompt, meant: Enter takes the highlighted choice.
    var force: Bool?

    init(instance: String, pane: String, text: String? = nil, keys: [String]? = nil, files: [AttachedFile] = [], form: FormAnswerBody? = nil,
         pick: MenuPick? = nil, expect: AnswerExpect? = nil, force: Bool = false) {
        self.instance = instance
        self.pane = pane
        self.text = text?.isEmpty == false ? text : nil
        self.keys = keys?.isEmpty == false ? keys : nil
        self.files = files.isEmpty ? nil : files
        self.form = form
        self.pick = pick
        self.expect = expect
        self.force = force ? true : nil
    }
}

/// A question form answered: one choice per question, in the form's order. The instance drives
/// the agent's form with it key by key, so the agent sees what the keyboard would have typed.
struct FormAnswerBody: Encodable, Sendable, Equatable {
    var answers: [FormChoice]
}

/// One question's answer: the options picked (indexes into the question's options) and/or
/// words of the user's own, typed into the form's "Type something" row.
struct FormChoice: Encodable, Sendable, Equatable {
    var selected: [Int]?
    var other: String?
}

/// The longest text an instance without the long-text feature takes, on one line.
let shortAnswerLimit = 200

struct SeenBody: Encodable, Sendable {
    var instance: String
    var pane: String
}

struct SubscribeFrame: Encodable, Sendable {
    var type = "subscribe"
    var instance: String
    var pane: String
    var on: Bool
}
