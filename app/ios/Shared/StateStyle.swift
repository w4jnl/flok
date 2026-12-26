// The sidebar's glyphs and colours, as the phone shows them: the same meaning in both themes,
// in the app, the share sheet and (the glyphs) the Live Activity.
import SwiftUI
import UIKit

enum StateStyle {
    static func glyph(_ s: AgentState) -> String {
        switch s {
        case .working: "◐" // StateGlyph turns it
        case .blocked: "●"
        case .done: "✓"
        case .paused: "◍"
        case .idle: "○"
        case .unknown: "~"
        }
    }

    /// An agent that failed is done with a ✗, as its push says it.
    static func glyph(_ s: AgentState, failed: Bool) -> String { failed ? "✗" : glyph(s) }
    static func color(_ a: Agent) -> Color { a.stale == true ? .secondary : a.failed ? Palette.orange : color(a.state) }

    static func color(_ s: AgentState) -> Color {
        switch s {
        case .working: Palette.cyan
        case .blocked: Palette.orange
        case .done: Palette.green
        case .paused, .idle, .unknown: Palette.comment
        }
    }

    static func label(_ a: Agent) -> String {
        if a.stale == true { return "not connected" }
        switch a.state {
        case .blocked: return PromptWords.blocked(a.reason)
        case .done: return a.failed ? "failed" : "done"
        case .working:
            if let t = a.tool, !t.isEmpty { return "working · " + t }
            return "working"
        case .paused:
            if let d = a.detail, !d.isEmpty { return "paused · " + d }
            return "paused"
        case .idle: return "idle"
        case .unknown: return ""
        }
    }
}

/// A state's glyph; a working agent's turns like the sidebar's spinner (◐ ◓ ◑ ◒, a quarter every
/// 250 ms, the sidebar's spinner_ms default), and stands still with Reduce Motion or when the
/// state is only the last that was heard (`live` false).
struct StateGlyph: View {
    let state: AgentState
    var failed = false
    var live = true
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    static let frames = ["◐", "◓", "◑", "◒"]
    static let frameTime = 0.25

    var body: some View {
        if state == .working && live && !reduceMotion {
            TimelineView(.periodic(from: .now, by: Self.frameTime)) { ctx in
                Text(Self.frame(at: ctx.date))
            }
        } else {
            Text(StateStyle.glyph(state, failed: failed))
        }
    }

    static func frame(at date: Date) -> String {
        frames[Int(date.timeIntervalSinceReferenceDate / frameTime) % frames.count]
    }
}

/// Dracula, with darker twins for a light screen.
enum Palette {
    static let cyan = dyn(light: (0.00, 0.45, 0.51), dark: (0.545, 0.914, 0.992))
    static let orange = dyn(light: (0.68, 0.34, 0.00), dark: (1.0, 0.722, 0.424))
    static let green = dyn(light: (0.06, 0.46, 0.18), dark: (0.314, 0.98, 0.482))
    static let red = dyn(light: (0.78, 0.12, 0.14), dark: (1.0, 0.45, 0.45))
    static let purple = dyn(light: (0.45, 0.30, 0.80), dark: (0.741, 0.576, 0.976))
    static let comment = dyn(light: (0.45, 0.47, 0.55), dark: (0.384, 0.447, 0.643))

    /// Text on the accent colour (or on orange): white on the light theme's deep cyan, dark on
    /// Dracula's bright one, where white is all but invisible.
    static let onAccent = dyn(light: (1, 1, 1), dark: (0.08, 0.09, 0.12))

    private static func dyn(light: (Double, Double, Double), dark: (Double, Double, Double)) -> Color {
        Color(UIColor { tc in
            let c = tc.userInterfaceStyle == .dark ? dark : light
            return UIColor(red: c.0, green: c.1, blue: c.2, alpha: 1)
        })
    }
}

func elapsed(since: Date?, now: Date = .now) -> String {
    guard let since else { return "" }
    let s = max(0, Int(now.timeIntervalSince(since)))
    if s >= 3600 { return String(format: "%d:%02d:%02d", s / 3600, s % 3600 / 60, s % 60) }
    return String(format: "%d:%02d", s / 60, s % 60)
}
