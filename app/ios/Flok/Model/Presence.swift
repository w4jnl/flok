// What the app may claim about an agent and about its own connection, as pure decisions: is the
// agent there, gone or out of reach; is what is on screen the present; what does a permission
// prompt ask. The views only draw them.
import Foundation

/// Where a target stands in what the relay sent.
enum Presence: Equatable, Sendable {
    /// Nothing heard yet that would say.
    case loading
    case here
    /// The instance is there, the remote host the agent lives on is not.
    case hostAway(String)
    /// The instance's view no longer holds it: it ended, or its pane closed.
    case ended
    /// The instance is offline and never sent its view (a flok that joined and is not up).
    case offline(String)
    /// The relay knows no such instance (any more).
    case noInstance(String)

    static func of(_ t: Target, in instances: [InstanceState], heard: Bool) -> Presence {
        guard let inst = instances.first(where: { $0.name == t.instance }) else { return heard ? .noInstance(t.instance) : .loading }
        guard let snap = inst.snap else { return inst.online ? .loading : .offline(inst.name) }
        if inst.agents.contains(where: { $0.paneRef == t.pane }) { return .here }
        if let name = PaneRef.host(t.pane), let h = snap.hosts?.first(where: { $0.name == name }), !["connected", "stale"].contains(h.state) {
            return .hostAway(name)
        }
        return .ended
    }

    var title: String {
        switch self {
        case .loading, .here: ""
        case .hostAway(let h): "\(h) is not connected"
        case .offline(let i): "\(i) is offline"
        case .ended: "This agent has ended"
        case .noInstance(let i): "\(i) is not on the relay"
        }
    }

    var detail: String {
        switch self {
        case .loading, .here: ""
        case .hostAway: "The agent shows up again when its host is back."
        case .offline: "Its agents show up here when it links again."
        case .ended: "Its pane closed, or the agent was quit."
        case .noInstance: "That flok was forgotten, or never linked in."
        }
    }
}

/// The strip under the title while what is shown is not the present.
struct ConnectionStrip: Equatable, Sendable {
    var text: String
    /// Pairing again is the way back.
    var pair = false

    static func of(_ state: Relay.State, live: Bool, heard: Date?, now: Date = .now) -> ConnectionStrip? {
        switch state {
        case .off, .connected: return nil
        case .forgotten: return ConnectionStrip(text: "This phone is no longer paired", pair: true)
        case .connecting, .failed: break
        }
        guard let heard else {
            if case .failed(let why) = state { return ConnectionStrip(text: "Not connected · \(why)") }
            return ConnectionStrip(text: "Connecting…")
        }
        if live { return nil } // a moment's reconnect, as at every return to the app
        let sameDay = Calendar.current.isDate(heard, inSameDayAs: now)
        return ConnectionStrip(text: "Not connected · last update " + heard.formatted(date: sameDay ? .omitted : .abbreviated, time: .shortened))
    }
}

/// What a permission prompt asks, for the banner over the agent's screen.
struct PermissionPrompt: Equatable, Sendable {
    var title: String
    var detail: String?
    /// The instance shortens long commands: the whole one is only on the screen.
    var cut: Bool
    var expect: AnswerExpect

    init?(_ a: Agent) {
        guard a.asksPermission else { return nil }
        title = PromptWords.blocked(a.reason).prefix(1).uppercased() + PromptWords.blocked(a.reason).dropFirst()
        // An older flok sends the last tool's detail only: another tool may have started since the
        // prompt, and its command must not stand next to Approve.
        let own = a.tool.map { a.reason == "permission:" + $0 } ?? false
        let words = a.ask ?? (own ? a.detail : nil) ?? ""
        detail = words.isEmpty ? nil : words
        cut = detail?.hasSuffix("…") ?? false
        expect = AnswerExpect(a)
    }

    static let approve = ["Enter"] // the highlighted choice, Yes
    static let deny = ["Escape"]
}

/// Whether the row of raw keys stands over the reply field. The app has buttons of its own for
/// what it can read (a permission, a question form); the keys are for the rest.
enum KeysChooser {
    /// The user's Keys button, else only while the agent waits on something without such
    /// buttons, or flok cannot tell what it does.
    static func pick(choice: Bool?, agent a: Agent?, takesForms: Bool, menu: Bool = false) -> Bool {
        if let choice { return choice }
        guard let a, !menu else { return false } // its lines are buttons
        switch a.state {
        case .blocked: return !a.asksPermission && !(a.asksForm && takesForms)
        case .unknown: return true
        default: return false
        }
    }
}

/// The agent's own proposal for the next prompt, as a button over the reply field.
enum Suggestion {
    /// Only while the agent waits for a prompt and nothing is written: a tap fills the field, and
    /// it goes out like words typed there.
    static func offered(_ words: String?, agent a: Agent?, live: Bool, draft: Draft) -> String? {
        guard live, let a, a.state != .working, a.state != .blocked, !draft.hasContent, !draft.sending else { return nil }
        guard let words = words?.trimmingCharacters(in: .whitespacesAndNewlines), !words.isEmpty else { return nil }
        return words
    }
}

/// Which view an agent opens on.
enum PaneChooser {
    /// The user's switch during this visit, else the screen while a permission is asked (the
    /// feed leaves the command out), else what they chose here before, else the setting.
    static func pick(hasFeed: Bool, hasLog: Bool = false, thisVisit: AgentPane?, askedAtOpen: Bool, remembered: AgentPane?, openOnScreen: Bool) -> AgentPane {
        if !hasFeed { return .screen }
        let there = { (p: AgentPane?) in p == .log && !hasLog ? nil : p } // an older flok has no log
        if let p = there(thisVisit) { return p }
        if askedAtOpen { return .screen }
        return there(remembered) ?? (openOnScreen ? .screen : .feed)
    }
}
