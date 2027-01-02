// The thin bars that say what is not as it seems: the connection strip under the title, the
// permission an agent asks for with its answers, and a send that did not go through. What they
// say is decided in Model/Presence.swift and Shared/SendFailure.swift.
import SwiftUI

/// Opens the Pair sheet from wherever a view finds the phone is not paired.
struct OpenPairKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable () -> Void = {}
}

extension EnvironmentValues {
    var openPair: @MainActor @Sendable () -> Void {
        get { self[OpenPairKey.self] }
        set { self[OpenPairKey.self] = newValue }
    }
}

/// "Not connected · last update 14:02", on both screens, for as long as it is so.
struct ConnectionStripView: View {
    @Environment(Relay.self) private var relay
    @Environment(\.openPair) private var openPair

    var body: some View {
        if let strip = ConnectionStrip.of(relay.state, live: relay.live, heard: relay.heardAt) {
            HStack(spacing: 8) {
                Image(systemName: strip.pair ? "iphone.slash" : "wifi.exclamationmark").accessibilityHidden(true)
                Text(strip.text).frame(maxWidth: .infinity, alignment: .leading)
                if strip.pair {
                    BounceButton(look: .prominent) { openPair() } label: { Text("Pair").fontWeight(.semibold) }
                }
            }
            .font(.footnote)
            .foregroundStyle(Palette.orange)
            .padding(.horizontal, 14).padding(.vertical, strip.pair ? 4 : 8)
            .background(Palette.orange.opacity(0.12), ignoresSafeAreaEdges: [])
            .background(Color(UIColor.systemBackground), ignoresSafeAreaEdges: []) // the list scrolls under it
            .accessibilityElement(children: strip.pair ? .contain : .combine)
        }
    }
}

/// The command a permission is asked for, and the two answers; the header above it says "wants to
/// run Bash". The buttons wait half a second after a
/// prompt appears: one that takes another's place under a finger must not get its tap.
struct PermissionBanner: View {
    let prompt: PermissionPrompt
    /// The choices as the agent shows them; nil until its screen is here, or with an older flok:
    /// Approve and Deny then.
    let menu: AgentMenu?
    /// The agent can be reached: its instance and its host are connected.
    let reachable: Bool
    let compact: Bool
    /// Sends the keys for this very prompt; true when they were typed.
    let answer: @MainActor (_ keys: [String]) async -> Bool
    let pick: @MainActor (MenuPick) async -> Bool
    @Environment(\.dynamicTypeSize) private var type
    @State private var settled = false
    @State private var sending = false
    @State private var answered = false

    /// Too long to stand there whole: it scrolls, and a line says so, as the part below the fold
    /// may be the one that matters.
    private func long(_ detail: String) -> Bool {
        detail.count > (compact ? 50 : 140) || detail.filter { $0 == "\n" }.count > (compact ? 0 : 3)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let detail = prompt.detail {
                let words = Text(detail).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Group { // what is approved is read whole: a long command scrolls, it is never cut
                    if long(detail) {
                        ScrollView { words }.frame(height: compact ? 44 : 130).scrollIndicatorsFlash(onAppear: true)
                    } else {
                        words.fixedSize(horizontal: false, vertical: true)
                    }
                }
                    .padding(.horizontal, 10).padding(.vertical, 7)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(UIColor.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 8))
            }
            if let detail = prompt.detail, long(detail) {
                Text("Long command: scroll to read all of it.").font(.caption).foregroundStyle(.secondary)
            }
            if prompt.cut {
                Text("Cut short here; the whole of it is on the screen.").font(.caption).foregroundStyle(.secondary)
            }
            if answered {
                Label("Answered", systemImage: "checkmark").font(.footnote).foregroundStyle(.secondary).frame(minHeight: SpringyButton.target)
            } else if let menu {
                MenuLines(menu: menu, first: true, enabled: reachable && settled, compact: compact) { p in
                    let ok = await pick(p)
                    if ok { Task { await rest() } }
                    return ok
                }
            } else {
                HStack(spacing: 10) {
                    button("Deny", "xmark", .danger, PermissionPrompt.deny)
                    button("Approve", "checkmark", .prominent, PermissionPrompt.approve)
                }
            }
        }
        .padding(.horizontal, 14).padding(.vertical, compact ? 6 : 10)
        .background(Palette.orange.opacity(0.08))
        .task {
            try? await Task.sleep(for: .milliseconds(500))
            settled = true
        }
    }

    /// Answered: the buttons rest, and come back when the prompt is still up after a while.
    private func rest() async {
        answered = true
        try? await Task.sleep(for: .seconds(6))
        answered = false
    }

    private func button(_ title: String, _ symbol: String, _ look: SpringyButton.Look, _ keys: [String]) -> some View {
        BounceButton(look: look, firm: true) {
            sending = true
            Task {
                let ok = await answer(keys)
                sending = false
                if ok { await rest() }
            }
        } label: {
            Group {
                if type.isAccessibilitySize { Text(title) } else { Label(title, systemImage: symbol) }
            }
            .fontWeight(.semibold).lineLimit(1).minimumScaleFactor(0.6).frame(maxWidth: .infinity)
        }
        .disabled(!reachable || !settled || sending)
        .accessibilityHint(prompt.detail.map { "\(prompt.title): \($0)" } ?? prompt.title)
    }
}

/// A list on the agent's screen that is no permission: a plan, /model, a folder to trust.
struct MenuBanner: View {
    let menu: AgentMenu
    let reachable: Bool
    let compact: Bool
    let pick: @MainActor (MenuPick) async -> Bool
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(menu.title).font(.subheadline.weight(.semibold))
                    if let text = menu.text, !compact { Text(text).font(.caption).foregroundStyle(.secondary).lineLimit(4) }
                }
                Spacer(minLength: 8)
                BounceButton { close() } label: { Image(systemName: "xmark").font(.footnote.weight(.semibold)) }
                    .disabled(!reachable)
                    .accessibilityLabel("Close the list")
            }
            MenuLines(menu: menu, first: false, enabled: reachable, compact: compact, pick: pick)
        }
        .padding(.horizontal, 14).padding(.vertical, compact ? 6 : 10)
        .background(Color.accentColor.opacity(0.06))
    }
}

/// The lines of a list, a button each. They wait half a second after another list appears, so a
/// tap meant for the last one does not land on it, and stand still while one is being picked.
struct MenuLines: View {
    let menu: AgentMenu
    /// The first line is the one to stand out: Yes, of a permission.
    let first: Bool
    let enabled: Bool
    let compact: Bool
    let pick: @MainActor (MenuPick) async -> Bool
    @State private var settled = false
    @State private var picking: Int?

    private var key: [String] { [menu.title] + menu.options.map(\.label) }

    var body: some View {
        Group {
            if menu.options.count > (compact ? 2 : 6) {
                ScrollView { lines }.frame(height: compact ? 108 : 300).scrollIndicatorsFlash(onAppear: true)
            } else {
                lines
            }
        }
        .task(id: key) {
            settled = false
            picking = nil
            try? await Task.sleep(for: .milliseconds(500))
            settled = true
        }
    }

    private var lines: some View {
        VStack(spacing: 6) {
            ForEach(Array(menu.options.enumerated()), id: \.offset) { i, o in
                BounceButton(look: look(i, o), firm: true) {
                    picking = i
                    let p = menu.pick(i)
                    Task {
                        _ = await pick(p)
                        picking = nil
                    }
                } label: {
                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(o.label).fontWeight(.semibold)
                            if let d = o.detail { Text(d).font(.caption).opacity(0.8) }
                        }
                        .multilineTextAlignment(.leading)
                        Spacer(minLength: 0)
                        if picking == i { ProgressView() } else if o.current == true { Image(systemName: "checkmark").accessibilityLabel("current") }
                    }
                    .font(.subheadline)
                }
                .disabled(!enabled || !settled || picking != nil)
            }
        }
    }

    private func look(_ i: Int, _ o: AgentMenu.Option) -> SpringyButton.Look {
        if o.label == "No" || o.label.hasPrefix("No,") { return .danger }
        return first && i == 0 ? .prominent : .tinted
    }
}

/// A send that did not go through; it stays until the user acts on it.
struct FailureBar: View {
    let failure: SendFailure
    /// Sends the draft again; nil where there is none (a key).
    var retry: (() -> Void)?
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: failure == .unconfirmed ? "questionmark.circle" : "exclamationmark.triangle").accessibilityHidden(true)
            Text(failure.text).frame(maxWidth: .infinity, alignment: .leading)
            if let retry, failure != .unconfirmed {
                BounceButton(look: .tinted) { retry() } label: { Text("Retry").fontWeight(.semibold) }
            }
            BounceButton { dismiss() } label: { Image(systemName: "xmark").foregroundStyle(.secondary) }
                .accessibilityLabel("Dismiss")
        }
        .font(.footnote)
        .foregroundStyle(Palette.orange)
        .padding(.leading, 12).padding(.trailing, 4)
        .background(Palette.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
        .padding(.horizontal, 10).padding(.top, 4)
    }
}

/// An agent that is not there: said, with the way back, instead of a spinner and a reply field.
struct GoneView: View {
    let presence: Presence
    /// Words that never got there: they can still be had.
    var draft = ""
    let onBack: () -> Void

    var body: some View {
        ContentUnavailableView {
            Label(presence.title, systemImage: presence == .ended ? "moon.zzz" : "bolt.horizontal.circle")
        } description: {
            Text(presence.detail)
        } actions: {
            BounceButton(look: .tinted) { onBack() } label: { Text("Back to the agents").fontWeight(.semibold) }
            if !draft.isEmpty {
                BounceButton { UIPasteboard.general.string = draft } label: { Text("Copy what you wrote") }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
