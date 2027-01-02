// One agent: its state, its feed or live screen, and the keys to answer it; a permission it asks
// for with Approve and Deny; a reply typed, dictated or with pictures. What is written is kept
// per agent (Drafts) until the agent has it. Every answer says what was on screen when it was
// given (AnswerExpect): the buttons take it as they are drawn, not when they are handled.
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct AgentView: View {
    let target: Target
    /// Back to the list: the stack's path on a phone, the split view's selection on an iPad.
    var onBack: () -> Void = {}
    @Environment(Relay.self) private var relay
    @Environment(Settings.self) private var settings
    @Environment(LockGate.self) private var lock
    @Environment(\.verticalSizeClass) private var vClass
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.scenePhase) private var phase
    @Environment(\.openURL) private var openURL
    @State private var notice: String?
    @State private var failure: SendFailure? // of a key or a form; a draft carries its own
    @State private var ask: Ask?
    @State private var inputChoice: Bool? // the user's show/hide of the bottom; nil = the orientation's default
    @State private var askedAtOpen: Bool? // it waited for a permission when it was opened: its screen, then
    @State private var paneThisVisit: AgentPane?
    @State private var showPhotos = false
    @State private var showCamera = false
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var voice = Voice()
    @State private var voiceBase = "" // what the field held before the microphone was pressed
    @State private var showVoiceLanguages = false // Settings › Voice › Languages, from the mic's menu
    @State private var form: OpenForm? // the agent's question form, filled in natively
    @State private var clipboardHasImage = UIPasteboard.general.hasImages // shows the paste button
    @State private var keysChoice: Bool? // the user's show/hide of the key row; nil = what the agent waits for decides
    @State private var writing = false // the full-screen editor is open
    @State private var sendAfter: SendAfter? // Send was tapped in the editor: done once it is closed, as a question may follow
    @FocusState private var typing: Bool

    /// A question before something is sent, with what the user saw when they asked for it.
    private struct Ask {
        enum What {
            case interrupt
            case escape
            case send(SendCheck)
        }
        var what: What
        var seen: AnswerExpect?
    }

    private struct SendAfter { var seen: AnswerExpect? }

    private struct OpenForm: Identifiable {
        let id = UUID()
        var name: String
        var form: QuestionForm
        var seen: AnswerExpect
    }

    private var found: (InstanceState, Agent)? { relay.agent(target) }
    private var seen: AnswerExpect? { found.map { AnswerExpect($0.1) } }
    private var name: String { found?.1.name ?? relay.names[target] ?? "Agent" }
    private var draft: Draft { relay.drafts[target] }
    private var isLive: Bool { found.map { relay.isLive($0.0, $0.1) } ?? false }
    /// Landscape on a phone: little height, so the chrome shrinks to two thin strips.
    private var compact: Bool { vClass == .compact }
    private var inputShown: Bool { inputChoice ?? !compact }
    /// The list on the agent's screen, where its instance takes a pick from it. A question form
    /// has its own sheet.
    private var menu: AgentMenu? {
        guard let (inst, a) = found, inst.takesPicks, !a.asksForm else { return nil }
        return relay.menus[target]
    }
    private var keysShown: Bool {
        KeysChooser.pick(choice: keysChoice, agent: found?.1, takesForms: found?.0.takesForms ?? false, menu: menu != nil)
    }
    /// The send button's place holds Stop while the agent works and nothing is written.
    private var offersStop: Bool { found?.1.state == .working && !draft.hasContent && !draft.sending && !voice.listening }
    private var takesFiles: Bool { found?.0.takesFiles ?? false }
    /// Whether there is a feed to switch to: the instance sends one, and it did not say this
    /// agent has none (a note alone: Copilot, no hooks, a plain-mode host). Without one the
    /// screen is all there is, and the switch stays out of the way.
    private var hasFeed: Bool { (found?.0.sendsFeed ?? false) && relay.feeds[target]?.empty != true }
    /// The log is read from what the feed is read from: an agent without the one has not the other.
    private var hasLog: Bool { hasFeed && (found?.0.answersLog ?? false) }
    private var shownPane: AgentPane {
        PaneChooser.pick(hasFeed: hasFeed, hasLog: hasLog, thisVisit: paneThisVisit, askedAtOpen: askedAtOpen ?? (found?.1.asksPermission ?? false),
                         remembered: settings.pane(for: target.key).flatMap(AgentPane.init(rawValue:)), openOnScreen: settings.openOnScreen)
    }

    var body: some View {
        let seen = seen // as drawn: what every button below says it answers
        let presence = relay.presence(target)
        return VStack(spacing: 0) {
            if compact {
                compactBar(seen)
            } else {
                header
            }
            Divider()
            ConnectionStripView()
            if presence == .here || presence == .loading {
                if let (inst, a) = found, let prompt = PermissionPrompt(a) {
                    PermissionBanner(prompt: prompt, menu: menu, reachable: isLive, compact: compact) { keys in
                        await send(keys: keys, seen: prompt.expect, quiet: true)
                    } pick: { await send(pick: $0, seen: prompt.expect, quiet: true) }
                        .id(prompt.expect)
                    if !isLive, relay.live { unreachable(inst, a) }
                    Divider()
                } else if let (inst, a) = found, a.asksForm {
                    formBanner(inst, a)
                    Divider()
                } else if let menu {
                    MenuBanner(menu: menu, reachable: isLive, compact: compact) { await send(pick: $0, seen: seen, quiet: true) }
                        close: { Task { await send(keys: ["Escape"], seen: seen, quiet: true) } }
                    Divider()
                }
                switch shownPane {
                case .feed:
                    FeedView(state: relay.feeds[target], target: target) { typing = false } // a tap puts the keyboard away
                case .log:
                    LogView(target: target) { typing = false }.id(target)
                case .screen:
                    ScreenView(text: relay.screens[target], fontSize: settings.fontSize, wrap: settings.wrapLines, onZoom: { settings.fontSize = $0 })
                        .onTapGesture { typing = false }
                }
                Divider()
                bottom(seen)
                    .confirmationDialog(askTitle, isPresented: Binding(get: { ask != nil }, set: { if !$0 { ask = nil } }), titleVisibility: .visible, presenting: ask) { q in
                        switch q.what {
                        case .interrupt: Button("Interrupt", role: .destructive) { Task { await send(keys: ["C-c"], seen: q.seen) } }
                        case .escape: Button("Stop (Esc)", role: .destructive) { Task { await send(keys: ["Escape"], seen: q.seen) } }
                        case .send(let check):
                            Button("Send anyway", role: .destructive) {
                                var force = false
                                if case .permission = check { force = true }
                                Task { await deliver(seen: q.seen, force: force) }
                            }
                        }
                    } message: { q in
                        if case .send(let check) = q.what, !check.detail.isEmpty { Text(check.detail) }
                    }
            } else {
                GoneView(presence: presence, draft: draft.text, onBack: onBack)
            }
        }
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(compact ? .hidden : .visible, for: .navigationBar)
        .toolbar {
            if found != nil {
                ToolbarItem(placement: .topBarTrailing) { textMenu }
                ToolbarItem(placement: .topBarTrailing) { actionMenu(seen) }
            }
        }
        .photosPicker(isPresented: $showPhotos, selection: $photoItems, maxSelectionCount: max(1, AttachedFile.maxCount - draft.files.count), matching: .images)
        .onChange(of: photoItems) { _, items in
            guard !items.isEmpty else { return }
            photoItems = []
            Task { await attach(items) }
        }
        .fullScreenCover(isPresented: $showCamera) {
            CameraPicker { image in
                showCamera = false
                if let image { attach(AttachedFile.image(image, name: "photo")) }
            }
            .ignoresSafeArea()
        }
        .sheet(isPresented: $showVoiceLanguages) { NavigationStack { VoiceLanguagesView() } }
        .sheet(isPresented: $writing, onDismiss: {
            guard let s = sendAfter else { return }
            sendAfter = nil
            trySend(s.seen)
        }) {
            ReplyEditor(name: name, text: Binding(get: { draft.text }, set: { write($0) }), sending: draft.sending) {
                sendAfter = SendAfter(seen: self.seen)
                writing = false
            }
        }
        .sheet(item: $form) { f in
            QuestionFormView(agentName: f.name, form: f.form) { body in await submitForm(body, seen: f.seen) }
        }
        .task(id: target) {
            relay.subscribe(target)
            Notifications.shared.opened(target)
            await seenIfUnseen()
        }
        .onDisappear {
            relay.unsubscribe(target)
            voice.cancel()
        }
        .onChange(of: found != nil, initial: true) { _, here in
            if here, askedAtOpen == nil { askedAtOpen = found?.1.asksPermission }
        }
        // Looking at the agent here is looking at it: as focusing its pane in tmux, it is marked
        // seen when it opens, when it finishes while open, and when the app comes back to it;
        // not while the app lock's cover is up, nobody saw it then.
        .onChange(of: found?.1.unseen ?? 0) { _, n in if n > 0 { Task { await seenIfUnseen() } } }
        .onChange(of: phase) { _, p in
            if p == .active {
                clipboardHasImage = UIPasteboard.general.hasImages // copied in another app meanwhile
                Task { await seenIfUnseen() }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: UIPasteboard.changedNotification)) { _ in
            clipboardHasImage = UIPasteboard.general.hasImages
        }
        .onChange(of: lock.locked) { _, l in if !l { Task { await seenIfUnseen() } } }
        .onChange(of: compact) { _, _ in inputChoice = nil } // a turn of the phone goes back to that orientation's default
        // the question was answered elsewhere (on the Mac, with the keys) or replaced by another:
        // the sheet's copy is stale, so it goes, with a word
        .onChange(of: found?.1.form) { old, new in
            if form != nil, old != nil, new != old {
                form = nil
                flash(new == nil ? "the question is answered" : "the agent asks something else now")
            }
        }
        // a new wait: keys put away before it may be needed now
        .onChange(of: seen) { _, now in if now?.isBlocked == true, keysChoice == false { keysChoice = nil } }
        .onChange(of: voice.live) { _, live in if voice.listening { write(voiceBase + live) } } // the words as they come
    }

    // MARK: the bottom: keys, reply, what went wrong

    @ViewBuilder private func bottom(_ seen: AnswerExpect?) -> some View {
        if let failure { FailureBar(failure: failure) { self.failure = nil } }
        if let f = draft.failure {
            FailureBar(failure: f, retry: { trySend(seen) }) { relay.drafts[target].failure = nil }
        }
        if let e = voice.lastError { voiceBar(e) }
        if inputShown {
            // A place for each: the keys when they are of use, the field at the full width, its
            // buttons under it. Nothing floats over anything (the keyboard's own toolbar did, over
            // the send button, on iOS 26 and later). Landscape has the width and not the height.
            if keysShown {
                KeyBar(form: found?.1.asksForm ?? false) { key in press(key, seen: seen) }
            }
            attachmentRow
            if !voice.listening, let words = Suggestion.offered(relay.suggestions[target], agent: found?.1, live: isLive, draft: draft) {
                suggestionButton(words, seen)
            }
            let row = compact && !typeSize.isAccessibilitySize
            let layout = row ? AnyLayout(HStackLayout(alignment: .bottom, spacing: 6)) : AnyLayout(VStackLayout(spacing: 6))
            layout { // one layout that changes, not two: the field keeps the keyboard when the phone turns
                field(seen)
                HStack(spacing: 6) { controls(seen, spread: !row) }
            }
            .padding(.horizontal, 10).padding(.vertical, compact ? 2 : 6)
            .frame(maxWidth: 760)
            .layoutPriority(1) // what is being written comes before the feed, which would take half
            if let notice {
                Text(notice).font(.footnote).foregroundStyle(.secondary).padding(.bottom, 4)
            }
        } else {
            HStack {
                if let notice { Text(notice).font(.footnote).foregroundStyle(.secondary).lineLimit(1) }
                Spacer()
                BounceButton { inputChoice = true } label: { Image(systemName: "chevron.up").fontWeight(.semibold) }
                    .accessibilityLabel("Show the reply field")
            }
            .padding(.horizontal, 12)
        }
    }

    private var placeholder: String {
        switch voice.phase {
        case .starting: "one moment…"
        case .downloading: "downloading the language…"
        case .listening: "listening…"
        case .finishing, .cleaning: "tidying up…"
        case .idle: "type a reply, Enter sends it"
        }
    }

    /// What the agent proposes to say next: a tap writes it in the field, to change or to send.
    private func suggestionButton(_ words: String, _ seen: AnswerExpect?) -> some View {
        BounceButton(look: .tinted) { write(words) } label: {
            HStack(spacing: 8) {
                Image(systemName: "sparkles").accessibilityHidden(true)
                Text(words).lineLimit(compact ? 1 : 3).multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                Image(systemName: "arrow.down.left").font(.footnote.weight(.semibold)).accessibilityHidden(true)
            }
            .font(.subheadline)
        }
        .padding(.horizontal, 10).padding(.top, compact ? 2 : 6)
        .frame(maxWidth: 760)
        .accessibilityLabel("Suggested reply: \(words)")
        .accessibilityHint("Writes it in the reply field")
    }

    private func field(_ seen: AnswerExpect?) -> some View {
        HStack(alignment: .top, spacing: 0) {
            TextField(placeholder, text: Binding(get: { draft.text }, set: { typed($0, seen) }), axis: .vertical)
                .lineLimit(1...(compact ? 3 : typeSize.isAccessibilitySize ? 5 : 10))
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .submitLabel(.send)
                .focused($typing)
                .onSubmit { trySend(seen) }
                .padding(.horizontal, 10).padding(.vertical, 8)
                .frame(minHeight: SpringyButton.target)
                .accessibilityLabel("Reply")
            if typing || !draft.text.isEmpty, !voice.listening { // from the first word: only there is Return a new line
                BounceButton { typing = false; writing = true } label: { Image(systemName: "arrow.up.left.and.arrow.down.right").font(.footnote.weight(.semibold)) }
                    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
                    .accessibilityLabel("Write on the full screen")
            }
        }
        .background(Color(UIColor.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color(UIColor.separator), lineWidth: 1))
    }

    /// The buttons of the reply: what goes with it on the left, putting things away and sending
    /// it on the right.
    @ViewBuilder private func controls(_ seen: AnswerExpect?, spread: Bool) -> some View {
        Group {
            BounceButton(look: .tinted) { keysChoice = !keysShown } label: {
                HStack(spacing: 4) {
                    Text("Keys")
                    Image(systemName: keysShown ? "chevron.down" : "chevron.up").font(.caption2.weight(.bold))
                }
                .font(.subheadline.weight(.semibold)).fixedSize()
            }
            .accessibilityLabel(keysShown ? "Hide the keys" : "Show the keys")
            attachMenu
            if takesFiles, clipboardHasImage { pasteButton }
            VoiceButton(voice: voice, language: settings.voiceLocale, languages: VoiceLanguages.offered(chosen: settings.voiceLanguages, current: settings.voiceLocale),
                        onTap: { voiceTap(seen) }, onPick: { voicePick($0, seen) }, onMore: { showVoiceLanguages = true })
            if spread { Spacer(minLength: 0) }
            if typing {
                BounceButton { typing = false } label: { Image(systemName: "keyboard.chevron.compact.down") }
                    .accessibilityLabel("Hide the keyboard")
            } else {
                BounceButton { inputChoice = false } label: { Image(systemName: "chevron.down").fontWeight(.semibold) }
                    .accessibilityLabel("Hide the reply field")
            }
            if offersStop {
                BounceButton(look: .danger, firm: true) { ask = Ask(what: .escape, seen: seen) } label: { Image(systemName: "stop.fill") }
                    .modifier(Pulse(active: isLive)) // what is not connected may have finished long ago
                    .accessibilityLabel("Stop the agent")
            } else {
                BounceButton(look: .prominent, firm: true) { trySend(seen) } label: {
                    if draft.sending { ProgressView() } else { Image(systemName: "paperplane.fill") }
                }
                .disabled(!draft.hasContent || draft.sending)
                .keyboardShortcut(.return, modifiers: .command)
                .accessibilityLabel(draft.sending ? "Sending" : "Send")
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    }

    @ViewBuilder private var attachmentRow: some View {
        let files = draft.files
        if files.count == 1, let f = files.first {
            AttachmentChip(file: f) { relay.drafts[target].detach(0) }.padding(.horizontal, 10)
        } else if !files.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(Array(files.enumerated()), id: \.offset) { i, f in
                        AttachmentChip(file: f) { relay.drafts[target].detach(i) }.frame(width: 230)
                    }
                }
                .padding(.horizontal, 10)
            }
        }
    }

    /// Why the microphone does not listen, with the way to the switch when it was not allowed.
    private func voiceBar(_ error: String) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "mic.slash").accessibilityHidden(true)
            Text(error.prefix(1).uppercased() + error.dropFirst()).frame(maxWidth: .infinity, alignment: .leading)
            if voice.denied, let url = URL(string: UIApplication.openSettingsURLString) {
                BounceButton(look: .tinted) { openURL(url) } label: { Text("Settings").fontWeight(.semibold) }
            }
            BounceButton { voice.clearError() } label: { Image(systemName: "xmark").foregroundStyle(.secondary) }
                .accessibilityLabel("Dismiss")
        }
        .font(.footnote).foregroundStyle(Palette.orange)
        .padding(.leading, 12).padding(.trailing, 4)
        .background(Palette.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 10))
        .padding(.horizontal, 10).padding(.top, 4)
    }

    // MARK: the top

    /// Portrait: the agent's state under the navigation bar.
    @ViewBuilder private var header: some View {
        if let (inst, a) = found {
            let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8)) : AnyLayout(HStackLayout(spacing: 10))
            layout {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    StateGlyph(state: a.state, failed: a.failed, live: isLive).foregroundStyle(StateStyle.color(a)).font(.system(.title3, design: .monospaced)).fixedSize()
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(StateStyle.label(a)).foregroundStyle(StateStyle.color(a)).font(.subheadline.weight(.medium))
                        Text(place(inst, a)).font(.caption).foregroundStyle(.secondary).lineLimit(typeSize.isAccessibilitySize ? 3 : 1)
                    }
                }
                .opacity(isLive ? 1 : 0.55)
                if !typeSize.isAccessibilitySize { Spacer(minLength: 4) }
                if !inst.online {
                    OfflineLabel(instance: inst).font(.caption)
                }
                if hasFeed { paneSwitch }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12).padding(.vertical, 8)
        }
    }

    private func place(_ inst: InstanceState, _ a: Agent) -> String {
        var s = inst.name
        if let h = a.host, !h.isEmpty { s += " / \(h)" }
        return ([s] + [a.sessionName, a.kind, a.paneId].compactMap { $0 }.filter { !$0.isEmpty }).joined(separator: " · ")
    }

    private func unreachable(_ inst: InstanceState, _ a: Agent) -> some View {
        Text(inst.online ? "\(a.host ?? inst.name) is not connected: an answer has to wait." : "\(inst.name) is \(inst.switchedOff ? "switched off" : "offline"): an answer has to wait.")
            .font(.footnote).foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 14).padding(.bottom, 8)
            .background(Palette.orange.opacity(0.08))
    }

    /// The agent asks with a form: fill it in here, or with the keys under the screen.
    private func formBanner(_ inst: InstanceState, _ a: Agent) -> some View {
        HStack(spacing: 10) {
            Image(systemName: "checklist").foregroundStyle(Palette.orange).accessibilityHidden(true)
            Text(Self.formWords(a.form)).font(.footnote).lineLimit(typeSize.isAccessibilitySize ? 4 : 2)
            Spacer()
            if inst.takesForms {
                BounceButton(look: .prominent) { open(a) } label: { Text("Answer").fontWeight(.semibold) }
            } else {
                Text("keys only: update flok on \(inst.name)").font(.caption2).foregroundStyle(.secondary)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 6)
    }

    private func open(_ a: Agent) {
        guard let f = a.form else { return }
        form = OpenForm(name: a.name, form: f, seen: AnswerExpect(a))
    }

    /// "2 questions: Fruit, Size", for the banner.
    nonisolated static func formWords(_ form: QuestionForm?) -> String {
        guard let qs = form?.questions, !qs.isEmpty else { return "" }
        let count = qs.count == 1 ? "a question" : "\(qs.count) questions"
        let headers = qs.compactMap(\.header).filter { !$0.isEmpty }
        return headers.isEmpty ? count : count + ": " + headers.joined(separator: ", ")
    }

    /// Landscape: one thin strip with the way back, the state and the menus.
    private func compactBar(_ seen: AnswerExpect?) -> some View {
        HStack(spacing: 10) {
            BounceButton { onBack() } label: { Image(systemName: "chevron.left").fontWeight(.semibold) }
                .accessibilityLabel("Back")
            if let (inst, a) = found {
                StateGlyph(state: a.state, failed: a.failed, live: isLive).foregroundStyle(StateStyle.color(a)).font(.system(.body, design: .monospaced)).accessibilityHidden(true)
                Text(a.name).fontWeight(.semibold)
                Text(StateStyle.label(a)).foregroundStyle(StateStyle.color(a))
                Text("\(inst.name)\(a.host.map { " / " + $0 } ?? "") · \(a.paneId)").foregroundStyle(.secondary)
                if !inst.online { OfflineLabel(instance: inst) }
            } else {
                Text(name).foregroundStyle(.secondary)
            }
            Spacer()
            if found != nil {
                if hasFeed { paneSwitch }
                textMenu.frame(minWidth: SpringyButton.target, minHeight: SpringyButton.target)
                actionMenu(seen).frame(minWidth: SpringyButton.target, minHeight: SpringyButton.target)
            }
        }
        .font(.footnote)
        .lineLimit(1)
        .padding(.horizontal, 12)
    }

    /// Feed, log or screen. The default follows the setting and what the instance sends; the log
    /// is never the default.
    private var paneSwitch: some View {
        Picker("View", selection: Binding(get: { shownPane }, set: { paneThisVisit = $0; settings.setPane($0.rawValue, for: target.key) })) {
            Image(systemName: "text.alignleft").tag(AgentPane.feed).accessibilityLabel("Feed")
            if hasLog { Image(systemName: "list.bullet.rectangle").tag(AgentPane.log).accessibilityLabel("Log") }
            Image(systemName: "terminal").tag(AgentPane.screen).accessibilityLabel("Screen")
        }
        .pickerStyle(.segmented)
        .frame(width: hasLog ? 132 : 92)
    }

    private var textMenu: some View {
        Menu {
            Button { settings.fontSize = max(5, settings.fontSize - 1) } label: { Label("Smaller text", systemImage: "textformat.size.smaller") }
            Button { settings.fontSize = min(24, settings.fontSize + 1) } label: { Label("Larger text", systemImage: "textformat.size.larger") }
            Button { settings.wrapLines.toggle() } label: { Label(settings.wrapLines ? "Scroll long lines" : "Wrap long lines", systemImage: settings.wrapLines ? "arrow.left.and.right" : "text.justify.left") }
        } label: { Image(systemName: "textformat.size") }
            .accessibilityLabel("Text size and wrapping")
    }

    private func actionMenu(_ seen: AnswerExpect?) -> some View {
        Menu {
            if let (inst, a) = found, a.asksForm, inst.takesForms {
                Button { open(a) } label: { Label("Answer the question…", systemImage: "checklist") }
            }
            if seen?.isPermission == true { // only then: Esc interrupts an agent that works
                Button { Task { await send(keys: PermissionPrompt.approve, seen: seen) } } label: { Label("Approve (Enter)", systemImage: "checkmark") }
                Button { Task { await send(keys: PermissionPrompt.deny, seen: seen) } } label: { Label("Deny (Esc)", systemImage: "xmark") }
            }
            Button { Task { await markSeen() } } label: { Label("Mark seen", systemImage: "eye") }
            muteMenu
            followButton
            Divider()
            Button(role: .destructive) { ask = Ask(what: .interrupt, seen: seen) } label: { Label("Interrupt (Ctrl-C)", systemImage: "stop.circle") }
        } label: { Image(systemName: "ellipsis.circle") }
            .accessibilityLabel("More for this agent")
    }

    /// The clipboard's picture, through the system's own paste button: an app that reads the
    /// pasteboard itself earns iOS's "would like to paste from" question every time, the
    /// system control does not. It stands next to the paperclip only while there is a
    /// picture to paste (`hasImages` is one of the checks that asks nothing).
    private var pasteButton: some View {
        PasteButton(supportedContentTypes: [.image]) { providers in
            guard let provider = providers.first else { return }
            Haptics.tap()
            Task { @MainActor in
                attach(await Self.imageData(provider).flatMap { AttachedFile.image(data: $0, name: "clipboard") })
            }
        }
        .labelStyle(.iconOnly)
        .buttonBorderShape(.roundedRectangle(radius: 10))
        .frame(minHeight: SpringyButton.target)
        .bounce(on: draft.files.count) // the picture arrived
        .accessibilityLabel("Paste the clipboard's picture")
    }

    /// The picture's bytes from what the paste button hands over (the provider loads off the
    /// main thread; UIImage is not Transferable, so the bytes travel and the image is made here).
    private static func imageData(_ provider: NSItemProvider) async -> Data? {
        await withCheckedContinuation { c in
            _ = provider.loadDataRepresentation(forTypeIdentifier: UTType.image.identifier) { data, _ in c.resume(returning: data) }
        }
    }

    /// A picture for the agent: from the library or the camera (the clipboard has its own
    /// button). It is shrunk here, saved next to the agent by the instance, and its path
    /// typed after the words.
    private var attachMenu: some View {
        Menu {
            if takesFiles {
                Button { showPhotos = true } label: { Label("Photo Library", systemImage: "photo.on.rectangle") }
                if UIImagePickerController.isSourceTypeAvailable(.camera) {
                    Button { showCamera = true } label: { Label("Take Photo", systemImage: "camera") }
                }
            } else {
                Text(found == nil ? "no agent" : "flok on \(target.instance) is too old for files: update it there")
            }
        } label: {
            Image(systemName: draft.files.isEmpty ? "paperclip" : "paperclip.badge.ellipsis")
                .font(.body.weight(.semibold))
                .frame(width: SpringyButton.target, height: SpringyButton.target)
                .background(Color.accentColor.opacity(0.12), in: RoundedRectangle(cornerRadius: 10))
                .bounce(on: draft.files.count) // a picture arrived or left
        }
        .accessibilityLabel("Attach a picture")
    }

    /// Mutes this agent's notifications in the settings the relay filters with: matched by
    /// instance, host and name, so a restarted agent stays muted.
    @ViewBuilder private var muteMenu: some View {
        if let (inst, a) = found {
            if let m = settings.notificationPrefs.mute(instance: inst.name, host: a.host, agent: a.name) {
                Button {
                    relay.updatePrefs { $0.unmute(instance: inst.name, host: a.host, agent: a.name) }
                    flash("notifications on")
                } label: {
                    Label(m.until.map { "Unmute (muted until \(NotificationPrefs.untilWords($0)))" } ?? "Unmute", systemImage: "bell")
                }
            } else {
                let morning = NotificationPrefs.nextMorning()
                Menu {
                    Button("For 1 hour") { mute(inst.name, a, until: .now.addingTimeInterval(3600)) }
                    Button("Until \(NotificationPrefs.untilWords(morning))") { mute(inst.name, a, until: morning) }
                    Button("Always") { mute(inst.name, a, until: nil) }
                } label: { Label("Mute notifications", systemImage: "bell.slash") }
            }
        }
    }

    /// Follows this agent in the Dynamic Island and on the Lock Screen until it finishes.
    @ViewBuilder private var followButton: some View {
        if let (inst, a) = found {
            if LiveActivities.shared.following(target) {
                Button {
                    LiveActivities.shared.unfollow(target)
                    flash("not following")
                } label: { Label("Stop following", systemImage: "rectangle.portrait.slash") }
            } else {
                Button {
                    do {
                        try LiveActivities.shared.follow(target, instance: inst, agent: a)
                        flash("following in the Dynamic Island")
                    } catch {
                        flash(LiveActivities.shared.enabled ? error.localizedDescription : "Live Activities are off for flok in Settings")
                    }
                } label: { Label("Follow in Dynamic Island", systemImage: "capsule.portrait") }
            }
        }
    }

    private func mute(_ instance: String, _ a: Agent, until: Date?) {
        relay.updatePrefs { $0.mute(instance: instance, host: a.host, agent: a.name, until: until) }
        flash("muted")
    }

    // MARK: attachments

    private func attach(_ items: [PhotosPickerItem]) async {
        for item in items {
            attach(await Self.shrunk(try? await item.loadTransferable(type: Data.self)))
        }
    }

    /// Read and shrunk off the main thread: a large photo takes a moment.
    private nonisolated static func shrunk(_ data: Data?) async -> AttachedFile? {
        data.flatMap { AttachedFile.image(data: $0, name: "photo") }
    }

    private func attach(_ file: AttachedFile?) {
        guard let file else {
            flash("that picture cannot be used")
            return
        }
        guard draft.files.count < AttachedFile.maxCount else {
            flash("at most \(AttachedFile.maxCount) files in one reply")
            return
        }
        relay.drafts[target].attach(file, seeing: seen)
        flash(draft.files.count == 1 ? "attached \(file.name), \(file.sizeLabel)" : "\(draft.files.count) files attached")
    }

    // MARK: voice

    private var vocabulary: [String] { Vocabulary.build(instances: relay.instances, screen: relay.screens[target]) }
    private var voiceLocale: Locale { settings.voiceLocale.isEmpty ? Locale.current : Locale(identifier: settings.voiceLocale) }

    /// The microphone tapped: start listening, after whatever the field holds; tapped while
    /// it listens, stop and take the words.
    private func voiceTap(_ seen: AnswerExpect?) {
        if voice.listening {
            Haptics.tap()
            Task { await finishVoice(seen) }
            return
        }
        Haptics.press()
        typing = false
        let base = draft.text.trimmingCharacters(in: .whitespacesAndNewlines)
        voiceBase = base.isEmpty ? "" : base + " "
        let words = vocabulary
        let locale = voiceLocale
        Task {
            await voice.start(vocabulary: words, locale: locale)
            if voice.lastError != nil { Haptics.failed() }
        }
    }

    /// A language picked under the mic: kept, and a dictation under way starts over in it.
    private func voicePick(_ id: String, _ seen: AnswerExpect?) {
        Haptics.tap()
        settings.voiceLocale = id
        guard voice.listening else { return }
        voice.cancel()
        write(voiceBase.trimmingCharacters(in: .whitespaces))
        voiceTap(seen)
    }

    private func finishVoice(_ seen: AnswerExpect?) async {
        let text = await voice.stop(cleanup: settings.voiceCleanup, vocabulary: vocabulary)
        guard !text.isEmpty else {
            write(voiceBase.trimmingCharacters(in: .whitespaces))
            return
        }
        write(voiceBase + text)
        if settings.voiceSendOnRelease { trySend(seen) }
    }

    // MARK: sending

    private func write(_ text: String) { relay.drafts[target].write(text, seeing: seen) }

    /// An edit in the field, judged one by one: a view's onChange sees two fast ones as one. The
    /// new line is taken in and out again, so the field follows.
    private func typed(_ new: String, _ seen: AnswerExpect?) {
        let sendable = typing ? Composer.returned(old: draft.text, new: new) : nil
        write(new)
        guard let sendable else { return }
        Task {
            write(sendable)
            trySend(seen)
        }
    }

    /// A key of the bar. Esc into an agent that works stops it, so that one asks first.
    private func press(_ key: KeyBar.Key, seen: AnswerExpect?) {
        if key.keys == ["Escape"], seen?.state == AgentState.working.rawValue {
            ask = Ask(what: .escape, seen: seen)
            return
        }
        Task { await send(text: key.text, keys: key.keys, seen: seen) }
    }

    private var askTitle: String {
        switch ask?.what {
        case .interrupt: "Send Ctrl-C to \(name)?"
        case .escape: "Stop \(name)? It is working."
        case .send(let check): check.question
        case nil: ""
        }
    }

    /// Sends the draft, or asks first when Enter would do something else than send it.
    private func trySend(_ seen: AnswerExpect?) {
        let d = draft
        guard d.hasContent, !d.sending else { return }
        failure = nil
        if let why = Composer.problem(d.text, for: found?.0) {
            relay.drafts[target].failure = .notSent(why)
            return
        }
        let check = SendCheck.of(d, seeing: seen)
        guard check == .go else {
            typing = false
            ask = Ask(what: .send(check), seen: seen)
            return
        }
        Task { await deliver(seen: seen, force: false) }
    }

    private func deliver(seen: AnswerExpect?, force: Bool) async {
        typing = false // sent: the keyboard makes room for the answer
        let files = draft.files
        if await relay.sendDraft(target, expect: seen, force: force) {
            flash(files.isEmpty ? "sent" : files.count == 1 ? "sent with \(files[0].name)" : "sent with \(files.count) files")
            await seenIfUnseen()
        } else {
            Haptics.failed()
        }
    }

    private func seenIfUnseen() async {
        guard phase == .active, !lock.locked, let (_, a) = found, a.unseen > 0 else { return }
        try? await relay.markSeen(target)
    }

    /// The form's choices to the instance, which presses them into the agent's form; why it did
    /// not work, nil when the agent took them. The reason also stays here, for when the sheet
    /// goes because the form on the screen moved.
    private func submitForm(_ body: FormAnswerBody, seen: AnswerExpect) async -> String? {
        failure = nil
        do {
            try await relay.answer(target, form: body, expect: seen)
            flash("answered")
            await seenIfUnseen()
            return nil
        } catch {
            Haptics.failed()
            let f = SendFailure(error)
            failure = f
            keysChoice = true // the form may stand half filled: the keys finish it
            return f.text
        }
    }

    /// Keys, or one character of a menu; true when they were typed.
    @discardableResult
    private func send(text: String? = nil, keys: [String]? = nil, pick: MenuPick? = nil, seen: AnswerExpect?, quiet: Bool = false) async -> Bool {
        failure = nil
        do {
            try await relay.answer(target, text: text, keys: keys, pick: pick, expect: seen)
            if !quiet { flash("sent") }
            await seenIfUnseen()
            return true
        } catch {
            Haptics.failed()
            failure = SendFailure(error)
            return false
        }
    }

    private func markSeen() async {
        do { try await relay.markSeen(target); flash("marked seen") } catch { failure = SendFailure(error) }
    }

    private func flash(_ s: String) {
        notice = s
        Task {
            try? await Task.sleep(for: .seconds(2.5))
            if notice == s { notice = nil }
        }
    }
}

/// A pane's text, monospaced, following the bottom as it changes while the reader is there:
/// scrolled up, it holds still as the screen refreshes under it (BottomFollower), and an arrow
/// in the corner leads back. Wide lines scroll sideways or wrap (wrap): prose at words, a rule
/// cut to the width, a table in a block of its own that scrolls sideways (ScreenLines); a pinch
/// zooms the text, a double tap fits the widest line of text to the screen.
struct ScreenView: View {
    let text: String?
    let fontSize: Double
    var wrap = false
    var onZoom: (Double) -> Void = { _ in }
    @State private var waitedLong = false
    @State private var pinch: CGFloat = 1
    @State private var follow = BottomFollower()

    var body: some View {
        GeometryReader { geo in
            ScrollViewReader { proxy in
                ScrollView(wrap ? [.vertical] : [.vertical, .horizontal]) {
                    VStack(alignment: .leading, spacing: 0) {
                        if wrap {
                            wrapped(width: geo.size.width - 16)
                                .padding(8)
                        } else {
                            Text(trimmed)
                                .font(.system(size: fontSize * pinch, design: .monospaced))
                                .fixedSize(horizontal: true, vertical: false)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(8)
                                .textSelection(.enabled)
                        }
                        Color.clear.frame(width: 1, height: 1).id("bottom").frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .background(Color(UIColor.secondarySystemBackground))
                .scrollDismissesKeyboard(.immediately)
                .simultaneousGesture(MagnifyGesture()
                    .onChanged { pinch = max(0.4, min(3, $0.magnification)) }
                    .onEnded { _ in
                        onZoom(max(5, min(24, (fontSize * pinch).rounded())))
                        pinch = 1
                    })
                .onTapGesture(count: 2) { onZoom(Self.fitting(trimmed, width: geo.size.width - 16)) }
                .modifier(BottomAnchor(anchor: UnitPoint(x: 0, y: 1))) // opens at the bottom, a second visit too (the text it holds does not change)
                .modifier(FollowWatch(follow: follow))
                .onChange(of: text) { _, _ in if follow.following { toBottom(proxy) } }
                .onChange(of: geo.size) { _, _ in if follow.following { toBottom(proxy) } } // the keyboard came up, the phone turned
                .overlay(alignment: .bottomTrailing) {
                    if !follow.following, text != nil {
                        Button {
                            follow.resume()
                            toBottom(proxy)
                        } label: {
                            Image(systemName: "arrow.down").fontWeight(.semibold).frame(width: 44, height: 44)
                        }
                        .background(.thinMaterial, in: Circle())
                        .padding(12)
                        .accessibilityLabel("Back to the bottom of the screen, following it again")
                        .transition(.opacity)
                    }
                }
                .animation(.easeInOut(duration: 0.15), value: follow.following)
                .overlay {
                    if text == nil {
                        VStack(spacing: 8) {
                            ProgressView("waiting for the screen…").font(.footnote)
                            if waitedLong {
                                Text("Nothing yet. The instance may be offline, or this agent sits on a host whose flok needs an upgrade (`flok host install <host>`).")
                                    .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center).padding(.horizontal, 24)
                            }
                        }
                        .task {
                            try? await Task.sleep(for: .seconds(6))
                            waitedLong = true
                        }
                    }
                }
            }
        }
    }

    /// The screen in wrap mode, block by block: prose wraps, a rule is cut to the columns that
    /// fit, a table keeps its lines whole and scrolls sideways on its own.
    @ViewBuilder private func wrapped(width: CGFloat) -> some View {
        let size = fontSize * pinch
        let font = Font.system(size: size, design: .monospaced)
        let cols = max(8, Int(width / max(Self.em(size), 1)) - 1) // one column short of the edge: no ellipsis from a rounding

        VStack(alignment: .leading, spacing: 0) {
            ForEach(ScreenLines.blocks(of: trimmed)) { block in
                switch block.kind {
                case .prose:
                    Text(block.text).font(font)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                case .rule:
                    ForEach(Array(block.lines.enumerated()), id: \.offset) { _, line in
                        Text(ScreenLines.fit(line, columns: cols)).font(font).lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                case .boxed:
                    ScrollView(.horizontal) {
                        Text(block.text).font(font)
                            .fixedSize(horizontal: true, vertical: false)
                            .textSelection(.enabled)
                    }
                }
            }
        }
    }

    /// The width of one character of the monospaced system font at size points.
    static func em(_ size: Double) -> Double {
        ("M" as NSString).size(withAttributes: [.font: UIFont.monospacedSystemFont(ofSize: size, weight: .regular)]).width
    }

    /// The font size at which the widest line of text just fits width points; rules do not
    /// count, they are as wide as the pane whatever it shows.
    static func fitting(_ text: String, width: CGFloat) -> Double {
        let widest = ScreenLines.widest(of: text)
        let cols = max(20, widest == 0 ? 80 : widest)
        return max(5, min(24, (Double(width) / (Double(cols) * em(10) / 10)).rounded(.down)))
    }

    private var trimmed: String {
        guard let text else { return "" }
        var lines = text.split(separator: "\n", omittingEmptySubsequences: false).map { $0.replacingOccurrences(of: "\\s+$", with: "", options: .regularExpression) }
        while let last = lines.last, last.isEmpty { lines.removeLast() }
        return ScreenLines.asText(lines.joined(separator: "\n"))
    }

    /// Scrolls to the bottom, keeping the left edge; the frames the scroll passes through are
    /// the view's doing, not the reader's, so they do not end the following.
    private func toBottom(_ proxy: ScrollViewProxy) {
        follow.settle()
        withAnimation(.linear(duration: 0.1)) { proxy.scrollTo("bottom", anchor: UnitPoint(x: 0, y: 1)) }
    }
}

/// Tells the follower where the reader is after every scroll and every layout, from the scroll
/// view's own geometry (iOS 18). Before it the follower hears nothing and the screen follows the
/// bottom as it always did: a GeometryReader in the content, reporting its frame in the scroll
/// view's coordinate space through a preference, gave one empty frame and never spoke again.
struct FollowWatch: ViewModifier {
    let follow: BottomFollower

    struct Place: Equatable {
        let distance: CGFloat
        let offset: CGFloat
    }

    func body(content: Content) -> some View {
        if #available(iOS 18, *) {
            content.onScrollGeometryChange(for: Place.self) { g in
                Place(distance: g.contentSize.height - g.visibleRect.maxY, offset: g.contentOffset.y)
            } action: { _, place in
                follow.look(distance: place.distance, offset: place.offset)
            }
        } else {
            content
        }
    }
}

/// The views of an agent: its feed (what was said and done), its log (the prompts with their
/// times, the answers in a line) and its screen (the terminal).
enum AgentPane: String, Hashable { case feed, log, screen }

struct KeyBar: View {
    struct Key: Identifiable {
        let label: String
        let text: String?
        let keys: [String]?
        var id: String { label }

        /// What VoiceOver says: the key's name, not its symbol.
        var spoken: String {
            switch label {
            case "↵": "Enter"
            case "esc": "Escape"
            case "↑": "Up arrow"
            case "↓": "Down arrow"
            case "←": "Left arrow"
            case "→": "Right arrow"
            case "⇥": "Tab"
            case "⌫": "Backspace"
            case "␣": "Space"
            default: label
            }
        }
    }

    static let keys: [Key] = [
        Key(label: "1", text: "1", keys: nil), Key(label: "2", text: "2", keys: nil), Key(label: "3", text: "3", keys: nil),
        Key(label: "y", text: "y", keys: nil), Key(label: "n", text: "n", keys: nil),
        Key(label: "↵", text: nil, keys: ["Enter"]), Key(label: "esc", text: nil, keys: ["Escape"]),
        Key(label: "↑", text: nil, keys: ["Up"]), Key(label: "↓", text: nil, keys: ["Down"]),
        Key(label: "⇥", text: nil, keys: ["Tab"]), Key(label: "⌫", text: nil, keys: ["BSpace"]),
    ]

    /// The keys a question form takes: digits tick or pick a row, Space ticks the highlighted
    /// one, ← → move between the questions, Enter is Next and Submit, Esc cancels the form.
    static let formKeys: [Key] = [
        Key(label: "1", text: "1", keys: nil), Key(label: "2", text: "2", keys: nil), Key(label: "3", text: "3", keys: nil),
        Key(label: "4", text: "4", keys: nil), Key(label: "5", text: "5", keys: nil), Key(label: "6", text: "6", keys: nil),
        Key(label: "␣", text: nil, keys: ["Space"]), Key(label: "↵", text: nil, keys: ["Enter"]),
        Key(label: "←", text: nil, keys: ["Left"]), Key(label: "→", text: nil, keys: ["Right"]),
        Key(label: "↑", text: nil, keys: ["Up"]), Key(label: "↓", text: nil, keys: ["Down"]),
        Key(label: "⇥", text: nil, keys: ["Tab"]), Key(label: "esc", text: nil, keys: ["Escape"]),
    ]

    /// A question form is on the screen: its keys instead of the usual ones.
    var form = false
    let onKey: (Key) -> Void

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(form ? Self.formKeys : Self.keys) { k in
                    BounceButton(look: .tinted) { onKey(k) } label: { Text(k.label) }
                        .font(.system(.body, design: .monospaced))
                        .accessibilityLabel("Key \(k.spoken)")
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 4)
        }
    }
}

/// A long reply on the whole screen. Return is a new line here; the words are the same draft, so
/// closing it loses nothing.
struct ReplyEditor: View {
    let name: String
    @Binding var text: String
    let sending: Bool
    let onSend: () -> Void
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        NavigationStack {
            TextEditor(text: $text)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .focused($focused)
                .padding(.horizontal, 12)
                .accessibilityLabel("Reply")
                .navigationTitle("Reply to \(name)")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Send", action: onSend).disabled(text.isEmpty || sending)
                    }
                }
                .onAppear { focused = true }
        }
    }
}

/// Why an instance's agent cannot be reached: switched off there (quiet, on purpose), or offline.
struct OfflineLabel: View {
    let instance: InstanceState

    var body: some View {
        if instance.switchedOff {
            Label("link off", systemImage: "pause.circle").foregroundStyle(Palette.comment)
        } else {
            Label("offline", systemImage: "wifi.slash").foregroundStyle(Palette.orange)
        }
    }
}
