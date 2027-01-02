import Foundation
import SwiftUI
import Testing
import UIKit
@testable import Flok

/// Made-up agents and instances for the tests, through the real decoder.
enum Made {
    static func agent(_ extra: String = "", pane: String = "%1", name: String = "api", state: String = "idle") -> Agent {
        let json = #"{"pane_id":"\#(pane)","session_id":"$0","session_name":"s","name":"\#(name)","kind":"claude","state":"\#(state)","unseen":0\#(extra)}"#
        return try! Wire.decoder.decode(Agent.self, from: Data(json.utf8))
    }

    static func instance(_ agents: [Agent], name: String = "home", online: Bool = true, features: [String] = ["answer", "long-text", "files"], hosts: String = "[]") -> InstanceState {
        let f = features.map { "\"\($0)\"" }.joined(separator: ",")
        var i = try! Wire.decoder.decode(InstanceState.self, from: Data(#"{"name":"\#(name)","online":\#(online),"since":"2026-12-26T08:00:00Z","features":[\#(f)],"snap":{"hosts":\#(hosts)}}"#.utf8))
        i.snap?.agents = agents
        return i
    }

    static let permission = agent(#","reason":"permission:Bash","detail":"npm run db:reset && np…","state_since":"2026-12-26T09:00:00.123456+01:00""#, state: "blocked")
    static let question = agent(#","reason":"question","state_since":"2026-12-26T09:05:00Z""#, state: "blocked")
}

struct ExpectTests {
    @Test func anAnswerSaysWhatWasOnScreen() throws {
        let e = AnswerExpect(Made.permission)
        #expect(e.state == "blocked" && e.reason == "permission:Bash" && e.since == "2026-12-26T08:00:00.123Z", "the same moment, its fraction kept")
        #expect(e.isPermission && AnswerExpect(Made.question).isBlocked && !AnswerExpect(Made.question).isPermission)
        let zero = Made.agent(#","state_since":"0001-01-01T00:00:00Z""#)
        #expect(AnswerExpect(zero).since == nil && AnswerExpect(zero).reason == nil, "Go's zero time is no time")
        #expect(AnswerExpect(Made.agent(#","reason":"error""#, state: "done")).state == "done")
    }

    @Test func aPushIsAnsweredForItsOwnPrompt() throws {
        let p = try #require(PushPayload(["instance": "home", "pane": "%3", "kind": "blocked", "reason": "permission:Bash", "since": "2026-12-26T09:00:00.123456789+01:00"]))
        #expect(p.expect == AnswerExpect(state: "blocked", reason: "permission:Bash", since: "2026-12-26T09:00:00.123456789+01:00"), "echoed as it came")
        #expect(PushPayload(["instance": "home", "pane": "%3", "kind": "error"])?.expect == AnswerExpect(state: "done", reason: nil, since: nil), "an older relay sends no since")
    }

    @Test func theBodyMatchesTheRelay() throws {
        let forced = AnswerBody(instance: "home", pane: "%3", text: "no", keys: ["Enter"], expect: AnswerExpect(Made.permission), force: true)
        let o = try #require(try JSONSerialization.jsonObject(with: Wire.encoder.encode(forced)) as? [String: Any])
        #expect((o["expect"] as? [String: String]) == ["state": "blocked", "reason": "permission:Bash", "since": "2026-12-26T08:00:00.123Z"])
        #expect(o["force"] as? Bool == true && o["files"] == nil)
        let plain = try #require(try JSONSerialization.jsonObject(with: Wire.encoder.encode(AnswerBody(instance: "home", pane: "%3", text: "", keys: ["Enter"]))) as? [String: Any])
        #expect(Set(plain.keys) == ["instance", "pane", "keys"], "nothing that says nothing")
    }

    @Test func aBlockedAgentInPlainWords() {
        #expect(PromptWords.blocked("permission:Bash") == "wants to run Bash" && PromptWords.blocked("permission") == "needs a permission")
        #expect(PromptWords.blocked("permission:Edit") == "wants to use Edit" && PromptWords.blocked("permission:bash") == "wants to run bash")
        #expect(PromptWords.blocked("question") == "needs you: question" && PromptWords.blocked(nil) == "needs you")
        #expect(PromptWords.tool("permission:") == nil && !PromptWords.isPermission("permissions"))
    }
}

struct SendFailureTests {
    @Test func refusedAndUnconfirmedAreTwoThings() {
        let refused = RelayError.from(status: 502, body: Data(#"{"error":"not sent: that prompt is gone, look at the agent again"}"#.utf8))
        #expect(SendFailure(refused).text == "Not sent: that prompt is gone, look at the agent again", "said once")
        let late = RelayError.from(status: 504, body: Data(#"{"error":"no answer from home","unconfirmed":true}"#.utf8))
        #expect(SendFailure(late) == .unconfirmed && SendFailure(late).text.hasPrefix("Sent, not confirmed"))
        #expect(SendFailure(RelayError.from(status: 504, body: Data("<html>".utf8))) == .notSent("relay answered 504"))
        #expect(SendFailure(RelayError.from(status: 401, body: Data())) == .notSent("this phone is no longer paired"))
        #expect(SendFailure(URLError(.timedOut)) == .unconfirmed && SendFailure(URLError(.networkConnectionLost)) == .unconfirmed, "it may have left")
        #expect(SendFailure(URLError(.notConnectedToInternet)) == .notSent("the relay cannot be reached"))
        #expect(RelayError.from(status: 404, body: Data("404 page not found".utf8)).isMissingRoute)
    }

    @Test func aFailedActionTellsWhoAndWhy() {
        let p = PushPayload(instance: "home", pane: "%3", agent: "api", kind: "blocked", reason: "permission:Bash")
        let w = NotSentNotice.words(p, .notSent("that prompt is gone, look at the agent again"))
        #expect(w.title == "Not sent to api" && w.body == "That prompt is gone, look at the agent again.")
        #expect(NotSentNotice.words(p, .unconfirmed).title == "Not confirmed by api")
    }

    @Test func filesGetTheirTime() {
        #expect(RelayAPI.answerTimeout(AnswerBody(instance: "h", pane: "%1", text: "a")) == 20)
        #expect(RelayAPI.answerTimeout(AnswerBody(instance: "h", pane: "%1", form: FormAnswerBody(answers: []))) > 30)
        #expect(RelayAPI.answerTimeout(AnswerBody(instance: "h", pane: "%1", files: [AttachedFile(name: "a", mime: "image/jpeg", data: Data())])) > 60)
    }
}

struct DraftTests {
    private let file = AttachedFile(name: "a.jpg", mime: "image/jpeg", data: Data([1]))

    @Test func theFirstWordsFixWhatTheyAnswer() {
        var d = Draft()
        d.write("us", seeing: AnswerExpect(Made.question))
        d.write("use staging", seeing: AnswerExpect(Made.agent()))
        #expect(d.began == AnswerExpect(Made.question))
        d.write("", seeing: nil)
        #expect(d.began == nil && d.isBlank)
        d.attach(file, seeing: AnswerExpect(Made.agent()))
        #expect(d.began?.state == "idle" && d.hasContent)
        d.detach(0)
        #expect(d.isBlank)
    }

    @Test func aSendAsksWhenEnterWouldDoSomethingElse() {
        let idle = AnswerExpect(Made.agent()), working = AnswerExpect(Made.agent(state: "working")), perm = AnswerExpect(Made.permission), q = AnswerExpect(Made.question)
        func check(_ began: AnswerExpect?, _ now: AnswerExpect?, _ f: SendFailure? = nil) -> SendCheck { SendCheck.of(Draft(text: "no", began: began, failure: f), seeing: now) }
        #expect(check(idle, idle) == .go && check(idle, working) == .go && check(q, q) == .go && check(nil, nil) == .go)
        #expect(check(perm, perm) == .permission(tool: "Bash") && check(idle, perm, .unconfirmed) == .permission(tool: "Bash"))
        #expect(check(working, q) == .moved, "a question came up while writing")
        #expect(check(q, working) == .moved, "the question is gone")
        #expect(check(idle, idle, .unconfirmed) == .again && check(idle, idle, .notSent("x")) == .go)
        #expect(SendCheck.permission(tool: "Bash").question == "This agent waits for a permission. Send anyway?")
    }

    @Test func whatArrivedGoesAndTheRestStays() {
        var d = Draft(text: "one", files: [file], sending: true)
        d.arrived(text: "one", files: [file])
        #expect(d.isBlank)
        d = Draft(text: "one and two", files: [file], began: AnswerExpect(Made.agent()), sending: true)
        d.arrived(text: "one", files: [])
        #expect(d.text == "and two" && d.files.count == 1 && !d.sending, "written while it was on its way")
    }

    @MainActor @Test func draftsAreKeptPerAgent() {
        let ds = Drafts(), a = Target(instance: "home", pane: "%1"), b = Target(instance: "home", pane: "%2")
        ds[a].write("for a", seeing: nil)
        #expect(ds[b].text.isEmpty && ds[a].text == "for a")
    }

    /// Nothing listens there: the words stay, with the reason, and nothing hangs.
    @MainActor @Test func aFailedSendKeepsTheDraft() async {
        let s = Settings()
        let before = (s.relayURL, s.deviceToken)
        defer { s.relayURL = before.0; s.deviceToken = before.1 }
        s.relayURL = "http://127.0.0.1:9"
        s.deviceToken = "t"
        let r = Relay(settings: s), t = Target(instance: "home", pane: "%1")
        r.drafts[t].write("use staging", seeing: nil)
        r.drafts[t].attach(file, seeing: nil)
        #expect(await r.sendDraft(t, expect: nil) == false)
        #expect(r.drafts[t].text == "use staging" && r.drafts[t].files == [file] && !r.drafts[t].sending)
        #expect(r.drafts[t].failure == .notSent("the relay cannot be reached"))
    }

    @Test func returnSendsAndAPasteDoesNot() {
        #expect(Composer.returned(old: "go on", new: "go on\n") == "go on")
        #expect(Composer.returned(old: "go on", new: "go\n on") == "go on", "in the middle too")
        #expect(Composer.returned(old: "a\nb", new: "a\nb\n") == "a\nb", "a pasted text keeps its lines")
        #expect(Composer.returned(old: "", new: "a\nb") == nil && Composer.returned(old: "a", new: "ab") == nil && Composer.returned(old: "a\n", new: "a") == nil)
        #expect(Composer.returned(old: "a\n", new: "a\nb") == nil)
    }

    @Test func anOlderFlokTakesAShortLine() {
        let old = Made.instance([], features: ["answer"])
        #expect(Composer.problem("a\nb", for: old) != nil && Composer.problem("a", for: old) == nil && Composer.problem("a\nb", for: Made.instance([])) == nil)
    }
}

struct PresenceTests {
    private let home = Target(instance: "home", pane: "%1"), beta = Target(instance: "home", pane: "beta:%2")

    @Test func goneAwayAndNotHeardYetAreTold() {
        let list = [Made.instance([Made.agent()], hosts: #"[{"name":"beta","mode":"full","state":"connecting","agents":0,"pending":0,"front":false}]"#)]
        #expect(Presence.of(home, in: list, heard: true) == .here)
        #expect(Presence.of(beta, in: list, heard: true) == .hostAway("beta"), "its host is away, it did not end")
        #expect(Presence.of(Target(instance: "home", pane: "%99"), in: list, heard: true) == .ended)
        #expect(Presence.of(Target(instance: "lab", pane: "%1"), in: list, heard: true) == .noInstance("lab"))
        #expect(Presence.of(home, in: [], heard: false) == .loading)
        var joined = Made.instance([], name: "office", online: false)
        joined.snap = nil
        #expect(Presence.of(Target(instance: "office", pane: "%1"), in: [joined], heard: true) == .offline("office"), "joined, never linked: no spinner")
        #expect(joined.agents.isEmpty && InstanceHeader.words(joined).hasPrefix("offline since"))
        #expect(Presence.ended.title == "This agent has ended")
    }

    @Test func theStripSaysHowOldThePictureIs() {
        let at = Calendar.current.date(bySettingHour: 14, minute: 2, second: 0, of: .now)!
        func strip(_ s: Relay.State, live: Bool = false, heard: Date?) -> ConnectionStrip? { ConnectionStrip.of(s, live: live, heard: heard, now: at.addingTimeInterval(60)) }
        #expect(strip(.connected, live: true, heard: at) == nil && strip(.off, heard: nil) == nil)
        let t = at.formatted(date: .omitted, time: .shortened)
        #expect(strip(.failed("x"), heard: at)?.text == "Not connected · last update \(t)")
        #expect(strip(.connecting, heard: at) == strip(.failed("x"), heard: at), "it does not flicker between two tries")
        #expect(strip(.connecting, live: true, heard: at) == nil, "a moment's reconnect is not worth a word")
        #expect(strip(.connecting, heard: nil)?.text == "Connecting…" && strip(.failed("no network"), heard: nil)?.text == "Not connected · no network")
        #expect(strip(.forgotten, heard: at) == ConnectionStrip(text: "This phone is no longer paired", pair: true))
    }

    @Test func aPermissionShowsItsToolAndCommand() throws {
        // an older flok: the row's detail, only when it is the tool the prompt is about
        let old = try #require(PermissionPrompt(Made.permission))
        #expect(old.detail == nil)
        let p = try #require(PermissionPrompt(Made.agent(#","reason":"permission:Bash","tool":"Bash","detail":"npm run db:reset && np…","state_since":"2026-12-26T09:00:00.123456+01:00""#, state: "blocked")))
        let other = try #require(PermissionPrompt(Made.agent(#","reason":"permission:Bash","tool":"Read","detail":"notes.md""#, state: "blocked")))
        #expect(other.detail == nil)
        let whole = try #require(PermissionPrompt(Made.agent(#","reason":"permission:Bash","ask":"npm run db:reset && npm test","tool":"Read","detail":"notes.md""#, state: "blocked")))
        #expect(whole.detail == "npm run db:reset && npm test" && !whole.cut)
        #expect(p.title == "Wants to run Bash" && p.detail == "npm run db:reset && np…" && p.cut && p.expect == AnswerExpect(Made.permission))
        #expect(PermissionPrompt(Made.question) == nil && PermissionPrompt(Made.agent(#","reason":"permission:Bash""#, state: "working")) == nil)
        #expect(PermissionPrompt.approve == ["Enter"] && PermissionPrompt.deny == ["Escape"])
    }

    @Test func aPermissionOpensOnTheScreen() {
        func pick(_ hasFeed: Bool = true, _ visit: AgentPane? = nil, _ asked: Bool = false, _ kept: AgentPane? = nil, _ setting: Bool = false) -> AgentPane {
            PaneChooser.pick(hasFeed: hasFeed, thisVisit: visit, askedAtOpen: asked, remembered: kept, openOnScreen: setting)
        }
        #expect(pick() == .feed && pick(true, nil, true) == .screen && pick(true, nil, true, .feed) == .screen)
        #expect(pick(true, .feed, true) == .feed, "the user's switch wins")
        #expect(pick(true, nil, false, .feed, true) == .feed && pick(true, nil, false, nil, true) == .screen && pick(false, .feed) == .screen)
    }

    @Test func theKeysComeWhenNothingElseAnswers() {
        func shown(_ a: Agent?, _ choice: Bool? = nil, forms: Bool = true) -> Bool { KeysChooser.pick(choice: choice, agent: a, takesForms: forms) }
        let asks = Made.agent(#","reason":"question","form":{"questions":[{"text":"Which?","options":[{"label":"A"}]}]}"#, state: "blocked")
        for s in ["idle", "done", "working", "paused"] { #expect(!shown(Made.agent("", state: s)), "\(s) has nothing to press") }
        #expect(!shown(nil) && shown(Made.agent("", state: "unknown")))
        #expect(!shown(Made.agent(#","reason":"permission:Bash""#, state: "blocked")), "Approve and Deny are there")
        #expect(shown(Made.agent(#","reason":"plan""#, state: "blocked")) && shown(Made.agent(#","reason":"question""#, state: "blocked")))
        #expect(!shown(asks) && shown(asks, forms: false), "an older flok takes a form by keys only")
        #expect(shown(Made.agent("", state: "idle"), true) && !shown(Made.agent(#","reason":"plan""#, state: "blocked"), false), "the user's button wins")
    }

    @Test func aSuggestionIsOfferedToAnEmptyReply() throws {
        var draft = Draft()
        func offered(_ words: String?, _ state: String = "idle", live: Bool = true) -> String? {
            Suggestion.offered(words, agent: Made.agent("", state: state), live: live, draft: draft)
        }
        #expect(offered("yes, run it") == "yes, run it" && offered("yes", "done") == "yes" && offered("yes", "paused") == "yes")
        #expect(offered(nil) == nil && offered("  ") == nil && offered("yes", live: false) == nil)
        #expect(offered("yes", "working") == nil && offered("yes", "blocked") == nil, "it does not wait for a prompt")
        draft.write("no", seeing: nil)
        #expect(offered("yes") == nil, "what is being written stays")
        let old = try Wire.decoder.decode(Screen.self, from: Data(#"{"pane":"%1","text":"x"}"#.utf8))
        let new = try Wire.decoder.decode(Screen.self, from: Data(#"{"pane":"%1","text":"x","suggest":"yes"}"#.utf8))
        #expect(old.suggest == nil && new.suggest == "yes")
    }

    @Test func aMenuIsPickedByItsWords() throws {
        let json = #"{"pane":"%1","text":"x","menu":{"title":"Do you want to proceed?","options":[{"label":"Yes"},{"label":"No","detail":"d","current":true}],"cursor":0}}"#
        let menu = try #require(try Wire.decoder.decode(Screen.self, from: Data(json.utf8)).menu)
        #expect(menu.options[1].detail == "d" && menu.options[1].current == true)
        let body = AnswerBody(instance: "home", pane: "%1", pick: menu.pick(1), expect: nil)
        let sent = try #require(try JSONSerialization.jsonObject(with: JSONEncoder().encode(body)) as? [String: Any])
        let pick = try #require(sent["pick"] as? [String: Any])
        #expect(pick["title"] as? String == "Do you want to proceed?" && pick["labels"] as? [String] == ["Yes", "No"] && pick["option"] as? Int == 1)
        #expect(sent["text"] == nil && sent["keys"] == nil)
        let plan = Made.agent(#","reason":"plan""#, state: "blocked")
        #expect(!KeysChooser.pick(choice: nil, agent: plan, takesForms: true, menu: true), "its lines are buttons")
        #expect(!Made.instance([]).takesPicks && Made.instance([], features: ["menu"]).takesPicks)
    }

    @Test func theLogOpensOnlyWhereThereIsOne() {
        func pick(log: Bool, _ visit: AgentPane?, _ kept: AgentPane?) -> AgentPane {
            PaneChooser.pick(hasFeed: true, hasLog: log, thisVisit: visit, askedAtOpen: false, remembered: kept, openOnScreen: false)
        }
        #expect(pick(log: true, .log, nil) == .log && pick(log: true, nil, .log) == .log)
        #expect(pick(log: false, .log, nil) == .feed && pick(log: false, nil, .log) == .feed, "an older flok")
        #expect(pick(log: true, nil, nil) == .feed, "never the default")
    }

    @Test func aStaleOrFailedAgentLooksIt() {
        let stale = Made.agent(#","stale":true"#, state: "working")
        #expect(StateStyle.label(stale) == "not connected")
        let failed = Made.agent(#","reason":"error""#, state: "done")
        #expect(failed.failed && StateStyle.glyph(failed.state, failed: failed.failed) == "✗" && StateStyle.label(failed) == "failed")
        #expect(LiveStyle.glyph(LiveActivities.row("home", failed)) == "✗" && LiveStyle.glyph("working") == "◐")
    }

    @Test func theHeaderCounts() {
        var i = Made.instance([Made.agent(), Made.agent(pane: "%2")])
        #expect(InstanceHeader.words(i) == "2 agents")
        i.snap?.unseen = 1
        #expect(InstanceHeader.words(i) == "1 of 2 waiting" && InstanceHeader.words(Made.instance([Made.agent()])) == "1 agent")
    }
}

struct PairQuestionTests {
    @Test func aLinkFromOutsideAsks() {
        #expect(PairQuestion.of(link: "https://new.example", current: nil).title == "Pair with new.example?")
        let q = PairQuestion.of(link: "https://evil.example:8443", current: "https://flok.example.net")
        #expect(q.title == "Replace relay flok.example.net with evil.example:8443?" && q.button == "Replace")
        #expect(PairQuestion.of(link: "https://flok.example.net/", current: "flok.example.net").title == "Pair again with flok.example.net?")
    }
}

struct ShareTests {
    @Test func aSharedPictureNeverAnswersAPrompt() {
        let list = [Made.instance([Made.permission, Made.agent(pane: "%2", name: "web", state: "working"), Made.agent(#","stale":true"#, pane: "%3", state: "done")])]
        #expect(ShareChoice.preselect(list) == .init(instance: "home", pane: "%2"))
        #expect(ShareChoice.preselect([Made.instance([Made.permission])]) == nil && ShareChoice.preselect([Made.instance([Made.agent()], online: false)]) == nil)
        #expect(ShareChoice.problem(list[0], Made.permission, text: "", files: 1)?.contains("would approve it") == true)
        #expect(ShareChoice.problem(list[0], Made.agent(), text: "a\nb", files: 1) == nil)
        #expect(ShareChoice.problem(Made.instance([], features: []), Made.agent(), text: "", files: 1)?.contains("too old") == true)
    }

    @Test func aLargePhotoIsReadSmall() throws {
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        let big = UIGraphicsImageRenderer(size: CGSize(width: 4000, height: 3000), format: f).image { UIColor.red.setFill(); $0.fill(CGRect(x: 0, y: 0, width: 4000, height: 3000)) }
        let data = try #require(big.jpegData(compressionQuality: 0.8))
        let small = try #require(AttachedFile.image(data: data, name: "IMG_1.HEIC"))
        let img = try #require(UIImage(data: small.data))
        #expect(max(img.size.width, img.size.height) * img.scale == AttachedFile.maxSide && small.name == "IMG_1.jpg")
        #expect(AttachedFile.image(data: Data("no".utf8)) == nil)
        #expect(Keychain.cardRefusal(.found("1")) == nil && Keychain.cardRefusal(.locked) != nil && Keychain.cardRefusal(.missing) != nil, "the card fails shut")
    }
}

/// The client's state after the frames the relay sends.
@MainActor
struct RelayHandleTests {
    private func frame(_ json: String) throws -> Frame { try Wire.decoder.decode(Frame.self, from: Data(json.utf8)) }
    private func inst(_ name: String, _ agents: String = "", extra: String = "") -> String { #"{"name":"\#(name)","online":true,"since":"2026-12-26T08:00:00Z"\#(extra),"snap":{"unseen":0,"agents":[\#(agents)]}}"# }
    private let api = #"{"pane_id":"%1","name":"api","state":"working","unseen":0}"#

    @Test func instancesComeChangeAndGo() throws {
        let r = Relay(settings: Settings())
        #expect(!r.listed)
        r.handle(try frame(#"{"type":"instances","instances":[\#(inst("office")),\#(inst("home", api))]}"#))
        #expect(r.listed && r.instances.map(\.name) == ["home", "office"])
        let t = Target(instance: "home", pane: "%1")
        #expect(r.presence(t) == .here && r.agent(t)?.1.name == "api")
        r.handle(try frame(#"{"type":"instance","inst":\#(inst("home"))}"#))
        #expect(r.presence(t) == .ended && r.names[t] == "api", "the title keeps its last name")
        r.handle(try frame(#"{"type":"event","instance":"office","event":{"pane":"%4","agent":"infra","kind":"done","at":"2026-12-26T09:00:00Z"}}"#))
        #expect(r.events.count == 1)
        r.handle(try frame(#"{"type":"instance","inst":\#(inst("office", extra: #","gone":true"#))}"#))
        #expect(r.instances.map(\.name) == ["home"] && r.events.isEmpty)
        r.handle(try frame(#"{"type":"instance","inst":\#(inst("lab"))}"#))
        #expect(r.instances.map(\.name) == ["home", "lab"])
    }

    @Test func screensAndFeedsLandOnTheirPane() throws {
        let r = Relay(settings: Settings()), t = Target(instance: "home", pane: "%1")
        r.handle(try frame(#"{"type":"screen","instance":"home","screen":{"pane":"%1","text":"hi"}}"#))
        #expect(r.screens == [t: "hi"])
        r.handle(try frame(#"{"type":"feed","instance":"home","feed":{"pane":"%1","reset":true,"items":[{"id":"a","kind":"text","text":"x"}]}}"#))
        r.handle(try frame(#"{"type":"feed","instance":"home","feed":{"pane":"%1","items":[{"id":"b","kind":"text","text":"y"}]}}"#))
        #expect(r.feeds[t]?.items.map(\.id) == ["a", "b"])
        r.handle(try frame(#"{"type":"feed","instance":"home","feed":{"pane":"%1","reset":true,"items":[{"id":"c","kind":"text","text":"z"}]}}"#))
        #expect(r.feeds[t]?.items.map(\.id) == ["c"], "a reset replaces")
        r.handle(try frame(#"{"type":"tomorrow"}"#)) // a newer relay's frame changes nothing
        r.unsubscribe(t)
        #expect(r.screens.isEmpty && r.feeds.isEmpty)
    }

    @Test func anUnreadableFrameIsNamedWithoutItsContent() {
        do {
            _ = try frame(#"{"type":"screen","screen":{"pane":7,"text":"secret"}}"#)
            Issue.record("it decoded")
        } catch {
            let s = Relay.describe(error)
            #expect(s.contains("screen.pane") && !s.contains("secret"))
        }
    }

    @Test func aReportWaitsForItsTokens() {
        #expect(LiveActivities.ready(startMissing: false, tokensMissing: 0, since: .zero))
        #expect(!LiveActivities.ready(startMissing: true, tokensMissing: 0, since: .seconds(2)) && !LiveActivities.ready(startMissing: false, tokensMissing: 1, since: .seconds(2)))
        #expect(LiveActivities.ready(startMissing: true, tokensMissing: 1, since: .seconds(20)), "not for ever")
    }

    @Test func symbolsStayText() {
        #expect(ScreenLines.asText("⏺ Bash") == "⏺\u{FE0E} Bash" && ScreenLines.asText("⏺\u{FE0E}") == "⏺\u{FE0E}")
        #expect(ScreenLines.asText("✅ 1 #") == "✅ 1 #" && ScreenLines.asText("⏺ x").count == 3, "an emoji stays one, no column is added")
    }

    @Test func formWordsAreNeverCut() throws {
        let form = try #require(try Wire.decoder.decode(Agent.self, from: Data(FormTests.agentJSON.utf8)).form)
        var d = FormDraft(form: form)
        d.tap(1, 0)
        d.setOther(0, String(repeating: "a", count: 203))
        #expect(d.complete && !d.sendable && d.excess(0) == 3 && d.body.answers[0].other?.count == 203)
        d.setOther(0, String(repeating: "a", count: 200))
        #expect(d.sendable)
    }
}
