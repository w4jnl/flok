// What became of an answer that did not simply arrive. "Not sent" can be tried again; "not
// confirmed" may have been typed already, so nothing repeats it without asking.
import Foundation

/// Why an answer did not go through, in words for the user.
enum SendFailure: Equatable, Sendable {
    /// It did not happen; the message says why.
    case notSent(String)
    /// It was handed over, but nobody said it was typed: sending it again may type it twice.
    case unconfirmed

    init(_ error: Error) {
        switch error {
        case RelayError.unconfirmed:
            self = .unconfirmed
        case RelayError.http(401, _):
            self = .notSent("this phone is no longer paired")
        case let e as URLError where e.code == .timedOut || e.code == .networkConnectionLost:
            self = .unconfirmed // it may have left before the connection went
        case let e as URLError where e.code == .notConnectedToInternet || e.code == .cannotConnectToHost || e.code == .cannotFindHost:
            self = .notSent("the relay cannot be reached")
        default:
            var why = error.localizedDescription
            if why.lowercased().hasPrefix("not sent: ") { why = String(why.dropFirst("not sent: ".count)) } // the instance says it too
            self = .notSent(why)
        }
    }

    var text: String {
        switch self {
        case .notSent(let why): "Not sent: " + why
        case .unconfirmed: "Sent, not confirmed. Look at the agent before you send it again."
        }
    }
}
