// The relay's HTTP API (app/API.md) as the app and its notification content extension call it:
// one bearer device token, JSON in and out, the relay's {"error": …} turned into a RelayError.
import Foundation

enum RelayError: LocalizedError {
    case notConfigured
    case http(Int, String)
    /// The relay handed the answer over, but the instance did not confirm it in time (504).
    case unconfirmed(String)

    var errorDescription: String? {
        switch self {
        case .notConfigured: "set the relay and the device token first"
        case .http(let code, let msg):
            if isMissingRoute { "the relay is older than this app: update flok-relay" } else { msg.isEmpty ? "relay answered \(code)" : msg }
        case .unconfirmed(let msg): msg.isEmpty ? "sent, not confirmed" : msg
        }
    }

    /// The error a failed response stands for: its JSON {"error", "unconfirmed"?}, or its code alone.
    static func from(status: Int, body: Data) -> RelayError {
        struct Body: Decodable {
            var error: String?
            var unconfirmed: Bool?
        }
        let b = try? JSONDecoder().decode(Body.self, from: body)
        if b?.unconfirmed == true { return .unconfirmed(b?.error ?? "") }
        return .http(status, b?.error ?? "")
    }

    /// A call the relay has no route for (its mux answers without a JSON error): an older relay.
    var isMissingRoute: Bool {
        if case .http(let code, let msg) = self { return (code == 404 || code == 405) && msg.isEmpty }
        return false
    }
}

struct RelayAPI: Sendable {
    let base: URL
    let token: String

    init?(relayURL: String, token: String) {
        guard let base = RelayURL.base(relayURL), !token.isEmpty else { return nil }
        self.base = base
        self.token = token
    }

    /// What the app saved in the shared keychain; nil before it was set up (or for a build
    /// whose signing has no shared access group).
    static func fromKeychain() -> RelayAPI? {
        RelayAPI(relayURL: Keychain.get("relayURL") ?? "", token: Keychain.get("deviceToken") ?? "")
    }

    @discardableResult
    func send(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil, timeout: TimeInterval = 15, session: URLSession = .shared) async throws -> Data {
        var url = RelayURL.api(base, path)
        if !query.isEmpty {
            url.append(queryItems: query)
        }
        var req = URLRequest(url: url, timeoutInterval: timeout)
        req.httpMethod = method
        req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = body
        }
        let (data, resp) = try await session.data(for: req)
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        if !(200...299).contains(code) {
            throw RelayError.from(status: code, body: data)
        }
        return data
    }

    /// One look at a pane's screen (GET /api/screen).
    func screen(instance: String, pane: String) async throws -> String {
        let data = try await send("GET", "/api/screen", query: [URLQueryItem(name: "instance", value: instance), URLQueryItem(name: "pane", value: pane)])
        struct Out: Decodable { let text: String }
        return try JSONDecoder().decode(Out.self, from: data).text
    }

    /// Marks an agent seen, as looking at its pane in tmux would.
    func seen(instance: String, pane: String) async throws {
        try await send("POST", "/api/seen", body: JSONEncoder().encode(["instance": instance, "pane": pane]))
    }

    /// Types into an agent pane: text first, then the keys; files are saved there and their
    /// paths typed after the text. The relay waits for the instance, so a thrown error means it
    /// did not happen, except `unconfirmed`. Files take their time on the way to a remote host.
    func answer(_ body: AnswerBody, session: URLSession = .shared) async throws {
        try await send("POST", "/api/answer", body: Wire.encoder.encode(body), timeout: Self.answerTimeout(body), session: session)
    }

    /// How long an answer may take: a little more than the relay waits for the instance (8 s, a
    /// form 30 s, files up to 60 s), so it is the relay that says what became of it.
    static func answerTimeout(_ body: AnswerBody) -> TimeInterval {
        if body.files?.isEmpty == false { return 75 }
        return body.form != nil ? 40 : 20
    }

    /// Every instance the relay knows, with its last snapshot (GET /api/instances).
    func instances() async throws -> [InstanceState] {
        let data = try await send("GET", "/api/instances")
        return try Wire.decoder.decode(Frame.self, from: data).instances ?? []
    }
}
