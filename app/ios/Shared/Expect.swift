// What an answer says besides its keys: which prompt it is for (AnswerExpect, checked by the
// instance before anything is typed); and the words for a prompt. Shared by everything that
// answers: the app, the notification's actions and card, the share sheet.
import Foundation

/// What the user saw when they answered: the agent's state, why, and since when, exactly as the
/// snapshot or the push gave them. The instance refuses an answer to a prompt that is gone.
struct AnswerExpect: Codable, Hashable, Sendable {
    var state: String
    var reason: String?
    var since: String? // RFC 3339, with the fraction where it is known

    var isBlocked: Bool { state == "blocked" }
    /// Waits for a yes or no: Enter after a text would take the highlighted Yes.
    var isPermission: Bool { isBlocked && PromptWords.isPermission(reason) }
}

/// The words for a blocked agent, the same in the list, the header, the card, the share sheet and
/// the pushes.
enum PromptWords {
    static func isPermission(_ reason: String?) -> Bool {
        reason == "permission" || (reason?.hasPrefix("permission:") ?? false)
    }

    /// The tool a permission is asked for: "Bash" of permission:Bash.
    static func tool(_ reason: String?) -> String? {
        guard let reason, reason.hasPrefix("permission:") else { return nil }
        let name = String(reason.dropFirst("permission:".count))
        return name.isEmpty ? nil : name
    }

    /// "wants to run Bash": what a blocked agent wants, word for word as the relay's pushes and
    /// activities say it (needsYou in relay/live.go).
    static func blocked(_ reason: String?) -> String {
        if let tool = tool(reason) { return (tool.lowercased() == "bash" ? "wants to run " : "wants to use ") + tool }
        if isPermission(reason) { return "needs a permission" }
        guard let reason, !reason.isEmpty else { return "needs you" }
        return "needs you: " + reason
    }
}
