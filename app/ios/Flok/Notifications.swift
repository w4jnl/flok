// Pushes: the categories with their lock-screen actions, the APNs token handed to the relay,
// and what a tapped action does. Approve and Deny answer the agent through the relay's HTTP
// API without opening the app, Mute 1 h silences the agent in the settings the relay filters
// with; a plain tap opens the pane. The expanded view is the content extension's.
import Foundation
import Observation
import UIKit
import UserNotifications

enum NotificationAction: String, CaseIterable {
    case approve = "APPROVE"
    case deny = "DENY"
    case reply = "REPLY"
    case seen = "SEEN"
    case mute = "MUTE_1H"

    /// What the action types: Enter takes the highlighted choice of a permission prompt (Yes),
    /// Escape dismisses it (No); a reply is its text, then Enter, so a permission has none.
    var keys: [String]? {
        switch self {
        case .approve, .reply: ["Enter"]
        case .deny: ["Escape"]
        case .seen, .mute: nil
        }
    }
}

enum NotificationCategory: String, CaseIterable {
    case permission = "FLOK_PERMISSION"
    case question = "FLOK_QUESTION"
    case done = "FLOK_DONE"

    var actions: [UNNotificationAction] {
        let mute = UNNotificationAction(identifier: NotificationAction.mute.rawValue, title: "Mute 1 h", options: [], icon: UNNotificationActionIcon(systemImageName: "bell.slash"))
        // Reply opens the system's text field on the Lock Screen (with the keyboard's dictation;
        // an Apple Watch dictates it too) and types it into the pane, then Enter.
        let reply = UNTextInputNotificationAction(identifier: NotificationAction.reply.rawValue, title: "Reply…", options: [.authenticationRequired],
                                                  icon: UNNotificationActionIcon(systemImageName: "arrowshape.turn.up.left"),
                                                  textInputButtonTitle: "Send", textInputPlaceholder: "typed into the agent, then Enter")
        switch self {
        case .permission:
            return [UNNotificationAction(identifier: NotificationAction.approve.rawValue, title: "Approve", options: [.authenticationRequired], icon: UNNotificationActionIcon(systemImageName: "checkmark")),
                    UNNotificationAction(identifier: NotificationAction.deny.rawValue, title: "Deny", options: [.authenticationRequired, .destructive], icon: UNNotificationActionIcon(systemImageName: "xmark")),
                    mute] // no Reply: Enter after its words would approve what they refuse
        case .question:
            return [reply, mute]
        case .done:
            return [reply, UNNotificationAction(identifier: NotificationAction.seen.rawValue, title: "Mark seen", options: [], icon: UNNotificationActionIcon(systemImageName: "eye")), mute]
        }
    }

    static var all: Set<UNNotificationCategory> {
        Set(allCases.map { UNNotificationCategory(identifier: $0.rawValue, actions: $0.actions, intentIdentifiers: [], options: []) })
    }
}

/// The notice for an action that did not go through: nobody looks at the app then, so it has to
/// come to them.
enum NotSentNotice {
    static let prefix = "notsent:"

    static func words(_ push: PushPayload, _ failure: SendFailure) -> (title: String, body: String) {
        let who = push.agent.isEmpty ? push.pane : push.agent
        switch failure {
        case .notSent(let why): return ("Not sent to \(who)", why.prefix(1).uppercased() + why.dropFirst() + ".")
        case .unconfirmed: return ("Not confirmed by \(who)", "The answer went out, but nothing came back. Look at the agent before you answer again.")
        }
    }

    static func identifier(_ key: String) -> String { prefix + key }
}

@MainActor
@Observable
final class Notifications: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notifications()

    @ObservationIgnored var relay: Relay?
    private(set) var authorization: UNAuthorizationStatus = .notDetermined
    private(set) var apnsToken: String?
    private(set) var lastError: String?

    func setup() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.setNotificationCategories(NotificationCategory.all)
        Task { await refreshAuthorization() }
    }

    func refreshAuthorization() async {
        authorization = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        if authorization == .authorized {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    /// Asks once; then registers with APNs, whose token goes to the relay.
    func enable() async {
        let center = UNUserNotificationCenter.current()
        _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
        await refreshAuthorization()
    }

    func didRegister(deviceToken: Data) {
        let hex = deviceToken.map { String(format: "%02x", $0) }.joined()
        apnsToken = hex
        lastError = nil
        Task { await registerIfNeeded() }
    }

    func didFail(_ error: Error) {
        lastError = error.localizedDescription
    }

    /// Hands the APNs token to the relay once per relay and token.
    func registerIfNeeded() async {
        guard let relay, let apnsToken, relay.settings.isConfigured else { return }
        if relay.settings.registered == "\(relay.settings.relayURL)|\(apnsToken)" { return }
        do {
            try await relay.registerDevice(apnsToken: apnsToken)
        } catch {
            lastError = "registering with the relay: \(error.localizedDescription)"
        }
    }

    var isRegistered: Bool {
        guard let relay, let apnsToken else { return false }
        return relay.settings.registered == "\(relay.settings.relayURL)|\(apnsToken)"
    }

    // MARK: delegate

    // The completion-handler forms on purpose: UIKit asserts that the handler runs on the main
    // thread, and the async forms of these methods call it from the concurrency pool (a tapped
    // notification aborted the app in -[UIApplication _performBlockAfterCATransactionCommitSynchronizes:]).

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                            withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .sound, .badge, .list])
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                            withCompletionHandler completionHandler: @escaping () -> Void) {
        let push = PushPayload(response.notification.request.content.userInfo)
        let action = response.actionIdentifier
        let text = (response as? UNTextInputNotificationResponse)?.userText
        let done = MainThreadCallback(completionHandler)
        Task { @MainActor in
            // An action from the lock screen runs in the background: iOS keeps the app alive
            // until the handler is called, so it is called once the answer went out.
            await Notifications.shared.perform(action: action, push: push, text: text)
            done.call()
        }
    }

    /// Removes the delivered notifications of agents not in `waiting` ("<instance>:<pane>"), for
    /// the instances in `judged` (nil: all): from the live view while the app runs, from the
    /// relay's silent sync push while it does not.
    nonisolated static func clearDelivered(waiting: Set<String>, judged: Set<String>?) async {
        let center = UNUserNotificationCenter.current()
        let gone: [String] = await withCheckedContinuation { done in
            center.getDeliveredNotifications { list in
                done.resume(returning: list.compactMap { n in
                    guard let p = PushPayload(n.request.content.userInfo), !n.request.identifier.hasPrefix(NotSentNotice.prefix) else { return nil }
                    if let judged, !judged.contains(p.instance) { return nil }
                    return waiting.contains(p.key) ? nil : n.request.identifier
                })
            }
        }
        if !gone.isEmpty {
            center.removeDeliveredNotifications(withIdentifiers: gone)
        }
    }

    /// The relay's silent sync push: what still waits and the badge.
    func sync(waiting: [String], badge: Int?) async {
        await Notifications.clearDelivered(waiting: Set(waiting), judged: nil)
        if let badge {
            try? await UNUserNotificationCenter.current().setBadgeCount(badge)
        }
    }

    /// Tells the user that a lock-screen action did not reach the agent; a tap opens it.
    private func tellNotSent(_ push: PushPayload, _ failure: SendFailure) async {
        let c = UNMutableNotificationContent()
        (c.title, c.body) = NotSentNotice.words(push, failure)
        c.subtitle = push.place
        c.sound = .default
        c.interruptionLevel = push.wantsYou ? .timeSensitive : .active
        c.threadIdentifier = push.instance
        c.userInfo = ["instance": push.instance, "pane": push.pane, "agent": push.agent, "host": push.host, "session": push.session, "kind": push.kind, "reason": push.reason]
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: NotSentNotice.identifier(push.key), content: c, trigger: nil))
    }

    /// The agent is on screen: its notice has done its work.
    func opened(_ t: Target) {
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: [NotSentNotice.identifier(t.instance + ":" + t.pane)])
    }

    func perform(action: String, push: PushPayload?, text: String? = nil) async {
        guard let push, let relay else { return }
        relay.settings.rereadKeychain() // the push may have started the app before the first unlock
        let target = Target(instance: push.instance, pane: push.pane)
        switch NotificationAction(rawValue: action) {
        case .approve, .deny, .reply:
            let keys = NotificationAction(rawValue: action)!.keys
            let typed = text?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if action == NotificationAction.reply.rawValue && typed.isEmpty { return }
            do {
                try await relay.answer(target, text: typed.isEmpty ? nil : typed, keys: keys, expect: push.expect)
                try? await relay.markSeen(target) // answering is looking at it
            } catch {
                let failure = SendFailure(error)
                if !typed.isEmpty, relay.drafts[target].isBlank { // the words wait in the agent's reply field
                    relay.drafts[target] = Draft(text: typed, began: push.expect, failure: failure)
                }
                await tellNotSent(push, failure)
            }
        case .seen:
            do { try await relay.markSeen(target) } catch { lastError = error.localizedDescription }
        case .mute:
            guard !push.agent.isEmpty else { return }
            await relay.updatePrefsNow { $0.mute(instance: push.instance, host: push.host, agent: push.agent, until: .now.addingTimeInterval(3600)) }
        case nil: // the notification itself, or Open
            relay.remember(push.agent, for: target)
            relay.pendingOpen = target
        }
    }
}

/// Carries a UIKit completion handler into a main-actor task; it is only ever called there.
struct MainThreadCallback: @unchecked Sendable {
    let body: () -> Void
    init(_ body: @escaping () -> Void) { self.body = body }
    @MainActor func call() { body() }
}
