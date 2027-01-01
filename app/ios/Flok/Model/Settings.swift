// What the app remembers: the relay, the device token, the screen font, the notification
// settings. The simulator can be pointed at a relay without touching the UI: `simctl launch …
// nl.w4j.flok -relayURL https://… -deviceToken …` (launch arguments land in UserDefaults). The
// relay's address and the token are mirrored into the shared keychain group for the expanded
// notification.
import Foundation
import Observation

@MainActor
@Observable
final class Settings {
    static let shared = Settings()

    var relayURL: String { didSet { defaults.set(relayURL, forKey: "relayURL"); Keychain.set(relayURL, for: "relayURL") } }
    var deviceToken: String { didSet { Keychain.set(deviceToken, for: "deviceToken") } }
    var fontSize: Double { didSet { defaults.set(fontSize, forKey: "fontSize") } }
    var wrapLines: Bool { didSet { defaults.set(wrapLines, forKey: "wrapLines") } }
    /// An agent opens on its screen rather than its feed (the feed when it has one, else the screen).
    var openOnScreen: Bool { didSet { defaults.set(openOnScreen, forKey: "openOnScreen") } }
    /// The feed/screen switch as the user last set it, per agent (`Target.key` → "feed" |
    /// "log" | "screen"), so an agent opens the way it was left; newest last, the last `keptPanes` kept.
    private(set) var paneChoices: [PaneChoice] { didSet { defaults.set(try? JSONEncoder().encode(paneChoices), forKey: "paneChoices") } }
    static let keptPanes = 200
    /// Voice: tidy the dictated text with the on-device model, send it as soon as listening
    /// stops, the language it listens in ("" = the phone's) and the languages the
    /// microphone's menu offers (locale identifiers; empty = the one it listens in alone).
    var voiceCleanup: Bool { didSet { defaults.set(voiceCleanup, forKey: "voiceCleanup") } }
    var voiceSendOnRelease: Bool { didSet { defaults.set(voiceSendOnRelease, forKey: "voiceSendOnRelease") } }
    var voiceLocale: String { didSet { defaults.set(voiceLocale, forKey: "voiceLocale") } }
    var voiceLanguages: [String] { didSet { defaults.set(voiceLanguages, forKey: "voiceLanguages") } }
    /// "<relay>|<apns token>" of the last device registration, so it is not repeated at every start.
    var registered: String? { didSet { defaults.set(registered, forKey: "registered") } }
    /// The pairing this phone's key came from (flok phone pair); nil when a device token was typed.
    var pairedPhoneID: String? { didSet { defaults.set(pairedPhoneID, forKey: "pairedPhoneID") } }
    var pairedPhoneName: String? { didSet { defaults.set(pairedPhoneName, forKey: "pairedPhoneName") } }
    /// The tenant the pairing put this phone in (the floks it sees); nil before the relay said.
    var pairedTenant: String? { didSet { defaults.set(pairedTenant, forKey: "pairedTenant") } }
    /// What this phone wants pushed; Relay.updatePrefs changes it and tells the relay.
    var notificationPrefs: NotificationPrefs {
        didSet { defaults.set(try? JSONEncoder().encode(notificationPrefs), forKey: "notificationPrefs") }
    }
    /// The app lock (Settings › Privacy): Face ID before the app shows anything after it was away
    /// longer than the grace, and on a cold start when lockOnLaunch. LockGate applies them.
    var lockEnabled: Bool { didSet { defaults.set(lockEnabled, forKey: "lockEnabled") } }
    var lockGraceSeconds: Double { didSet { defaults.set(lockGraceSeconds, forKey: "lockGraceSeconds") } }
    var lockOnLaunch: Bool { didSet { defaults.set(lockOnLaunch, forKey: "lockOnLaunch") } }
    /// Agent names and screens redacted on the Lock Screen until the phone is unlocked; in the
    /// keychain group, where the Live Activity and the notification card read it.
    var hideDetailsLocked: Bool { didSet { Privacy.setHideDetails(hideDetailsLocked) } }

    private let defaults = UserDefaults.standard

    init() {
        relayURL = defaults.string(forKey: "relayURL") ?? ""
        // -deviceToken on the command line (a scripted start) wins over the keychain's token
        let launched = defaults.volatileDomain(forName: UserDefaults.argumentDomain)["deviceToken"] as? String
        let start = Self.startToken(launched: launched, kept: Keychain.read("deviceToken"), old: defaults.string(forKey: "deviceToken"))
        deviceToken = start.token
        keychainRead = start.trust
        fontSize = defaults.object(forKey: "fontSize") as? Double ?? 11
        wrapLines = defaults.object(forKey: "wrapLines") as? Bool ?? true   // wrap until the user says otherwise
        openOnScreen = defaults.bool(forKey: "openOnScreen")
        paneChoices = defaults.data(forKey: "paneChoices").flatMap { try? JSONDecoder().decode([PaneChoice].self, from: $0) } ?? []
        voiceCleanup = defaults.object(forKey: "voiceCleanup") as? Bool ?? true
        voiceSendOnRelease = defaults.bool(forKey: "voiceSendOnRelease")
        voiceLocale = defaults.string(forKey: "voiceLocale") ?? ""
        voiceLanguages = defaults.stringArray(forKey: "voiceLanguages") ?? []
        registered = defaults.string(forKey: "registered")
        pairedPhoneID = defaults.string(forKey: "pairedPhoneID")
        pairedPhoneName = defaults.string(forKey: "pairedPhoneName")
        pairedTenant = defaults.string(forKey: "pairedTenant")
        notificationPrefs = defaults.data(forKey: "notificationPrefs").flatMap { try? JSONDecoder().decode(NotificationPrefs.self, from: $0) } ?? NotificationPrefs()
        lockEnabled = defaults.object(forKey: "lockEnabled") as? Bool ?? false
        lockGraceSeconds = defaults.object(forKey: "lockGraceSeconds") as? Double ?? LockPolicy.defaultGrace
        lockOnLaunch = defaults.object(forKey: "lockOnLaunch") as? Bool ?? true
        hideDetailsLocked = Privacy.hideDetails()
        // Saved again at every start: an item from a build before the shared keychain group moves
        // into it, and the extension finds the relay even when only the token was in the keychain.
        // Not while the keychain is shut (before the first unlock): the write would delete the
        // key it could not read, and the phone would have to pair again.
        if keychainRead {
            Keychain.set(deviceToken, for: "deviceToken")
            Keychain.set(relayURL, for: "relayURL")
        }
    }

    /// Whether the start read the keychain; false in a launch before the phone's first unlock,
    /// when the token is not known yet and nothing may be written over it.
    private(set) var keychainRead: Bool

    /// The token to start with and whether the keychain answered: a launch argument first, else
    /// the keychain's item, else (nothing kept there) the one a build before the keychain left in
    /// the defaults; a keychain that cannot be read now leaves the token unknown, not gone.
    nonisolated static func startToken(launched: String?, kept: Keychain.Read, old: String?) -> (token: String, trust: Bool) {
        switch kept {
        case .found(let t): (launched ?? t, true)
        case .missing: (launched ?? old ?? "", true)
        case .locked: (launched ?? "", false)
        }
    }

    /// The phone was unlocked since a start that could not read the keychain: the token now.
    func rereadKeychain() {
        guard !keychainRead else { return }
        switch Keychain.read("deviceToken") {
        case .found(let t):
            keychainRead = true
            if deviceToken.isEmpty { deviceToken = t }
            rereadDefaults()
        case .missing:
            keychainRead = true
        case .locked:
            break
        }
    }

    /// The preferences are as unreadable as the keychain before the first unlock, and came out
    /// empty: what the relay needs to know this phone by is read again.
    private func rereadDefaults() {
        if relayURL.isEmpty, let url = defaults.string(forKey: "relayURL") ?? Keychain.get("relayURL") { relayURL = url }
        if registered == nil, let r = defaults.string(forKey: "registered") { registered = r }
        if pairedPhoneID == nil, let id = defaults.string(forKey: "pairedPhoneID") { pairedPhoneID = id }
        if pairedPhoneName == nil, let n = defaults.string(forKey: "pairedPhoneName") { pairedPhoneName = n }
        if pairedTenant == nil, let t = defaults.string(forKey: "pairedTenant") { pairedTenant = t }
        if notificationPrefs == NotificationPrefs(), let d = defaults.data(forKey: "notificationPrefs"),
           let p = try? JSONDecoder().decode(NotificationPrefs.self, from: d) { notificationPrefs = p }
    }

    /// The switch as last set for this agent, nil when never touched.
    func pane(for key: String) -> String? { paneChoices.last(where: { $0.key == key })?.pane }

    /// Remembers the switch for this agent; nil forgets it.
    func setPane(_ pane: String?, for key: String) {
        var kept = paneChoices.filter { $0.key != key }
        if let pane { kept.append(PaneChoice(key: key, pane: pane)) }
        if kept.count > Self.keptPanes { kept.removeFirst(kept.count - Self.keptPanes) }
        paneChoices = kept
    }

    var isConfigured: Bool { baseURL != nil && !deviceToken.isEmpty }
    var baseURL: URL? { RelayURL.base(relayURL) }
    var lockGrace: LockGrace { LockGrace(seconds: lockGraceSeconds) }
}

/// One agent's remembered switch: which pane it opens on.
struct PaneChoice: Codable, Equatable, Sendable {
    var key: String  // Target.key: "<instance>|<pane ref>"
    var pane: String // AgentPane's raw value: feed | log | screen
}
