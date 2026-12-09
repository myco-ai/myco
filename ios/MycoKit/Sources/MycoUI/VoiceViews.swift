import SwiftUI

/// How loud the person and the voice are now, each 0...1 (the call's
/// audio says; `available` is false when it cannot).
public struct SoundLevels: Sendable, Hashable {
    public var available: Bool
    public var input: Double
    public var output: Double

    public init(available: Bool, input: Double = 0, output: Double = 0) {
        self.available = available
        self.input = input
        self.output = output
    }

    public static let unknown = SoundLevels(available: false)
}

/// What a voice call looks like now, in plain values: the bar and the
/// full screen draw the same call. The call itself is elsewhere.
public struct VoiceCallLook {
    public enum Stage: Sendable, Hashable {
        case connecting, listening, thinking, speaking
    }

    /// One line of the talk.
    public struct Line: Identifiable, Hashable, Sendable {
        public enum Kind: Sendable, Hashable {
            /// I said it; `hearing`: I am still saying it.
            case me(hearing: Bool)
            /// The voice said it; `cut`: I talked over it.
            case voice(cut: Bool)
            /// It did something ("On it: ...").
            case action
            /// Something to know.
            case notice
        }

        public var id: Int
        public var kind: Kind
        public var text: String

        public init(id: Int, kind: Kind, text: String) {
            self.id = id
            self.kind = kind
            self.text = text
        }
    }

    public var stage: Stage
    public var muted: Bool
    /// "在听", "Thinking": the stage in words.
    public var stageText: String
    /// "和 X 语音聊天".
    public var title: String
    /// What to say while nothing has been said yet.
    public var hint: String
    /// The whole talk, oldest first (lines with no words left out).
    public var lines: [Line]
    public var meLabel: String
    /// The agent: the voice is the agent itself, its lines carry its face.
    public var voiceName: String
    public var voiceFace: AvatarView.Face?
    public var startedAt: Date
    /// Read many times a second while the call shows.
    public var levels: @MainActor () -> SoundLevels
    public var muteLabel: String
    public var hangUpLabel: String
    public var expandLabel: String
    public var foldLabel: String

    public init(
        stage: Stage, muted: Bool, stageText: String, title: String, hint: String, lines: [Line],
        meLabel: String, voiceName: String, voiceFace: AvatarView.Face?, startedAt: Date,
        levels: @escaping @MainActor () -> SoundLevels,
        muteLabel: String, hangUpLabel: String, expandLabel: String, foldLabel: String
    ) {
        self.stage = stage
        self.muted = muted
        self.stageText = stageText
        self.title = title
        self.hint = hint
        self.lines = lines
        self.meLabel = meLabel
        self.voiceName = voiceName
        self.voiceFace = voiceFace
        self.startedAt = startedAt
        self.levels = levels
        self.muteLabel = muteLabel
        self.hangUpLabel = hangUpLabel
        self.expandLabel = expandLabel
        self.foldLabel = foldLabel
    }

    /// What the call's picture shows.
    var matrix: VoiceMatrix.Mode {
        switch stage {
        case .connecting: return .connecting
        case .listening: return muted ? .muted : .listening
        case .thinking: return .thinking
        case .speaking: return .speaking
        }
    }

    /// The voice's newest line: it types itself out while it is said.
    var newestVoice: Int? {
        guard stage == .speaking else { return nil }
        return lines.last { if case .voice = $0.kind { return true } else { return false } }?.id
    }

    /// The line being said now (mine or the voice's): full screen, it is
    /// the big one under the picture.
    var now: Line? {
        lines.last {
            switch $0.kind {
            case .me, .voice: return true
            case .action, .notice: return false
            }
        }
    }
}

/// A voice call docked above the input: how it stands (its readout), the
/// whole talk in a short list that scrolls, and the buttons a call needs
/// (full screen, mute, hang up). The dot matrix is only in full screen.
/// The desktop app's voice bar.
public struct VoiceBarView: View {
    let look: VoiceCallLook
    let onExpand: () -> Void
    let onMute: () -> Void
    let onHangUp: () -> Void

    public init(look: VoiceCallLook, onExpand: @escaping () -> Void, onMute: @escaping () -> Void, onHangUp: @escaping () -> Void) {
        self.look = look
        self.onExpand = onExpand
        self.onMute = onMute
        self.onHangUp = onHangUp
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack(spacing: 10) {
                // (No dot matrix here: folded, the room goes to the talk;
                // the readout's light says the state. The desktop app's bar.)
                VStack(alignment: .leading, spacing: 3) {
                    VoiceReadout(look: look, meters: false)
                    Text(look.title).font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
                }
                Spacer(minLength: 0)
                CallButton(systemImage: "arrow.up.left.and.arrow.down.right", label: look.expandLabel, id: "voice.expand", action: onExpand)
                CallButtons(look: look, big: false, onMute: onMute, onHangUp: onHangUp)
            }
            if look.lines.isEmpty {
                Text(look.hint).font(.footnote).foregroundStyle(MycoColor.muted).lineSpacing(2)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.trailing, 8)
                    .accessibilityIdentifier("voice.hint")
            } else {
                // The whole talk, about five lines high, kept at its end.
                ScrollViewReader { reader in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 5) {
                            ForEach(look.lines) { line in
                                VoiceTalkRow(line: line, look: look, size: .regular)
                                    .id(line.id)
                            }
                        }
                        .padding(.trailing, 8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 112)
                    .fixedSize(horizontal: false, vertical: true)
                    .scrollIndicators(.hidden)
                    .onChange(of: look.lines.last.map { "\($0.id):\($0.text.count)" }, initial: true) {
                        if let last = look.lines.last?.id { reader.scrollTo(last, anchor: .bottom) }
                    }
                }
            }
        }
        .padding(.leading, 12)
        .padding(.trailing, 4)
        .padding(.top, 6)
        .padding(.bottom, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(MycoColor.line, lineWidth: 0.5))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice.bar")
    }
}

/// A voice call over the whole screen, as a call starts (as in ChatGPT):
/// the picture large, its readout, the line being said now in big type,
/// the lines before it under it (newest first, fading), and big mute and
/// hang-up buttons. Minimized it is the bar above the input.
public struct VoiceFullView: View {
    let look: VoiceCallLook
    let onFold: () -> Void
    let onMute: () -> Void
    let onHangUp: () -> Void

    public init(look: VoiceCallLook, onFold: @escaping () -> Void, onMute: @escaping () -> Void, onHangUp: @escaping () -> Void) {
        self.look = look
        self.onFold = onFold
        self.onMute = onMute
        self.onHangUp = onHangUp
    }

    public var body: some View {
        GeometryReader { geometry in
            let width = geometry.size.width
            let pitch = min(12, floor((width - 24) / 31 * 2) / 2)
            VStack(spacing: 0) {
                HStack(spacing: Space.s) {
                    if let face = look.voiceFace { AvatarView(face, size: 22) }
                    Text(look.title).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg2).lineLimit(1)
                    Spacer(minLength: 0)
                    CallButton(systemImage: "chevron.down", label: look.foldLabel, id: "voice.fold", action: onFold)
                }
                .padding(.leading, 16).padding(.trailing, 6)
                VoiceMatrix(mode: look.matrix, cols: 31, rows: 19, pitch: pitch, fade: true, levels: look.levels)
                    .padding(.top, Space.m)
                VoiceReadout(look: look, meters: true)
                    .padding(.top, Space.s)
                now
                    .padding(.top, Space.l)
                Rectangle().fill(MycoColor.line).frame(height: 0.5)
                    .padding(.horizontal, 24).padding(.vertical, Space.m)
                before
                CallButtons(look: look, big: true, onMute: onMute, onHangUp: onHangUp)
                    .padding(.top, Space.s)
                    .padding(.bottom, Space.l)
            }
            .frame(width: width)
        }
        .background(MycoColor.bg.ignoresSafeArea())
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice.full")
    }

    /// The line being said now, 20pt, at most five lines tall, following
    /// its own end as it types itself out.
    @ViewBuilder private var now: some View {
        if let line = look.now {
            ScrollViewReader { reader in
                ScrollView {
                    VoiceTalkRow(line: line, look: look, size: .large)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 24)
                        .id("now")
                }
                .frame(maxHeight: 136)
                .fixedSize(horizontal: false, vertical: true)
                .scrollIndicators(.hidden)
                .onChange(of: "\(line.id):\(line.text.count)", initial: true) { reader.scrollTo("now", anchor: .bottom) }
            }
        } else {
            Text(look.hint).font(.body).foregroundStyle(MycoColor.muted).multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 32)
                .accessibilityIdentifier("voice.hint")
        }
    }

    /// The lines before it, newest first, smaller and fading downwards.
    private var before: some View {
        let nowID = look.now?.id
        let lines = look.lines.filter { $0.id != nowID }.reversed()
        return ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(Array(lines)) { line in
                    VoiceTalkRow(line: line, look: look, size: .small)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 24)
        }
        .scrollIndicators(.hidden)
        .mask(LinearGradient(stops: [.init(color: .black, location: 0), .init(color: .black, location: 0.55), .init(color: .clear, location: 1)],
                             startPoint: .top, endPoint: .bottom))
        .frame(maxHeight: .infinity)
    }
}

/// One line of the talk: who said it (a small "You", or the agent's own
/// face), then the words.
struct VoiceTalkRow: View {
    enum Size { case small, regular, large }

    let line: VoiceCallLook.Line
    let look: VoiceCallLook
    let size: Size

    /// The column of who spoke, the same for every line, so the words
    /// start at one edge.
    private var whoWidth: CGFloat { size == .large ? 30 : 26 }
    private var font: Font {
        switch size {
        case .small: return .footnote
        case .regular: return .subheadline
        case .large: return .system(size: 20)
        }
    }

    var body: some View {
        switch line.kind {
        case .me(let hearing):
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Text(look.meLabel).font(.caption).foregroundStyle(MycoColor.faint).lineLimit(1)
                    .frame(width: whoWidth, alignment: .leading)
                (Text(line.text) + (hearing ? Text(" ▍").foregroundColor(MycoColor.accent) : Text("")))
                    .font(font).foregroundStyle(hearing ? MycoColor.muted : (size == .small ? MycoColor.fg2 : MycoColor.fg))
                    .lineLimit(size == .regular && hearing ? 1 : nil)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("voice.line.me")
        case .voice(let cut):
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Group {
                    if let face = look.voiceFace {
                        AvatarView(face, size: size == .large ? 20 : 16)
                            .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 3 }
                    } else {
                        Text(look.voiceName).font(.caption).foregroundStyle(MycoColor.faint).lineLimit(1)
                    }
                }
                .frame(width: whoWidth, alignment: .leading)
                Group {
                    if cut {
                        Text(line.text + " …").foregroundStyle(MycoColor.muted)
                    } else {
                        DecodingText(text: line.text, live: line.id == look.newestVoice)
                            .foregroundStyle(size == .small ? MycoColor.fg2 : MycoColor.fg)
                    }
                }
                .font(font)
                .fixedSize(horizontal: false, vertical: true)
            }
            // The face is a picture: say whose line it is in words, and the
            // whole line at once, not the half the decoding has shown.
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(look.voiceName + ", " + line.text + (cut ? " …" : ""))
            .accessibilityIdentifier("voice.line.voice")
        case .action:
            // The arrow stands where a speaker's name does: what was done
            // lines up with what was said.
            HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                Image(systemName: "arrow.turn.down.right").font(.caption)
                    .foregroundStyle(MycoColor.faint)
                    .frame(width: whoWidth, alignment: .leading)
                Text(line.text).lineLimit(2)
            }
            .font(.footnote).foregroundStyle(MycoColor.muted)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("voice.line.action")
        case .notice:
            Text(line.text).font(.footnote).foregroundStyle(MycoColor.amber).lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("voice.line.notice")
        }
    }
}

/// The voice's newest line comes in a few characters at a time, the last
/// two shown as passing glyphs in the accent colour before they settle (a
/// readout decoding). Older lines, and everything with reduced motion,
/// show as they are; screen readers always get the whole line.
struct DecodingText: View {
    let text: String
    let live: Bool
    @State private var began = Date()
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let glyphs = Array("░▒▓/\\|<>_=+*#01")
    private static let pace = 26.0

    var body: some View {
        Group {
            if !live || reduceMotion {
                Text(text)
            } else {
                TimelineView(.animation(minimumInterval: 1 / 30)) { timeline in
                    decoded(Int(timeline.date.timeIntervalSince(began) * Self.pace))
                }
            }
        }
        .accessibilityLabel(text)
    }

    private func decoded(_ shown: Int) -> Text {
        let characters = Array(text)
        guard shown < characters.count + 2 else { return Text(text) }
        let settled = max(0, min(characters.count, shown - 2))
        let passing = characters[settled..<min(characters.count, max(settled, shown))].enumerated().map { index, character in
            character.isWhitespace ? character : Self.glyphs[(shown * 7 + index * 5) % Self.glyphs.count]
        }
        return Text(String(characters[..<settled])) + Text(String(passing)).foregroundColor(MycoColor.accent)
    }
}

/// The call's readout, in monospace: its light, the stage in words, how
/// long it has been on, and (`meters`, when the audio says) IN/OUT.
struct VoiceReadout: View {
    let look: VoiceCallLook
    let meters: Bool

    var body: some View {
        HStack(spacing: 6) {
            VoiceLED(mode: look.matrix)
            Text(look.stageText).font(.subheadline.weight(.semibold)).foregroundStyle(MycoColor.fg)
                .lineLimit(1)
                .accessibilityIdentifier("voice.state")
            TimelineView(.periodic(from: look.startedAt, by: 1)) { timeline in
                Text(Self.clock(timeline.date.timeIntervalSince(look.startedAt)))
                    .font(.caption.monospacedDigit()).foregroundStyle(MycoColor.muted)
            }
            .accessibilityHidden(true)
            if meters { VoiceMeters(levels: look.levels) }
        }
    }

    /// 00:42, or 1:02:03 after an hour.
    static func clock(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        let m = s / 60
        return m >= 60 ? String(format: "%d:%02d:%02d", m / 60, m % 60, s % 60) : String(format: "%02d:%02d", m, s % 60)
    }
}

/// The only light of the call: 5pt, the accent while it listens, the text
/// colour while it speaks, blinking while it thinks, faint otherwise.
struct VoiceLED: View {
    let mode: VoiceMatrix.Mode
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        TimelineView(.periodic(from: .now, by: 0.45)) { timeline in
            let blink = mode == .thinking && !reduceMotion && Int(timeline.date.timeIntervalSinceReferenceDate / 0.45) % 2 == 0
            Circle().fill(color).opacity(blink ? 0.25 : 1).frame(width: 5, height: 5)
        }
        .accessibilityHidden(true)
    }

    private var color: Color {
        switch mode {
        case .listening: return MycoColor.accent
        case .speaking, .thinking: return MycoColor.fg
        case .muted, .connecting: return MycoColor.faint
        }
    }
}

/// IN / OUT: 8 segments each, lit as loud as the person and the voice
/// are. Only when the audio says how loud.
struct VoiceMeters: View {
    let levels: @MainActor () -> SoundLevels

    var body: some View {
        TimelineView(.animation(minimumInterval: 1 / 15)) { _ in
            let now = levels()
            if now.available {
                HStack(spacing: 4) {
                    meter("IN", now.input)
                    meter("OUT", now.output)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func meter(_ name: String, _ value: Double) -> some View {
        HStack(spacing: 2) {
            Text(name).font(.system(size: 9, weight: .medium, design: .monospaced)).foregroundStyle(MycoColor.faint)
            ForEach(0..<8, id: \.self) { index in
                RoundedRectangle(cornerRadius: 1)
                    .fill(index < Int((value * 8).rounded()) ? MycoColor.fg2 : MycoColor.line)
                    .frame(width: 3, height: 7)
            }
        }
    }
}

/// Full screen, mute, hang up: 44pt to hit; `big`, the full screen's 64pt ones.
struct CallButtons: View {
    let look: VoiceCallLook
    let big: Bool
    let onMute: () -> Void
    let onHangUp: () -> Void

    var body: some View {
        HStack(spacing: big ? 56 : 0) {
            Button(action: onMute) {
                Image(systemName: look.muted ? "mic.slash.fill" : "mic.fill")
                    .font(.system(size: big ? 24 : 15, weight: .medium))
                    .foregroundStyle(look.muted ? MycoColor.buttonText : MycoColor.fg2)
                    .frame(width: big ? 64 : 36, height: big ? 64 : 36)
                    .background(look.muted ? MycoColor.button : MycoColor.pill, in: Circle())
                    .frame(width: big ? 64 : 44, height: big ? 64 : 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(PressScaleStyle())
            .disabled(look.stage == .connecting)
            .accessibilityLabel(look.muteLabel)
            .accessibilityIdentifier("voice.mute")
            Button(action: onHangUp) {
                Image(systemName: "phone.down.fill")
                    .font(.system(size: big ? 24 : 15, weight: .medium))
                    .foregroundStyle(.white)
                    .frame(width: big ? 64 : 36, height: big ? 64 : 36)
                    .background(MycoColor.red, in: Circle())
                    .frame(width: big ? 64 : 44, height: big ? 64 : 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(PressScaleStyle())
            .accessibilityLabel(look.hangUpLabel)
            .accessibilityIdentifier("voice.hangup")
        }
    }
}

/// A small round button of the call (full screen, minimize).
struct CallButton: View {
    let systemImage: String
    let label: String
    let id: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(MycoColor.fg2)
                .frame(width: 36, height: 36)
                .background(MycoColor.pill, in: Circle())
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(PressScaleStyle())
        .accessibilityLabel(label)
        .accessibilityIdentifier(id)
    }
}

/// The voice call's picture: a dot matrix (as on a device's LED panel)
/// that shows what the call is doing and moves with the sound when the
/// audio says how loud it is:
///   listening   a ring that widens as you speak
///   thinking    an arc going round
///   speaking    equalizer columns, as loud as the voice
///   muted       a flat dim line
///   connecting  one dot sweeping across
/// Lit dots are the text colour (or `color`); no glow. With `fade`, the
/// dots dim towards the edges until they are gone. With reduced motion it
/// is a still picture of the state. The desktop app's VoiceMatrix.
public struct VoiceMatrix: View {
    public enum Mode: Sendable, Hashable {
        case connecting, listening, thinking, speaking, muted
    }

    let mode: Mode
    let cols: Int
    let rows: Int
    let pitch: CGFloat
    let fade: Bool
    let color: Color
    let levels: @MainActor () -> SoundLevels
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var motion = MatrixMotion()

    public init(
        mode: Mode, cols: Int = 17, rows: Int = 13, pitch: CGFloat = 5, fade: Bool = false, color: Color = MycoColor.fg,
        levels: @escaping @MainActor () -> SoundLevels = { .unknown }
    ) {
        self.mode = mode
        self.cols = cols
        self.rows = rows
        self.pitch = pitch
        self.fade = fade
        self.color = color
        self.levels = levels
    }

    public var body: some View {
        TimelineView(.animation(minimumInterval: 1 / 30, paused: reduceMotion)) { timeline in
            let frame = motion.step(to: timeline.date, mode: mode, levels: reduceMotion ? nil : levels(), still: reduceMotion)
            let (cols, rows, pitch, fade, color, mode) = (cols, rows, pitch, fade, color, mode)
            Canvas { context, _ in
                MatrixMotion.draw(frame, mode: mode, in: &context, cols: cols, rows: rows, pitch: pitch, fade: fade, color: color)
            }
        }
        .frame(width: CGFloat(cols) * pitch, height: CGFloat(rows) * pitch)
        .accessibilityHidden(true)
    }
}

/// What the picture remembers between frames: the levels, smoothed
/// (quick to rise, slower to fall), and since when it shows its state.
@MainActor
final class MatrixMotion {
    struct Frame: Sendable {
        var t: Double
        var sinceState: Double
        var input: Double
        var output: Double
        var still: Bool
    }

    private let origin = Date()
    private var input = 0.0
    private var output = 0.0
    private var last: Date?
    private var since = Date()
    private var shown: VoiceMatrix.Mode?

    func step(to now: Date, mode: VoiceMatrix.Mode, levels: SoundLevels?, still: Bool) -> Frame {
        let t = now.timeIntervalSince(origin)
        let dt = min(0.1, last.map { now.timeIntervalSince($0) } ?? 0)
        last = now
        if mode != shown {
            shown = mode
            since = now
        }
        if still {
            input = 0.35
            output = 0.6
        } else {
            func ease(_ value: Double, _ target: Double) -> Double {
                value + (target - value) * (target > value ? min(1, dt * 18) : min(1, dt * 6))
            }
            // Without the audio's levels, a speech-like stand-in by state.
            let synth = max(0, sin(t * .pi * 4.3 + 1.3)) * (0.55 + 0.25 * abs(Self.wobble(t, 2)))
            let available = levels?.available ?? false
            input = ease(input, available ? levels!.input : mode == .listening ? 0.12 + 0.08 * sin(t * 2) : 0)
            output = ease(output, available ? levels!.output : mode == .speaking ? synth : 0)
        }
        return Frame(t: t, sinceState: now.timeIntervalSince(since), input: input, output: output, still: still)
    }

    nonisolated static func wobble(_ t: Double, _ k: Double) -> Double {
        sin(t * 7.1 + k) * 0.5 + sin(t * 13.3 + k * 2) * 0.3 + sin(t * 23.7 + k * 3) * 0.2
    }

    /// 0 below a, 1 above b, smooth between.
    nonisolated static func smooth(_ a: Double, _ b: Double, _ x: Double) -> Double {
        let t = max(0, min(1, (x - a) / (b - a)))
        return t * t * (3 - 2 * t)
    }

    nonisolated static func draw(
        _ frame: Frame, mode: VoiceMatrix.Mode, in context: inout GraphicsContext, cols: Int, rows: Int, pitch: CGFloat, fade: Bool, color: Color
    ) {
        let cx = Double(cols - 1) / 2, cy = Double(rows - 1) / 2
        let maxR = min(cx, cy)
        for r in 0..<rows {
            for c in 0..<cols {
                let dx = Double(c) - cx, dy = Double(r) - cy, d = (dx * dx + dy * dy).squareRoot()
                var on = 0.0
                switch mode {
                case .listening:
                    let radius = 1.2 + frame.input * (maxR - 1.2)
                    on = abs(d - radius) < 0.6 ? 1 : d < radius - 1.4 ? 0.22 : 0
                case .thinking:
                    let angle = atan2(dy, dx)
                    let head = frame.still ? 0 : (frame.sinceState * 5).truncatingRemainder(dividingBy: .pi * 2) - .pi
                    let apart = abs(((angle - head + .pi * 3).truncatingRemainder(dividingBy: .pi * 2)) - .pi)
                    on = abs(d - (maxR - 1.4)) < 0.7 && apart < 1.4 ? 1 - apart / 1.4 : 0
                case .speaking:
                    let wave = abs(wobble(frame.still ? 0.5 : frame.t * 1.6, Double(c) * 0.9)) * 0.8 + 0.2
                    let height = max(0.5, wave * frame.output * (cy + 0.5) * 1.15)
                    on = abs(dy) <= height ? 1 : 0
                case .muted:
                    on = dy == 0 && abs(dx) <= cx - 1 ? 0.35 : 0
                case .connecting:
                    let x = frame.still ? cx : (frame.sinceState * 9).truncatingRemainder(dividingBy: Double(cols + 4)) - 2
                    on = dy == 0 ? max(0, 1 - abs(Double(c) - x) / 2.5) : 0
                }
                // (elliptical distance from the middle, 0...1 at the edge)
                let keep = fade ? 1 - smooth(0.3, 1, ((dx / (cx + 0.5)) * (dx / (cx + 0.5)) + (dy / (cy + 0.5)) * (dy / (cy + 0.5))).squareRoot()) : 1
                guard keep > 0.01 else { continue }
                let alpha = (on > 0 ? 0.3 + 0.7 * on : 0.1) * keep
                let radius = pitch * (on > 0 ? 0.36 : 0.26)
                let center = CGPoint(x: CGFloat(c) * pitch + pitch / 2, y: CGFloat(r) * pitch + pitch / 2)
                context.fill(Path(ellipseIn: CGRect(x: center.x - radius, y: center.y - radius, width: radius * 2, height: radius * 2)),
                             with: .color(color.opacity(alpha)))
            }
        }
    }
}

/// The small mark on something that was passed on by voice. A tap shows
/// the words as they were heard.
public struct VoiceMark: View {
    let label: String
    /// "原话：…"; empty when the words were not kept.
    let heard: String
    @State private var open = false

    public init(label: String, heard: String) {
        self.label = label
        self.heard = heard
    }

    public var body: some View {
        VStack(alignment: .trailing, spacing: 3) {
            Button {
                withAnimation(.snappy(duration: 0.2)) { open.toggle() }
            } label: {
                Label(label, systemImage: "waveform")
                    .labelStyle(.titleAndIcon)
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(MycoColor.muted)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(heard.isEmpty)
            .accessibilityIdentifier("voice.mark")
            .accessibilityHint(heard)
            if open, !heard.isEmpty {
                Text(heard).font(.caption).foregroundStyle(MycoColor.muted)
                    .multilineTextAlignment(.trailing)
                    .padding(.horizontal, 6)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 56)
    }
}
