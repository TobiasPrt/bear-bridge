import SwiftUI

extension Color {
    init(hex: UInt32) {
        self.init(.sRGB, red: Double(hex >> 16 & 255) / 255, green: Double(hex >> 8 & 255) / 255, blue: Double(hex & 255) / 255)
    }

    static let red1 = Color(hex: 0xCA292D) // the red of the logo
    static let ink = Color(hex: 0x232020)
    static let soft = Color(hex: 0x625C59)
    static let edge = Color(hex: 0xE3E0DE)
    static let warm = Color(hex: 0xFDF4E4)
    static let amber = Color(hex: 0xB4540A)
    static let green1 = Color(hex: 0x1F6340)
}

extension Font {
    static let text = Font.system(size: 16)
    static let bold = Font.system(size: 16, weight: .semibold)
    static let small = Font.system(size: 15)
}

/// The buttons: a red one for the next step, white ones for the rest. One that is
/// busy turns a spinner and keeps its colour. Disable it meanwhile.
struct Push: ButtonStyle {
    enum Kind { case main, plain, danger }
    var kind = Kind.plain
    var big = false
    var busy = false
    @Environment(\.isEnabled) private var enabled
    @State private var hover = false

    func makeBody(configuration: Configuration) -> some View {
        let down = configuration.isPressed
        let dim = !enabled && !busy
        HStack(spacing: 9) {
            if busy { Spinner(size: 16, line: 2, color: kind == .main ? .white : .red1, ring: kind == .main ? .white.opacity(0.35) : Color(hex: 0xE3E0DE)) }
            configuration.label
        }
            .font(.system(size: big ? 17 : 16, weight: .medium))
            .lineLimit(1)
            .foregroundStyle(dim ? Color(hex: 0x837D7A) : kind == .main ? .white : kind == .danger ? .red1 : .ink)
            .padding(.horizontal, 16)
            .frame(minWidth: big ? 180 : nil, minHeight: big ? 44 : 36)
            .background(background(down: down, dim: dim), in: .rect(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(dim ? Color(hex: 0xE7E4E2) : kind == .plain ? Color(hex: 0xD2CECC) : .red1))
            .contentShape(.rect)
            .onHover { hover = $0 }
    }

    private func background(down: Bool, dim: Bool) -> Color {
        if dim { return Color(hex: 0xEEECEA) }
        if busy { return kind == .main ? .red1 : .white }
        if kind == .main { return down ? Color(hex: 0x8D1A1D) : hover ? Color(hex: 0xAD1F23) : .red1 }
        if kind == .danger { return down || hover ? Color(hex: 0xFBECEB) : .white }
        return down ? Color(hex: 0xECE9E7) : hover ? Color(hex: 0xF6F4F3) : .white
    }
}

/// A link in the text or in the lower bar.
struct Link1: ButtonStyle {
    var quiet = false // small and grey
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(quiet ? .small : .text).underline().foregroundStyle(quiet ? Color.soft : .red1).opacity(configuration.isPressed ? 0.6 : 1).contentShape(.rect)
    }
}

/// Text on a button with the logo of Cloudflare.
struct CloudflareLabel: View {
    var text: String
    var body: some View {
        HStack(spacing: 12) {
            Image(art: "cloudflare").resizable().frame(width: 44, height: 20).accessibilityHidden(true)
            Text(text)
        }
    }
}

extension Image {
    init(art name: String) {
        let url = Bundle.main.url(forResource: name, withExtension: "png")
        self.init(nsImage: url.flatMap { NSImage(contentsOf: $0) } ?? NSImage())
    }
}

/// The drawings. Each has its size from the design, so that all lines are
/// equally thick.
enum Art: String {
    case hero, reading, building, waving, broken

    var size: CGSize {
        switch self {
        case .hero: CGSize(width: 361, height: 234)
        case .reading: CGSize(width: 231, height: 201)
        case .building: CGSize(width: 330, height: 143)
        case .waving: CGSize(width: 181, height: 193)
        case .broken: CGSize(width: 288, height: 176)
        }
    }

    @MainActor var view: some View {
        Image(art: rawValue).resizable().frame(width: size.width, height: size.height)
            .overlay(alignment: .top) { landscape.frame(width: size.width + 2 * Landscape.reach.width, height: size.height + Landscape.reach.height) }
            .accessibilityHidden(true)
    }
}

/// The landscape at the bottom. Less of it shows when there is more above.
struct Trees: View {
    var height: CGFloat = 292
    var body: some View {
        Image(art: "trees").resizable().frame(width: 880, height: 292)
            .overlay(alignment: .top) { Landscape.trees.frame(width: 880 + 2 * Landscape.reach.width, height: 292) }
            .frame(height: height, alignment: .bottom).clipped().accessibilityHidden(true)
    }
}

struct Dot: View {
    var mark: Mark
    @Environment(\.accessibilityReduceMotion) private var still

    var body: some View {
        ZStack {
            switch mark {
            case .good: sign("checkmark", .green1, Color(hex: 0xD2E6DD))
            case .bad: text("!", .white, .amber)
            case .unknown: text("?", Color(hex: 0x3F3A38), Color(hex: 0xEDEAE8))
            case .update: sign("arrow.up", Color(hex: 0x3F3A38), Color(hex: 0xEDEAE8))
            case .number(let n): text("\(n)", Color(hex: 0x3F3A38), Color(hex: 0xEDEAE8))
            case .wait: Circle().fill(Color(hex: 0xEDEAE8))
            case .run: Spinner(size: 24)
            }
        }
        .frame(width: 24, height: 24)
        .accessibilityElement()
        .accessibilityLabel(says)
    }

    private var says: String {
        switch mark {
        case .good: "Done"
        case .bad: "Needs attention"
        case .unknown: "Unknown"
        case .update: "New"
        case .number(let n): "Step \(n)"
        case .wait: "Waiting"
        case .run: "Working"
        }
    }

    private func sign(_ name: String, _ color: Color, _ back: Color) -> some View {
        Circle().fill(back).overlay(Image(systemName: name).font(.system(size: 11, weight: .bold)).foregroundStyle(color))
    }

    private func text(_ s: String, _ color: Color, _ back: Color) -> some View {
        Circle().fill(back).overlay(Text(s).font(.system(size: 14, weight: .bold)).foregroundStyle(color))
    }
}

struct Spinner: View {
    var size: CGFloat = 36
    var line: CGFloat = 3
    var color = Color.red1
    var ring = Color(hex: 0xEDEAE8)
    @Environment(\.accessibilityReduceMotion) private var still

    var body: some View {
        TimelineView(.animation(minimumInterval: still ? 0.5 : 1 / 30)) { time in
            let turn = time.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1)
            Circle().stroke(ring, lineWidth: line)
                .overlay(Circle().trim(from: 0, to: 0.25).stroke(color, lineWidth: line).rotationEffect(.degrees(turn * 360)))
                .padding(line / 2)
        }
        .frame(width: size, height: size)
        .accessibilityElement()
        .accessibilityLabel("Working")
    }
}

/// A list with a frame around it.
struct Rows: View {
    var rows: [Row]
    var tight = false

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(rows.enumerated()), id: \.element.id) { i, row in
                if i > 0 { Rectangle().fill(Color(hex: 0xEDEAE8)).frame(height: 1) }
                RowView(row: row, tight: tight)
            }
        }
        .framed()
    }
}

struct RowView: View {
    var row: Row
    var tight = false

    var body: some View {
        HStack(spacing: 14) {
            Dot(mark: row.mark)
            VStack(alignment: .leading, spacing: 1) {
                Text(row.title).font(.bold)
                if !row.detail.isEmpty {
                    Text(row.detail).font(.small).foregroundStyle(Color.soft).fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if !row.button.isEmpty {
                Button(action: row.action) {
                    if row.cloudflare { CloudflareLabel(text: row.button) } else { Text(row.button) }
                }
                .buttonStyle(Push(kind: row.main ? .main : .plain))
                .fixedSize()
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, !tight ? 9 : row.detail.isEmpty ? 4 : 7)
        .frame(minHeight: tight ? 43 : 54)
        .background(row.mark == .bad ? Color.warm : .clear)
    }
}

extension View {
    /// It is white inside, so a drawing never shines through.
    func framed() -> some View {
        background(.white).clipShape(.rect(cornerRadius: 10)).overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.edge))
    }

    func note(_ color: Color = Color(hex: 0xFDF3D7)) -> some View {
        font(.small).padding(.horizontal, 16).padding(.vertical, 12).background(color, in: .rect(cornerRadius: 10))
    }
}

/// The address or a command, with a button that copies it.
struct CopyBox: View {
    var text: String
    var small = false

    var body: some View {
        HStack(spacing: 12) {
            Text(text).font(.system(size: small ? 14 : 16, design: .monospaced)).lineLimit(2).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
            CopyButton(text: text)
        }
        .padding(.leading, small ? 14 : 18).padding(.trailing, 10).padding(.vertical, 9)
        .background(Color(hex: 0xF8F6F5))
        .framed()
    }
}

struct CopyButton: View {
    var text: String
    var secret = false
    var of = ""
    @State private var copied = false

    var body: some View {
        Button(copied ? "Copied" : "Copy") {
            Opener.copy(text, secret: secret)
            copied = true
            Task {
                try? await Task.sleep(for: .seconds(2))
                copied = false
            }
        }
        .buttonStyle(Push())
        .accessibilityLabel(copied ? "Copied" : of.isEmpty ? "Copy" : "Copy \(of)")
        .fixedSize()
    }
}

/// One of several choices.
struct Pick<Inside: View>: View {
    var title: String
    var on: Bool
    var action: () -> Void
    @ViewBuilder var inside: Inside

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button(action: action) {
                HStack(spacing: 14) {
                    Circle().strokeBorder(on ? Color.red1 : Color(hex: 0xA39D99), lineWidth: on ? 5.5 : 1.5).frame(width: 18, height: 18)
                    Text(title).font(.bold).foregroundStyle(Color.ink)
                    Spacer(minLength: 0)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(on ? [.isSelected] : [])
            if on { inside.padding(.leading, 32) }
        }
        .padding(.horizontal, 18).padding(.vertical, 14)
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(on ? Color.red1 : Color(hex: 0xDAD6D4), lineWidth: on ? 2 : 1))
    }
}

extension Pick where Inside == EmptyView {
    init(title: String, on: Bool, action: @escaping () -> Void) {
        self.init(title: title, on: on, action: action) { EmptyView() }
    }
}

struct Field: View {
    var title: String
    @Binding var text: String
    var width: CGFloat
    var wrong = false
    var submit: () -> Void = {}
    @FocusState private var focus: Bool

    var body: some View {
        TextField(title, text: $text, prompt: Text(""))
            .textFieldStyle(.plain).font(.text).labelsHidden().autocorrectionDisabled()
            .focused($focus).onSubmit(submit)
            .padding(.horizontal, 12).frame(width: width, height: 40)
            .background(.white, in: .rect(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(wrong || focus ? Color.red1 : Color(hex: 0xBFB9B6), lineWidth: wrong || focus ? 2 : 1))
            .accessibilityLabel(title)
    }
}
