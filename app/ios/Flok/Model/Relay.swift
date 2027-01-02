// The relay client: one WebSocket for the live view (instances, events, screens), HTTP for
// what the user does (answer, seen, device registration). Everything runs on the main actor;
// the socket's awaits suspend, nothing blocks.
import Foundation
import Network
import Observation
import OSLog
import UIKit
import UserNotifications

/// An agent pane on an instance, the app's navigation unit.
struct Target: Hashable, Sendable {
    var instance: String
    var pane: String // pane ref: %12, beta:%12

    /// The agent's key in what the phone remembers about it (the feed/screen switch).
    var key: String { instance + "|" + pane }
}

/// What the app holds of one agent's feed: the items in order (at most `keep`), and the
/// instance's word on why there are none, when there are none to come.
struct FeedState: Sendable, Equatable {
    static let keep = 300

    var items: [FeedItem] = []
    var note: String?

    /// Takes a frame: its items after the ones held (one sent twice counts once), its note.
    mutating func take(_ f: Feed) {
        if let note = f.note { self.note = note }
        for it in f.items ?? [] where !items.contains(where: { $0.id == it.id }) {
            items.append(it)
        }
        if items.count > Self.keep { items.removeFirst(items.count - Self.keep) }
    }

    /// Nothing to read here, and the instance said so: the screen is the view.
    var empty: Bool { items.isEmpty && note != nil }
}

struct EventRecord: Identifiable, Sendable {
    var instance: String
    var event: AgentEvent
    var id: String { instance + " " + event.id }
}

@MainActor
@Observable
final class Relay {
    enum State: Equatable {
        case off, connecting, connected
        case failed(String)
        /// The relay does not take this phone's key (flok phone forget there, or a wrong device
        /// token): pairing again is the way back, not a retry.
        case forgotten

        var label: String {
            switch self {
            case .off: "not configured"
            case .connecting: "connecting"
            case .connected: "connected"
            case .failed(let why): why
            case .forgotten: "no longer paired"
            }
        }
    }

    static let shared = Relay(settings: .shared)

    let settings: Settings
    private(set) var state: State = .off
    private(set) var instances: [InstanceState] = []
    private(set) var events: [EventRecord] = []
    private(set) var screens: [Target: String] = [:]
    /// What an agent proposes to say next, with its screen.
    private(set) var suggestions: [Target: String] = [:]
    /// The list an agent's screen shows, to pick from.
    private(set) var menus: [Target: AgentMenu] = [:]
    /// Each watched agent's feed: nil until the instance said anything about it.
    private(set) var feeds: [Target: FeedState] = [:]
    /// What the user is writing, per agent.
    let drafts = Drafts()
    /// Whether what is shown is the present: false once the connection has been away for more
    /// than a moment, and the views dim and stop their clocks.
    private(set) var live = false
    /// When the relay was last heard from (a frame, a pong): how old the picture is.
    private(set) var heardAt: Date?
    /// Whether the relay has sent its list since the app started or was paired.
    private(set) var listed = false
    /// The last known name of every agent seen, for one that is gone.
    @ObservationIgnored private(set) var names: [Target: String] = [:]
    /// Set by a notification tap: the view navigates there and clears it.
    var pendingOpen: Target?
    /// The last failure to hand the notification settings to the relay; nil once they got there.
    private(set) var prefsError: String?
    private var prefsSync: Task<Void, Never>?
    private var muteExpiry: Task<Void, Never>?

    private let socket: URLSession
    private let http: URLSession
    private let log = Logger(subsystem: "nl.w4j.flok", category: "relay")
    private var network: Task<Void, Never>?
    private var task: URLSessionWebSocketTask?
    private var generation = 0
    private var attempt = 0
    private var subscriptions: Set<Target> = []
    @ObservationIgnored private let pictures = Pictures()
    private var reconnect: Task<Void, Never>?

    init(settings: Settings) {
        self.settings = settings
        let ws = URLSessionConfiguration.default
        ws.timeoutIntervalForRequest = 20
        socket = URLSession(configuration: ws)
        // Never waitsForConnectivity here: a key tapped in a tunnel would sit in the session and
        // be typed minutes later into whatever the agent shows by then. Offline fails at once.
        let calls = URLSessionConfiguration.default
        calls.waitsForConnectivity = false
        calls.timeoutIntervalForRequest = 20
        calls.timeoutIntervalForResource = 90
        http = URLSession(configuration: calls)
    }

    var totalUnseen: Int { instances.reduce(0) { $0 + $1.unseen } }

    func agent(_ t: Target) -> (InstanceState, Agent)? {
        guard let inst = instances.first(where: { $0.name == t.instance }),
              let a = inst.agents.first(where: { $0.paneRef == t.pane }) else { return nil }
        return (inst, a)
    }

    func presence(_ t: Target) -> Presence { Presence.of(t, in: instances, heard: listed) }
    /// Whether an agent's state is what it is now: the relay, its instance and its host are there.
    func isLive(_ inst: InstanceState, _ a: Agent) -> Bool { live && inst.online && a.stale != true }
    func remember(_ name: String, for t: Target) { if !name.isEmpty { names[t] = name } }

    // MARK: connection

    /// Starts (or restarts) the live stream.
    func connect() {
        disconnect()
        guard settings.isConfigured, let base = settings.baseURL else {
            state = .off
            live = false
            return
        }
        generation += 1
        let gen = generation
        state = .connecting
        Task { await run(gen: gen, base: base) }
        Task { // a reconnect that takes longer than a moment: the picture is old by now
            try? await Task.sleep(for: .seconds(2))
            if generation == gen, state != .connected { live = false }
        }
        watchNetwork()
    }

    func disconnect() {
        generation += 1
        reconnect?.cancel()
        reconnect = nil
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
    }

    /// The network is back (or another one took over) while a retry waits: try at once.
    private func watchNetwork() {
        guard network == nil else { return }
        network = Task { [weak self] in
            for await path in NWPathMonitor() {
                guard let self else { return }
                if path.status == .satisfied, case .failed = self.state { self.connect() }
            }
        }
    }

    /// How often the socket is pinged, and how long an answer may take before it counts as dead.
    private static let pingEvery: Duration = .seconds(20)
    private static let pongWithin: Duration = .seconds(10)

    /// Pings, and drops a socket that no longer answers: after a network switch it stays open and
    /// silent for minutes. Dropping it makes receive throw, and the loop below reconnects.
    private func keepAlive(_ ws: URLSessionWebSocketTask, gen: Int) async {
        while !Task.isCancelled {
            try? await Task.sleep(for: Self.pingEvery)
            guard !Task.isCancelled, generation == gen else { return }
            let sent = Date.now
            ws.sendPing { [weak self] error in
                Task { @MainActor in
                    guard let self, self.generation == gen else { return }
                    if error == nil { self.heardAt = .now } else { ws.cancel(with: .abnormalClosure, reason: nil) }
                }
            }
            try? await Task.sleep(for: Self.pongWithin)
            guard !Task.isCancelled, generation == gen else { return }
            if (heardAt ?? .distantPast) < sent {
                log.notice("no answer to a ping: reconnecting")
                ws.cancel(with: .abnormalClosure, reason: nil)
                return
            }
        }
    }

    private func run(gen: Int, base: URL) async {
        var req = URLRequest(url: RelayURL.websocket(base))
        req.setValue("Bearer \(settings.deviceToken)", forHTTPHeaderField: "Authorization")
        let ws = socket.webSocketTask(with: req)
        ws.maximumMessageSize = 16 << 20
        task = ws
        ws.resume()
        let pinger = Task { [weak self] in await self?.keepAlive(ws, gen: gen) }
        defer { pinger.cancel() }
        var failure = "connection closed"
        var forgotten = false
        do {
            while generation == gen {
                let msg = try await ws.receive()
                guard generation == gen else { return }
                let data: Data
                switch msg {
                case .data(let d): data = d
                case .string(let s): data = Data(s.utf8)
                @unknown default: continue
                }
                heardAt = .now
                if state != .connected {
                    state = .connected
                    live = true
                    attempt = 0
                    for t in subscriptions { send(SubscribeFrame(instance: t.instance, pane: t.pane, on: true)) }
                }
                do {
                    handle(try Wire.decoder.decode(Frame.self, from: data))
                } catch { // a relay newer or older than this app: said, not swallowed; the type only, never the content
                    log.error("a frame of \(data.count) bytes cannot be read: \(Self.describe(error), privacy: .public)")
                }
            }
        } catch {
            let status = (ws.response as? HTTPURLResponse)?.statusCode
            let reason = ws.closeReason.map { String(decoding: $0, as: UTF8.self) } ?? ""
            if let status, status == 401 || status == 403 {
                forgotten = true // the relay does not take the key: forgotten there, or never one of its own
            } else if ws.closeCode == .policyViolation, reason.hasPrefix("forgotten") {
                forgotten = true // closed under us by flok phone forget
            } else if let status, status != 101 {
                failure = "relay answered \(status)"
            } else if let e = error as? URLError, e.code == .cannotConnectToHost || e.code == .cannotFindHost || e.code == .timedOut {
                failure = "the relay cannot be reached"
            } else if (error as? URLError)?.code == .notConnectedToInternet {
                failure = "no network"
            } else {
                failure = error.localizedDescription
            }
        }
        guard generation == gen else { return }
        task = nil
        live = false
        if forgotten { // no retry: the key is gone for good, the Pair button starts over
            state = .forgotten
            return
        }
        state = .failed(failure)
        let delay = min(30.0, pow(2.0, Double(min(attempt, 5))))
        attempt += 1
        reconnect = Task { [weak self] in
            try? await Task.sleep(for: .seconds(delay))
            guard !Task.isCancelled, let self, self.generation == gen else { return }
            self.connect()
        }
    }

    /// Where decoding stopped, without the value it stopped at.
    nonisolated static func describe(_ error: Error) -> String {
        func path(_ c: DecodingError.Context) -> String { c.codingPath.map(\.stringValue).joined(separator: ".") }
        switch error {
        case DecodingError.typeMismatch(let t, let c): return "not a \(t) at \(path(c))"
        case DecodingError.valueNotFound(let t, let c): return "no \(t) at \(path(c))"
        case DecodingError.keyNotFound(let k, let c): return "no \(k.stringValue) in \(path(c))"
        case DecodingError.dataCorrupted(let c): return "not readable at \(path(c))"
        default: return "not readable"
        }
    }

    /// Takes one frame of the stream (internal for the tests).
    func handle(_ f: Frame) {
        switch f.type {
        case "instances":
            listed = true
            instances = (f.instances ?? []).sorted { $0.name < $1.name }
            if let t = f.tenantInfo { settings.pairedTenant = t.name } // renamed on the relay since the pairing
            instances.forEach(noteNames)
            updateBadge()
        case "instance":
            guard let inst = f.inst else { return }
            noteNames(inst)
            if inst.gone == true { // forgotten on the relay: its agents go with it
                instances.removeAll { $0.name == inst.name }
                events.removeAll { $0.instance == inst.name }
            } else if let i = instances.firstIndex(where: { $0.name == inst.name }) {
                instances[i] = inst
            } else {
                instances.append(inst)
                instances.sort { $0.name < $1.name }
            }
            updateBadge()
        case "event":
            guard let ev = f.event, let name = f.instance else { return }
            events.insert(EventRecord(instance: name, event: ev), at: 0)
            if events.count > 100 { events.removeLast(events.count - 100) }
        case "screen":
            guard let sc = f.screen, let name = f.instance else { return }
            let t = Target(instance: name, pane: sc.pane)
            screens[t] = sc.text
            if suggestions[t] != sc.suggest { suggestions[t] = sc.suggest }
            if menus[t] != sc.menu { menus[t] = sc.menu }
        case "feed":
            guard let fd = f.feed, let name = f.instance else { return }
            let t = Target(instance: name, pane: fd.pane)
            var state = fd.reset == true ? FeedState() : (feeds[t] ?? FeedState())
            state.take(fd)
            feeds[t] = state
        default:
            break
        }
    }

    private func noteNames(_ inst: InstanceState) {
        for a in inst.agents { remember(a.name, for: Target(instance: inst.name, pane: a.paneRef)) }
    }

    private func send<T: Encodable>(_ v: T) {
        guard let task, let data = try? Wire.encoder.encode(v), let s = String(data: data, encoding: .utf8) else { return }
        task.send(.string(s)) { _ in }
    }

    /// The badge, and the notifications of agents that no longer wait on the user (seen or
    /// answered anywhere) taken off the Lock Screen; instances without a snapshot are left alone.
    private func updateBadge() {
        let n = totalUnseen
        let waiting = Self.waitingKeys(instances)
        let judged = Set(instances.filter { $0.snap != nil }.map(\.name))
        Task {
            try? await UNUserNotificationCenter.current().setBadgeCount(n)
            await Notifications.clearDelivered(waiting: waiting, judged: judged)
        }
        if UIApplication.shared.applicationState == .active {
            LiveActivities.shared.ensureOverview(instances, allowed: settings.notificationPrefs.showsActivity)
        }
    }

    /// Hands the relay this phone's Live Activity tokens (sent whole); before the phone
    /// registered there is no record to put them on, and the registration sends them after.
    func reportActivities(start: String?, activities: [ActivityReport]) async {
        guard let token = Self.registeredToken(settings.registered, relayURL: settings.relayURL) else { return }
        try? await call("PUT", "/api/devices/\(token)/activity", body: Wire.encoder.encode(ActivityBody(startToken: start, activities: activities)))
    }

    /// "<instance>:<pane>" of every agent that waits on the user: unseen, or blocked (a block
    /// stays until it is answered, seen or not). The relay's sync push uses the same names.
    nonisolated static func waitingKeys(_ instances: [InstanceState]) -> Set<String> {
        var out = Set<String>()
        for inst in instances {
            for a in inst.agents where a.unseen > 0 || a.state == .blocked {
                out.insert(inst.name + ":" + a.paneRef)
            }
        }
        return out
    }

    // MARK: screens

    func subscribe(_ t: Target) {
        subscriptions.insert(t)
        if state == .connected { send(SubscribeFrame(instance: t.instance, pane: t.pane, on: true)) }
    }

    func unsubscribe(_ t: Target) {
        subscriptions.remove(t)
        screens[t] = nil
        suggestions[t] = nil
        menus[t] = nil
        feeds[t] = nil
        if state == .connected { send(SubscribeFrame(instance: t.instance, pane: t.pane, on: false)) }
    }

    // MARK: commands (HTTP, so a lock-screen action works without the socket)

    private func post<T: Encodable>(_ path: String, _ body: T) async throws {
        try await call("POST", path, body: Wire.encoder.encode(body))
    }

    private func call(_ method: String, _ path: String, body: Data? = nil) async throws {
        guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
        try await api.send(method, path, body: body, session: http)
    }

    /// Types into an agent pane: text first, then the keys; files are saved on the agent's
    /// machine and their paths typed after the text. `expect` is what the user saw, and the
    /// instance refuses the answer when the agent moved on. The relay waits for the instance to
    /// confirm, so a thrown error means it did not happen (SendFailure tells the exception).
    func answer(_ t: Target, text: String? = nil, keys: [String]? = nil, files: [AttachedFile] = [], form: FormAnswerBody? = nil,
                pick: MenuPick? = nil, expect: AnswerExpect?, force: Bool = false) async throws {
        guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
        try await api.answer(AnswerBody(instance: t.instance, pane: t.pane, text: text, keys: keys, files: files, form: form, pick: pick, expect: expect, force: force), session: http)
    }

    /// Sends an agent's draft, Enter after it; the draft goes only when it arrived, and keeps the
    /// reason when it did not. True when it arrived.
    @discardableResult
    func sendDraft(_ t: Target, expect: AnswerExpect?, force: Bool = false) async -> Bool {
        let d = drafts[t]
        guard d.hasContent, !d.sending else { return false }
        drafts[t].sending = true
        drafts[t].failure = nil
        do {
            try await answer(t, text: d.text, keys: ["Enter"], files: d.files, expect: expect, force: force)
            drafts[t].arrived(text: d.text, files: d.files)
            return true
        } catch {
            drafts[t].sending = false
            drafts[t].failure = SendFailure(error)
            return false
        }
    }

    /// An agent's session log, a page or one turn of it, read on its machine now.
    func log(_ t: Target, before: String? = nil, turn: String? = nil, tag: String? = nil) async throws -> LogAnswer {
        guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
        return try await api.log(instance: t.instance, pane: t.pane, before: before, turn: turn, tag: tag, session: http)
    }

    /// A picture an agent sent, from memory or from its machine.
    func picture(_ k: PictureKey) async throws -> UIImage {
        try await pictures.get(k) { [self] in
            guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
            guard let data = try await api.picture(instance: k.target.instance, pane: k.target.pane, item: k.item, index: k.index, small: k.small, session: http) else {
                throw PictureError.old
            }
            guard let image = UIImage(data: data) else { throw PictureError.unreadable }
            return await image.byPreparingForDisplay() ?? image
        }
    }

    func pictureHeld(_ k: PictureKey) -> UIImage? { pictures.held(k) }

    func markSeen(_ t: Target) async throws {
        try await post("/api/seen", SeenBody(instance: t.instance, pane: t.pane))
    }

    // MARK: pairing

    /// Pairs this phone with a relay by the code `flok phone pair` shows: the key the relay gives
    /// replaces whatever token was here, and the stream and the push registration start over.
    func pair(relay: String, code: String) async throws -> PairedPhone {
        guard let base = RelayURL.base(relay) else { throw RelayError.notConfigured }
        let r = try await RelayAPI.pair(relay: base, code: code, name: UIDevice.current.name)
        startOver()
        settings.relayURL = base.absoluteString
        settings.deviceToken = r.token
        settings.pairedPhoneID = r.phone.id
        settings.pairedPhoneName = r.phone.name
        settings.pairedTenant = r.tenant?.name
        settings.registered = nil
        connect()
        Task { await Notifications.shared.registerIfNeeded() }
        return r.phone
    }

    /// Signs in with one of the relay's own device tokens, for a relay without pairing.
    func useToken(relay: String, token: String) {
        startOver()
        settings.relayURL = relay
        settings.deviceToken = token
        settings.pairedPhoneID = nil
        settings.pairedPhoneName = nil
        settings.pairedTenant = nil
        settings.registered = nil
        connect()
        Task { await Notifications.shared.registerIfNeeded() }
    }

    /// Another relay, or another key: nothing of the last one's agents stays on screen.
    private func startOver() {
        instances = []
        events = []
        screens = [:]
        suggestions = [:]
        menus = [:]
        feeds = [:]
        pictures.clear()
        names = [:]
        heardAt = nil
        listed = false
        drafts.removeAll()
    }

    // MARK: a flok joining

    /// The flok waiting with a join code (`flok link join` on a Mac), as the relay describes it.
    func lookupJoin(code: String) async throws -> JoinLookup {
        guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
        return try await api.lookupJoin(code: code)
    }

    /// Lets that flok into this phone's tenant; the Mac confirms and links by itself.
    func approveJoin(code: String) async throws -> JoinLookup {
        guard let api = RelayAPI(relayURL: settings.relayURL, token: settings.deviceToken) else { throw RelayError.notConfigured }
        return try await api.approveJoin(code: code)
    }

    func registerDevice(apnsToken: String) async throws {
        let sandbox: Bool
        #if DEBUG
        sandbox = true
        #else
        sandbox = false
        #endif
        var prefs = settings.notificationPrefs
        prefs.prune()
        try await post("/api/devices", DeviceBody(token: apnsToken, name: UIDevice.current.name, sandbox: sandbox, prefs: prefs))
        prefsError = nil
        let before = settings.registered
        settings.registered = "\(settings.relayURL)|\(apnsToken)"
        LiveActivities.shared.reportSoon() // the relay knows the phone now: its activity tokens follow
        // The token this app registered before (an Xcode build that TestFlight replaced, a phone
        // restored from a backup) would stay in the relay's list until a push to it fails.
        if let old = Self.replacedToken(before, relayURL: settings.relayURL, now: apnsToken) {
            try? await call("DELETE", "/api/devices/\(old)")
        }
    }

    /// The token of an earlier registration with this relay that `now` replaces; nil when there
    /// is none, it was another relay's (whose list this device token cannot reach), or the same.
    nonisolated static func replacedToken(_ registered: String?, relayURL: String, now: String) -> String? {
        guard let token = registeredToken(registered, relayURL: relayURL), token != now else { return nil }
        return token
    }

    /// The push token this phone registered with a relay, from a `registered` record.
    nonisolated static func registeredToken(_ registered: String?, relayURL: String) -> String? {
        guard let registered, let bar = registered.lastIndex(of: "|") else { return nil }
        let url = String(registered[..<bar]), token = String(registered[registered.index(after: bar)...])
        guard url == relayURL, !token.isEmpty else { return nil }
        return token
    }

    // MARK: notification settings

    /// Changes the notification settings and hands them to the relay a moment later (a run of
    /// toggles is one request).
    func updatePrefs(_ change: (inout NotificationPrefs) -> Void) {
        change(&settings.notificationPrefs)
        expireMutes()
        prefsSync?.cancel()
        prefsSync = Task {
            try? await Task.sleep(for: .milliseconds(600))
            guard !Task.isCancelled else { return }
            await syncPrefs()
        }
    }

    /// Changes the settings and sends them at once: a lock-screen action waits for it.
    func updatePrefsNow(_ change: (inout NotificationPrefs) -> Void) async {
        change(&settings.notificationPrefs)
        expireMutes()
        prefsSync?.cancel()
        await syncPrefs()
    }

    /// Drops the mutes whose time is up and wakes at the next one's end to drop it too, so a
    /// screen showing "muted" turns back when the mute ends (the relay ignores an ended mute by
    /// itself). Called at start, on every change and when the app comes to the front.
    func expireMutes() {
        if settings.notificationPrefs.hasExpired() { settings.notificationPrefs.prune() }
        muteExpiry?.cancel()
        guard let next = settings.notificationPrefs.nextExpiry() else { return }
        muteExpiry = Task {
            try? await Task.sleep(for: .seconds(max(1, next.timeIntervalSinceNow)))
            guard !Task.isCancelled else { return }
            self.expireMutes()
        }
    }

    /// Sends the settings now. Before the phone registered
    /// there is nothing to update: the registration carries them.
    func syncPrefs() async {
        guard let token = Self.registeredToken(settings.registered, relayURL: settings.relayURL) else { return }
        var prefs = settings.notificationPrefs
        prefs.prune()
        do {
            try await call("PUT", "/api/devices/\(token)/prefs", body: Wire.encoder.encode(prefs))
            prefsError = nil
        } catch RelayError.http(404, "no such device") { // the relay forgot this phone: register again, with them
            settings.registered = nil
            await Notifications.shared.registerIfNeeded()
        } catch {
            prefsError = error.localizedDescription
        }
    }

    /// One fetch of every instance (pull to refresh; the stream keeps it current otherwise).
    func refresh() async {
        guard let base = settings.baseURL, !settings.deviceToken.isEmpty else { return }
        var req = URLRequest(url: RelayURL.api(base, "/api/instances"))
        req.setValue("Bearer \(settings.deviceToken)", forHTTPHeaderField: "Authorization")
        if let (data, resp) = try? await http.data(for: req), (resp as? HTTPURLResponse)?.statusCode == 200,
           let f = try? Wire.decoder.decode(Frame.self, from: data) {
            handle(f)
        }
        if state != .connected { connect() }
    }
}
