// Every instance with its agents; the filter in the corner narrows them to the ones that need
// you, or the ones doing something, in attention order.
import SwiftUI

struct InstancesView: View {
    @Environment(Relay.self) private var relay
    @Environment(Settings.self) private var settings
    /// The split view's selection on an iPad; nil on a phone, whose rows push.
    var selection: Binding<Target?>?
    let open: (RootSheet.Kind) -> Void
    @AppStorage("agentFilter") private var filterRaw = 0
    private var filter: AgentFilter { AgentFilter(rawValue: filterRaw) }

    /// One switch of the filter as a binding for the menu's checkmarks.
    private func switched(_ flag: AgentFilter) -> Binding<Bool> {
        Binding(get: { filter.contains(flag) }, set: { on in
            var f = filter
            if on { f.insert(flag) } else { f.remove(flag) }
            filterRaw = f.rawValue
        })
    }

    var body: some View {
        Group {
            if let selection { List(selection: selection) { rows } } else { List { rows } }
        }
        .listStyle(.insetGrouped)
        .safeAreaInset(edge: .top, spacing: 0) { if settings.isConfigured { ConnectionStripView() } }
        .overlay {
            if !settings.isConfigured {
                ContentUnavailableView {
                    Label("Your agents, on this phone", systemImage: "qrcode")
                } description: {
                    Text("flok shows the agents in your tmux and tells you when one needs you. Run `flok phone pair` on a computer that runs flok and scan the code it shows.")
                } actions: {
                    BounceButton(look: .prominent) { open(.pair(nil)) } label: { Text("Pair").fontWeight(.semibold) }
                    BounceButton { open(.settings) } label: { Text("Settings") }
                }
            } else if relay.instances.isEmpty, relay.state == .connected {
                ContentUnavailableView("No computer has linked in yet", systemImage: "desktopcomputer",
                                       description: Text("Run `flok link join` on one and approve it here, under Settings."))
            }
        }
        .navigationTitle("flok")
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    Toggle(isOn: switched(.needsYou)) { Label("Needs you", systemImage: "bell.badge") }
                    Toggle(isOn: switched(.active)) { Label("Active", systemImage: "bolt") }
                    Divider()
                    Button { filterRaw = 0 } label: { Label("All agents", systemImage: "line.3.horizontal.decrease") }
                        .disabled(filter.isEmpty)
                } label: {
                    Label(filter.title, systemImage: filter.icon)
                        .symbolVariant(filter.isEmpty ? .none : .fill)
                }
                .accessibilityLabel("Filter: \(filter.title)")
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button { open(.settings) } label: { Label("Settings", systemImage: "gearshape") }
            }
        }
        .refreshable { await relay.refresh() }
    }

    @ViewBuilder private var rows: some View {
        ForEach(relay.instances) { inst in
            Section {
                let agents = shown(inst)
                if agents.isEmpty {
                    Text(inst.snap == nil && !inst.online ? "its agents show up when it links" : filter.emptyText).foregroundStyle(.secondary).font(.footnote)
                }
                ForEach(agents) { a in
                    NavigationLink(value: Target(instance: inst.name, pane: a.paneRef)) {
                        AgentRow(agent: a, muted: settings.notificationPrefs.mute(instance: inst.name, host: a.host, agent: a.name) != nil, live: relay.isLive(inst, a))
                            .contentShape(Rectangle())
                    }
                }
            } header: {
                InstanceHeader(instance: inst, live: relay.live)
            }
        }
    }

    private func shown(_ inst: InstanceState) -> [Agent] { filter.apply(inst.agents) }
}

struct InstanceHeader: View {
    let instance: InstanceState
    var live = true
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(alignment: .firstTextBaseline))
        layout {
            HStack(alignment: .firstTextBaseline) {
                dot.accessibilityHidden(true)
                Text(instance.name).font(.headline).textCase(nil)
                if let h = instance.hostname, !h.isEmpty, h != instance.name {
                    Text(h.split(separator: ".").first.map(String.init) ?? h).foregroundStyle(.secondary).textCase(nil).lineLimit(1)
                }
            }
            if !typeSize.isAccessibilitySize { Spacer(minLength: 8) }
            Text(Self.words(instance)).foregroundStyle(instance.online && live && instance.unseen > 0 ? Palette.orange : .secondary).textCase(nil)
        }
        .font(.subheadline)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var dot: some View {
        if instance.switchedOff { // a ring, like the sidebar's mark for a link switched off
            Circle().strokeBorder(Palette.comment, lineWidth: 1.5).frame(width: 8, height: 8)
        } else {
            Circle().fill(instance.online && live ? Palette.green : Palette.comment).frame(width: 8, height: 8)
        }
    }

    /// "2 of 4 waiting", "4 agents", "offline since 14:02".
    nonisolated static func words(_ i: InstanceState) -> String {
        guard i.online else {
            let word = i.switchedOff ? "off" : "offline"
            guard i.since.timeIntervalSince1970 > 0 else { return word } // joined, never linked
            return "\(word) since \(i.since.formatted(date: Calendar.current.isDateInToday(i.since) ? .omitted : .abbreviated, time: .shortened))"
        }
        let n = i.agents.count
        if i.unseen > 0 { return "\(i.unseen) of \(n) waiting" }
        return n == 1 ? "1 agent" : "\(n) agents"
    }
}

struct AgentRow: View {
    let agent: Agent
    var muted = false
    /// Its state is the present; otherwise the row is dimmed and its clock stands still.
    var live = true
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .body) private var glyphWidth: CGFloat = 18

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            StateGlyph(state: agent.state, failed: agent.failed, live: live)
                .foregroundStyle(StateStyle.color(agent))
                .font(.system(.body, design: .monospaced))
                .fixedSize()
                .frame(width: glyphWidth)
                .accessibilityHidden(true)
            if typeSize.isAccessibilitySize { // everything under each other: nothing is cut
                VStack(alignment: .leading, spacing: 4) {
                    title
                    status
                    HStack(spacing: 10) { marks }
                }
            } else {
                VStack(alignment: .leading, spacing: 2) {
                    title
                    status.lineLimit(1)
                }
                Spacer(minLength: 8)
                VStack(alignment: .trailing, spacing: 2) { marks }
            }
        }
        .opacity(live ? 1 : 0.55)
        .accessibilityElement(children: .combine)
    }

    private var title: some View {
        HStack(spacing: 6) {
            if let h = agent.host, !h.isEmpty {
                Text(h).foregroundStyle(Palette.purple).font(.caption)
            }
            Text(agent.name).fontWeight(agent.unseen > 0 ? .semibold : .regular)
            if muted {
                Image(systemName: "bell.slash").font(.caption2).foregroundStyle(.secondary).accessibilityLabel("muted")
            }
        }
    }

    private var status: some View {
        let session = agent.sessionName.flatMap { $0.isEmpty || $0 == agent.name ? nil : $0 }
        return (Text(StateStyle.label(agent)).foregroundStyle(StateStyle.color(agent)) + Text(session.map { " · \($0)" } ?? "").foregroundStyle(.secondary))
            .font(.footnote)
    }

    @ViewBuilder private var marks: some View {
        if agent.unseen > 0 {
            Text("\(agent.unseen)")
                .font(.caption2.bold())
                .padding(.horizontal, 6).padding(.vertical, 2)
                .background(Palette.orange, in: Capsule())
                .foregroundStyle(Palette.onAccent)
                .accessibilityLabel("\(agent.unseen) not seen")
        }
        if live, agent.state == .working || agent.state == .blocked {
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                Text(elapsed(since: agent.stateSince, now: ctx.date)).font(.caption2).foregroundStyle(.secondary).monospacedDigit()
            }
        }
    }
}
