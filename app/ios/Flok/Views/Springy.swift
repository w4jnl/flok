// A press you can see. The reply bar's buttons are small, and the keys sit in a scroll view
// that holds the pressed look back until it knows the touch is not a scroll, so a quick tap
// showed nothing. Bounce is a one-shot animation fired by the tap itself: the button dips,
// flashes in the accent colour and springs back past its size. BounceButton is a Button that
// does that and taps back through the haptics; SpringyButton is its look, which also follows
// a finger held on it.
import SwiftUI

/// The bounce: scale and a flash, both animated from the tap.
struct Bounce: ViewModifier {
    var trigger: Int
    var flash = true

    struct Pose {
        var scale = 1.0
        var glow = 0.0
    }

    func body(content: Content) -> some View {
        content.keyframeAnimator(initialValue: Pose(), trigger: trigger) { view, pose in
            view.scaleEffect(pose.scale)
                .overlay {
                    if flash {
                        RoundedRectangle(cornerRadius: 10).fill(Color.accentColor.opacity(pose.glow)).allowsHitTesting(false)
                    }
                }
        } keyframes: { _ in
            KeyframeTrack(\.scale) {
                SpringKeyframe(0.72, duration: 0.07, spring: .snappy)
                SpringKeyframe(1.18, duration: 0.14, spring: .bouncy)
                SpringKeyframe(1.0, duration: 0.24, spring: .bouncy)
            }
            KeyframeTrack(\.glow) {
                LinearKeyframe(0.5, duration: 0.05)
                LinearKeyframe(0.0, duration: 0.4)
            }
        }
    }
}

extension View {
    /// Bounces each time `trigger` changes.
    func bounce(on trigger: Int, flash: Bool = true) -> some View { modifier(Bounce(trigger: trigger, flash: flash)) }
}

/// A slow red glow that comes and goes over a button while something runs; still with Reduce Motion.
struct Pulse: ViewModifier {
    var active: Bool
    @Environment(\.accessibilityReduceMotion) private var still

    func body(content: Content) -> some View {
        content.overlay {
            if active, !still { Glow() }
        }
    }

    private struct Glow: View {
        @State private var on = false

        var body: some View {
            RoundedRectangle(cornerRadius: 10)
                .fill(Palette.red.opacity(0.3))
                .strokeBorder(Palette.red, lineWidth: 1.5)
                .opacity(on ? 1 : 0)
                .allowsHitTesting(false)
                .accessibilityHidden(true)
                .onAppear { withAnimation(.easeInOut(duration: 0.9).repeatForever(autoreverses: true)) { on = true } }
        }
    }
}

/// A Button of the reply bar: the bounce and a haptic tap (a firm one when `firm`) on every press.
struct BounceButton<Label: View>: View {
    var look: SpringyButton.Look = .plain
    var firm = false
    let action: () -> Void
    @ViewBuilder let label: () -> Label
    @State private var taps = 0

    var body: some View {
        Button {
            taps += 1
            firm ? Haptics.press() : Haptics.tap()
            action()
        } label: {
            label()
        }
        .buttonStyle(SpringyButton(look: look))
        .bounce(on: taps, flash: look != .plain)
    }
}

struct SpringyButton: ButtonStyle {
    enum Look { case plain, tinted, prominent, danger }
    var look: Look = .plain

    /// What a finger needs, whatever the label's size.
    static let target: CGFloat = 44

    func makeBody(configuration c: Configuration) -> some View {
        Face(look: look, label: c.label)
            .scaleEffect(c.isPressed ? 0.8 : 1)
            .animation(.spring(response: 0.25, dampingFraction: 0.5), value: c.isPressed)
    }

    /// The dressed label; a disabled one goes grey, so it does not look like a button to press.
    private struct Face: View {
        let look: Look
        let label: Configuration.Label
        @Environment(\.isEnabled) private var enabled

        var body: some View {
            label
                .foregroundStyle(ink)
                .padding(.horizontal, look == .plain ? 4 : 12).padding(.vertical, 7)
                .frame(minWidth: SpringyButton.target, minHeight: SpringyButton.target)
                .background(ground, in: RoundedRectangle(cornerRadius: 10))
                .contentShape(Rectangle())
        }

        private var ink: Color {
            if !enabled { return Color(UIColor.tertiaryLabel) }
            switch look {
            case .plain: return .primary
            case .tinted: return .accentColor
            case .prominent: return Palette.onAccent
            case .danger: return Palette.red
            }
        }

        private var ground: Color {
            if look == .plain { return .clear }
            if !enabled { return Color(UIColor.tertiarySystemFill) }
            switch look {
            case .plain: return .clear
            case .tinted: return .accentColor.opacity(0.12)
            case .prominent: return .accentColor
            case .danger: return Palette.red.opacity(0.14)
            }
        }
    }
}
