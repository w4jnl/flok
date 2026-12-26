// Which agent the share sheet offers first, and why a chosen one cannot take the shared things:
// pure, so the rule that a share never answers a prompt is testable.
import Foundation

enum ShareChoice {
    struct Pick: Hashable, Sendable {
        var instance: String
        var pane: String
    }

    /// The agent to start with: the one most likely meant, never one that waits on a prompt,
    /// since what is shared goes with Enter and would answer it.
    static func preselect(_ instances: [InstanceState]) -> Pick? {
        let all = instances.filter(\.online).flatMap { inst in inst.agents.map { (inst.name, $0) } }
            .filter { $0.1.state != .blocked && $0.1.stale != true }
        return all.min { $0.1.state.priority < $1.1.state.priority }.map { Pick(instance: $0.0, pane: $0.1.paneRef) }
    }

    /// Why this cannot go to that agent as it is; nil when it can.
    static func problem(_ inst: InstanceState, _ a: Agent?, text: String, files: Int) -> String? {
        if !inst.online { return "\(inst.name) is offline" }
        if let a {
            if a.stale == true { return "\(a.name) is not connected right now" }
            if a.asksPermission { return "\(a.name) waits for a permission, and what you send would approve it. Answer that in flok first." }
        }
        if files > 0 && !inst.takesFiles { return "flok on \(inst.name) is too old for files: update it there" }
        if !inst.takesLongText, text.contains("\n") || text.unicodeScalars.count > shortAnswerLimit {
            return "flok on \(inst.name) takes at most \(shortAnswerLimit) characters on one line: update it there"
        }
        return nil
    }
}
