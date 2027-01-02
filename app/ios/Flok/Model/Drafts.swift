// What the user is writing to each agent, kept until the agent has it: a failed send, another
// agent opened from a push, or a visit to the list costs no words and no pictures. In memory
// only. The decisions (what a send must ask first, what is left after one) are pure.
import Foundation
import Observation

struct Draft: Equatable, Sendable {
    var text = ""
    var files: [AttachedFile] = []
    /// What the agent showed when the draft was begun: what the words are an answer to.
    var began: AnswerExpect?
    var sending = false
    /// Why the last send of it did not go through; stays until the next try or a dismissal.
    var failure: SendFailure?

    var hasContent: Bool { !text.isEmpty || !files.isEmpty }
    var isBlank: Bool { !hasContent && !sending && failure == nil }

    /// Changes the text; the first words fix what they answer.
    mutating func write(_ new: String, seeing: AnswerExpect?) {
        let was = hasContent
        text = new
        settle(was: was, seeing: seeing)
    }

    mutating func attach(_ file: AttachedFile, seeing: AnswerExpect?) {
        let was = hasContent
        files.append(file)
        settle(was: was, seeing: seeing)
    }

    mutating func detach(_ i: Int) {
        guard files.indices.contains(i) else { return }
        files.remove(at: i)
        settle(was: true, seeing: nil)
    }

    private mutating func settle(was: Bool, seeing: AnswerExpect?) {
        if !hasContent {
            began = nil
            failure = nil
        } else if !was {
            began = seeing
        }
    }

    /// The draft arrived: what was sent goes, words added meanwhile stay.
    mutating func arrived(text sent: String, files sentFiles: [AttachedFile]) {
        sending = false
        failure = nil
        if text == sent { text = "" } else if !sent.isEmpty, text.hasPrefix(sent) { text = String(text.dropFirst(sent.count)).trimmingCharacters(in: .whitespacesAndNewlines) }
        files.removeAll { sentFiles.contains($0) }
        if !hasContent { began = nil }
    }
}

/// What a send has to ask before it goes.
enum SendCheck: Equatable, Sendable {
    case go
    /// The agent waits for a permission: Enter after the words takes the highlighted choice.
    case permission(tool: String?)
    /// The last try may have arrived.
    case again
    /// The prompt the words were begun for is gone, or one came up since.
    case moved

    static func of(_ d: Draft, seeing now: AnswerExpect?) -> SendCheck {
        if let now, now.isPermission { return .permission(tool: PromptWords.tool(now.reason)) }
        if d.failure == .unconfirmed { return .again }
        if let began = d.began, let now, began != now, began.isBlocked || now.isBlocked { return .moved }
        return .go
    }

    var question: String {
        switch self {
        case .go: ""
        case .permission: "This agent waits for a permission. Send anyway?"
        case .again: "The last try may have arrived. Send it again?"
        case .moved: "The agent moved on since you began writing. Send anyway?"
        }
    }

    var detail: String {
        switch self {
        case .permission(let tool): "Enter after your words takes the highlighted choice, which is usually Yes" + (tool.map { " to \($0)" } ?? "") + "."
        default: ""
        }
    }
}

enum Composer {
    /// Long enough for the full-screen editor to be worth offering.
    static func isLong(_ text: String) -> Bool { text.count > 120 || text.filter { $0 == "\n" }.count >= 2 }

    /// The field says Enter sends it, but a field that grows takes Return as a new line: the text
    /// without it when exactly that was typed, nil for any other change (a paste keeps its lines).
    static func returned(old: String, new: String) -> String? {
        guard new.count == old.count + 1, new.contains("\n") else { return nil }
        let a = Array(old), b = Array(new)
        let i = zip(a, b).prefix { $0 == $1 }.count
        guard b[i] == "\n", Array(b[(i + 1)...]) == Array(a[i...]) else { return nil }
        return old
    }

    /// Why an instance cannot take this text; nil when it can.
    static func problem(_ text: String, for inst: InstanceState?) -> String? {
        guard let inst, !inst.takesLongText, text.contains("\n") || text.unicodeScalars.count > shortAnswerLimit else { return nil }
        return "flok on \(inst.name) takes at most \(shortAnswerLimit) characters on one line: update it there"
    }
}

@MainActor
@Observable
final class Drafts {
    private var all: [Target: Draft] = [:]

    subscript(_ t: Target) -> Draft {
        get { all[t] ?? Draft() }
        set { all[t] = newValue.isBlank ? nil : newValue }
    }

    func removeAll() { all = [:] }
}
