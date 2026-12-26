// The app's frame: the agents and one of them. A stack on a phone, a split view on an iPad (by
// the device, not by the width: a large phone on its side is wide too, and a sidebar is wrong
// there; the split view folds into a stack by itself when an iPad window gets narrow). Both show
// the one `selected`, so a push, a link, a turn or a resize all lead to the same place. One
// sheet at a time hangs here, so a link that arrives while a sheet is open replaces it.
import SwiftUI

struct RootSheet: Identifiable {
    enum Kind {
        case settings
        case pair((relay: String, code: String)?)
        case approve((relay: String, code: String)?)
    }

    let id = UUID() // each request is a new sheet, the same link twice too
    let kind: Kind
    init(_ kind: Kind) { self.kind = kind }
}

struct RootView: View {
    @Environment(Relay.self) private var relay
    @Environment(Settings.self) private var settings
    @Environment(LockGate.self) private var lock
    @State private var selected: Target?
    @State private var sheet: RootSheet?

    private let split = UIDevice.current.userInterfaceIdiom == .pad

    var body: some View {
        frame
            .environment(\.openPair) { show(.pair(nil)) }
            .sheet(item: $sheet) { s in
                NavigationStack {
                    switch s.kind {
                    case .settings: SettingsView(open: show)
                    case .pair(let p): PairView(prefill: p)
                    case .approve(let p): ApproveView(prefill: p)
                    }
                }
            }
            .onAppear {
                if !settings.isConfigured, sheet == nil { show(.pair(nil)) }
                relay.connect()
                relay.expireMutes()
                // development: `simctl launch … -open Home:%12` opens a pane straight away
                if let o = UserDefaults.standard.string(forKey: "open"), let i = o.firstIndex(of: ":") {
                    selected = Target(instance: String(o[..<i]), pane: String(o[o.index(after: i)...]))
                }
            }
            .onOpenURL { open($0) }
            .onChange(of: lock.locked) { _, locked in // a pairing or a join the lock held back
                guard !locked, let url = lock.pendingURL else { return }
                lock.pendingURL = nil
                open(url)
            }
            // initial: a tapped push that started the app was handled before this view was there
            .onChange(of: relay.pendingOpen, initial: true) { _, t in
                guard let t else { return }
                sheet = nil
                selected = t
                relay.pendingOpen = nil
            }
    }

    @ViewBuilder private var frame: some View {
        if split {
            NavigationSplitView {
                InstancesView(selection: $selected, open: show)
                    .navigationSplitViewColumnWidth(min: 300, ideal: 340, max: 420)
            } detail: {
                if let selected {
                    agent(selected)
                } else {
                    ContentUnavailableView("No agent chosen", systemImage: "terminal", description: Text("Pick one from the list."))
                }
            }
        } else {
            NavigationStack(path: Binding(get: { selected.map { [$0] } ?? [] }, set: { selected = $0.last })) {
                InstancesView(open: show)
                    .navigationDestination(for: Target.self) { agent($0) }
            }
        }
    }

    /// Its own identity per agent: a push that swaps one for another starts afresh, so no notice,
    /// question or switch of the first is left on the second.
    private func agent(_ t: Target) -> some View {
        AgentView(target: t) { selected = nil }.id(t)
    }

    private func show(_ kind: RootSheet.Kind) { sheet = RootSheet(kind) }

    /// The Live Activity: flok://agent?instance=…&pane=…; the pairing QR: flok://pair?…; a Mac's
    /// join QR: flok://link?…. The two that act (a pairing replaces this phone's key, a join lets
    /// a Mac into the tenant) wait while the app is locked, and both ask before they do; opening
    /// an agent navigates under the cover and is there after the unlock.
    private func open(_ url: URL) {
        if let p = FlokLink.pairing(url) {
            if lock.locked { lock.pendingURL = url; return }
            show(.pair(p))
        } else if let l = FlokLink.linking(url) {
            if lock.locked { lock.pendingURL = url; return }
            show(.approve(l))
        } else if let t = FlokLink.target(url) {
            relay.pendingOpen = Target(instance: t.instance, pane: t.pane)
        } else {
            sheet = nil
            selected = nil
        }
    }
}
