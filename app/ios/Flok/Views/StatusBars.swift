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
    /// The agent can be reached: its instance and its host are connected.
    let reachable: Bool
    let compact: Bool
    /// Sends the keys for this very prompt; true when they were typed.
    let answer: @MainActor (_ keys: [String]) async -> Bool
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

    private func button(_ title: String, _ symbol: String, _ look: SpringyButton.Look, _ keys: [String]) -> some View {
        BounceButton(look: look, firm: true) {
            sending = true
            Task {
                answered = await answer(keys)
                sending = false
                guard answered else { return }
                try? await Task.sleep(for: .seconds(6)) // the prompt is still up: let the user try again
                answered = false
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
