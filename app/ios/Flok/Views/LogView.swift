// The log of an agent's session: a card per prompt with its time and the answer in a line, the
// newest at the bottom; a tap opens the turn in full. Read on the agent's machine when it is
// looked at, across a /clear; nothing of it is kept on the relay or here.
import SwiftUI

struct LogView: View {
    let target: Target
    var onTap: () -> Void = {}
    @Environment(Relay.self) private var relay
    @Environment(\.scenePhase) private var phase
    @State private var log = LogPages()
    @State private var failure: String?
    @State private var older = false // a page of earlier turns is on its way
    @State private var opened: LogTurn?
    @State private var follow = BottomFollower()

    /// How often the newest page is asked for; unchanged, the answer is a few bytes.
    private static let every: Duration = .seconds(3)

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.vertical) {
                // not lazy, for the same reason as the feed's: an exact end to scroll to
                VStack(alignment: .leading, spacing: 10) {
                    if log.more { earlier(proxy) }
                    ForEach(Array(log.turns.enumerated()), id: \.element.id) { i, t in
                        if let day = Self.day(t, after: i > 0 ? log.turns[i - 1] : nil) { divider(day, nil) }
                        if let c = t.cleared { divider("Cleared at \(c.formatted(date: .omitted, time: .shortened))", "eraser") }
                        Button { Haptics.tap(); opened = t } label: { LogRow(turn: t, running: log.running(t), blocked: log.state == "blocked") }
                            .buttonStyle(.plain)
                            .id(t.id)
                    }
                    Color.clear.frame(width: 1, height: 1).id("bottom")
                }
                .padding(.horizontal, 14).padding(.vertical, 10)
                .frame(maxWidth: FeedView.readable, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .background(Color(UIColor.systemBackground))
            .scrollDismissesKeyboard(.immediately)
            .onTapGesture { onTap() }
            .modifier(BottomAnchor())
            .modifier(FollowWatch(follow: follow))
            .onChange(of: log.turns.last) { _, _ in if follow.following { toBottom(proxy) } }
            .overlay(alignment: .bottomTrailing) {
                if !follow.following, !log.turns.isEmpty {
                    Button {
                        follow.resume()
                        toBottom(proxy)
                    } label: {
                        Image(systemName: "arrow.down").fontWeight(.semibold).frame(width: 44, height: 44)
                    }
                    .background(.thinMaterial, in: Circle())
                    .padding(12)
                    .accessibilityLabel("Back to the latest prompt")
                }
            }
            .overlay { placeholder }
            .overlay(alignment: .top) {
                if let failure, !log.turns.isEmpty {
                    Text(failure).font(.footnote).foregroundStyle(Palette.orange).padding(8)
                        .background(.thinMaterial, in: RoundedRectangle(cornerRadius: 10)).padding(8)
                }
            }
        }
        .task(id: phase) { // only while it is looked at
            while phase == .active, !Task.isCancelled {
                await refresh()
                try? await Task.sleep(for: failure == nil ? Self.every : Self.every * 3)
            }
        }
        .sheet(item: $opened) { t in LogTurnView(target: target, turns: log.turns, turn: t, state: log) }
    }

    private func refresh() async {
        do {
            log.take(newest: try await relay.log(target, tag: log.tag))
            failure = nil
        } catch {
            if !Task.isCancelled { failure = error.localizedDescription }
        }
    }

    private func earlier(_ proxy: ScrollViewProxy) -> some View {
        Button {
            guard !older, let first = log.turns.first?.id else { return }
            Haptics.tap()
            older = true
            Task {
                defer { older = false }
                do {
                    let page = try await relay.log(target, before: first)
                    log.take(older: page, before: first)
                    follow.settle()
                    await Task.yield()
                    proxy.scrollTo(first, anchor: .top) // what was on screen stays there
                } catch {
                    failure = error.localizedDescription
                }
            }
        } label: {
            HStack(spacing: 8) {
                if older { ProgressView().controlSize(.small) } else { Image(systemName: "arrow.up") }
                Text("Earlier prompts")
            }
            .font(.footnote.weight(.medium)).frame(maxWidth: .infinity, minHeight: 44)
        }
        .disabled(older)
    }

    private func divider(_ text: String, _ symbol: String?) -> some View {
        HStack(spacing: 8) {
            line
            if let symbol { Image(systemName: symbol) }
            Text(text).fixedSize()
            line
        }
        .font(.caption).foregroundStyle(.secondary).padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }

    private var line: some View { Rectangle().fill(Color(UIColor.separator)).frame(height: 0.5) }

    /// The day a turn opens in the list: its date where it differs from the turn before.
    nonisolated static func day(_ t: LogTurn, after prev: LogTurn?, calendar: Calendar = .current, now: Date = .now) -> String? {
        guard let at = t.at else { return nil }
        if let before = prev?.at, calendar.isDate(at, inSameDayAs: before) { return nil }
        if calendar.isDate(at, inSameDayAs: now) { return "Today" }
        if let y = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(at, inSameDayAs: y) { return "Yesterday" }
        return at.formatted(.dateTime.weekday(.wide).day().month(.wide))
    }

    @ViewBuilder private var placeholder: some View {
        if log.turns.isEmpty {
            VStack(spacing: 8) {
                if let why = failure ?? log.note {
                    Image(systemName: "text.page.slash").font(.title2)
                    Text(why).multilineTextAlignment(.center)
                } else if log.loaded {
                    Text("No prompts in this session yet.")
                } else {
                    ProgressView("reading the session…")
                }
            }
            .font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 24)
        }
    }

    private func toBottom(_ proxy: ScrollViewProxy) {
        follow.settle()
        withAnimation(.linear(duration: 0.1)) { proxy.scrollTo("bottom", anchor: .bottom) }
    }
}

/// One turn in the list: who asked and when, the prompt, the answer under it.
struct LogRow: View {
    let turn: LogTurn
    var running = false
    var blocked = false
    @ScaledMetric(relativeTo: .caption) private var signWidth = 16.0

    private var from: String? { turn.prompts?.first?.from }
    private var tint: Color { from == nil ? Palette.cyan : Palette.purple }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                if let at = turn.at { Text(at.formatted(date: .omitted, time: .shortened)).monospacedDigit().foregroundStyle(.secondary) }
                Text(from.map { "From \($0)" } ?? "You").fontWeight(.semibold).foregroundStyle(tint).lineLimit(1)
                Spacer(minLength: 8)
                Text(turn.measure(running: running)).foregroundStyle(.secondary).lineLimit(1).layoutPriority(1)
            }
            .font(.caption)
            ForEach(Array((turn.prompts ?? []).enumerated()), id: \.offset) { i, p in
                if i > 0, p.from != from { Text(p.from.map { "From \($0)" } ?? "You").font(.caption.weight(.semibold)).foregroundStyle(.secondary) }
                Text(p.text).font(.callout.weight(.medium)).lineLimit(3).multilineTextAlignment(.leading)
            }
            answer
            if let later = turn.later, !later.isEmpty {
                line("arrow.turn.down.right", .secondary, (turn.laterAt.map { $0.formatted(date: .omitted, time: .shortened) + " " } ?? "") + later, lines: 2)
                    .accessibilityLabel("Later: \(later)")
            }
            if running {
                if blocked {
                    line("exclamationmark.circle.fill", Palette.orange, "waits for you", lines: 1)
                } else {
                    line("circle.dotted", Palette.cyan, turn.doing.map { "working · \($0)" } ?? "working", lines: 1)
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(UIColor.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
        .overlay(alignment: .leading) { UnevenRoundedRectangle(topLeadingRadius: 10, bottomLeadingRadius: 10).fill(tint).frame(width: 3) }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint("Shows the turn in full")
    }

    @ViewBuilder private var answer: some View {
        let reply = turn.reply ?? ""
        if turn.interrupted {
            line("xmark", Palette.orange, reply.isEmpty ? "interrupted" : "interrupted · \(reply)", lines: 2)
        } else if !reply.isEmpty {
            // said on the way while it runs, unless background work woke it after its answer
            let done = !running || turn.later?.isEmpty == false
            line(done ? "checkmark" : "ellipsis", done ? Palette.green : .secondary, reply, lines: 3)
        } else if !running {
            line("minus", .secondary, "no written answer", lines: 1)
        }
    }

    private func line(_ symbol: String, _ color: Color, _ text: String, lines: Int) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: symbol).font(.caption.weight(.semibold)).foregroundStyle(color).frame(width: signWidth).accessibilityHidden(true)
            Text(text).font(.footnote).foregroundStyle(.secondary).lineLimit(lines).multilineTextAlignment(.leading)
        }
    }
}

/// One turn in full, drawn as the feed draws it, with the way to the turns around it.
struct LogTurnView: View {
    let target: Target
    let turns: [LogTurn]
    @State var turn: LogTurn
    let state: LogPages
    @Environment(Relay.self) private var relay
    @Environment(\.dismiss) private var dismiss
    @State private var detail: LogAnswer.Detail?
    @State private var failure: String?

    private var index: Int? { turns.firstIndex { $0.id == turn.id } }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if let detail {
                        if detail.cut == true {
                            Text("A very long turn: its oldest tool lines are left out.").font(.caption).foregroundStyle(.secondary)
                        }
                        ForEach(detail.items ?? []) { FeedRow(item: $0, target: target) }
                    } else if let failure {
                        Text(failure).font(.footnote).foregroundStyle(.secondary).frame(maxWidth: .infinity).padding(.top, 40)
                    } else {
                        ProgressView().frame(maxWidth: .infinity).padding(.top, 40)
                    }
                }
                .padding(.horizontal, 14).padding(.vertical, 10)
                .frame(maxWidth: FeedView.readable, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .id(turn.id) // another turn starts at its top
            .navigationTitle(turn.at.map { FeedRow.time($0) } ?? "Turn")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) { Button("Done") { dismiss() } }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    step(-1, "chevron.up", "Previous prompt")
                    step(1, "chevron.down", "Next prompt")
                }
            }
        }
        .task(id: turn.id) {
            detail = nil
            failure = nil
            repeat { // a turn that still runs grows while it is read
                do {
                    let d = try await relay.log(target, turn: turn.cursor).detail
                    if d != nil { detail = d }
                    failure = nil
                } catch {
                    if !Task.isCancelled, detail == nil { failure = error.localizedDescription }
                }
                try? await Task.sleep(for: .seconds(4))
            } while !Task.isCancelled && state.running(turn) && detail?.turn.open != false
        }
    }

    private func step(_ d: Int, _ symbol: String, _ label: String) -> some View {
        let to = index.map { $0 + d }
        return Button { if let to, turns.indices.contains(to) { Haptics.tap(); turn = turns[to] } } label: { Image(systemName: symbol) }
            .disabled(!(to.map(turns.indices.contains) ?? false))
            .accessibilityLabel(label)
    }
}
