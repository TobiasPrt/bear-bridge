import SwiftUI

/// What the person does in the browser: a list to tick off on the left, and on
/// the right a drawing of where to find the step that is next.
///
/// The ticks only help the person. Nothing waits for them.
struct Steps: View {
    var steps: [Step]
    @State private var done: Set<Int> = []
    @State private var picked: Int? // the person looks at this one

    private var next: Int? { steps.indices.first { !done.contains($0) } }
    private var shown: Int { picked ?? next ?? steps.count - 1 }

    var body: some View {
        HStack(alignment: .top, spacing: 24) {
            VStack(spacing: 6) {
                ForEach(steps.indices, id: \.self) { row($0) }
            }
            .frame(width: 264)
            Sketch(page: steps[shown].page)
                .accessibilityElement()
                .accessibilityLabel("Drawing: " + steps[shown].says)
                .accessibilityAddTraits(.isImage)
        }
    }

    private func row(_ i: Int) -> some View {
        let step = steps[i]
        let ticked = done.contains(i)
        return HStack(spacing: 4) {
            Button { tick(i) } label: {
                Tick(on: ticked, next: i == next).frame(width: 36, height: 36).contentShape(.circle)
            }
            .buttonStyle(.plain)
            .help(ticked ? "Not done yet" : "Done")
            .accessibilityRepresentation {
                Toggle(step.title, isOn: Binding(get: { done.contains(i) }, set: { _ in tick(i) }))
            }
            Button { picked = i } label: {
                VStack(alignment: .leading, spacing: 1) {
                    Text("\(i + 1). \(step.title)").font(.system(size: 15, weight: .semibold)).foregroundStyle(ticked ? Color.soft : .ink)
                    if !step.detail.isEmpty { Text(step.detail).font(.system(size: 13)).foregroundStyle(Color.soft) }
                }
                .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Step \(i + 1) of \(steps.count): \(step.title). \(step.detail)")
            .accessibilityHint("Shows where to find it")
            .accessibilityAddTraits(i == shown ? .isSelected : [])
        }
        .padding(.horizontal, 6).padding(.vertical, 7)
        .background(i == shown ? Color(hex: 0xFBF1F0) : .white, in: .rect(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(i == shown ? Color.red1.opacity(0.55) : Color.edge))
    }

    private func tick(_ i: Int) {
        if done.remove(i) != nil {
            picked = i
        } else {
            done.insert(i)
            picked = nil // on to the next one
        }
    }
}

/// The circle to tick.
private struct Tick: View {
    var on: Bool
    var next: Bool
    @State private var hover = false

    var body: some View {
        ZStack {
            if on {
                Circle().fill(Color.green1)
                Image(systemName: "checkmark").font(.system(size: 11, weight: .bold)).foregroundStyle(.white)
            } else {
                Circle().fill(.white)
                Circle().strokeBorder(next ? Color.red1 : Color(hex: 0xA39D99), lineWidth: next ? 2 : 1.5)
                if hover { Image(systemName: "checkmark").font(.system(size: 11, weight: .bold)).foregroundStyle(Color(hex: 0xA39D99)) }
            }
        }
        .frame(width: 22, height: 22)
        .onHover { hover = $0 }
    }
}

struct Step {
    var title: String
    var detail = ""
    var page: Sketch.Page
    var says: String // the drawing, for VoiceOver

    static let signIn = [
        Step(title: "Log in", page: .logIn, says: "the Cloudflare page with Email, Password and the button Log in"),
        Step(title: "Pick your account", detail: "Then Review permissions", page: .account, says: "a list of accounts, one of them ticked, above the button Review permissions"),
        Step(title: "Click Authorize", page: .authorize, says: "the list of permissions with the button Authorize below it"),
    ]

    static let signUp = [
        Step(title: "Create your account", detail: "Then Create Account", page: .signUp, says: "the sign-up page with Email, Password and the button Create Account"),
        Step(title: "Confirm your email", detail: "Use the link Cloudflare sends", page: .email, says: "your mail with a message from Cloudflare, and the link in it"),
        Step(title: "Log in here", detail: "With the button below", page: .app, says: "this window, with the button Log in with Cloudflare at the bottom right"),
    ]

    static let turnOnLogin = [
        Step(title: "Click Get started", detail: "At the top right", page: .welcome, says: "the page Welcome to Cloudflare Zero Trust, with the button Get started at the top right"),
        Step(title: "Choose the Free plan", detail: "Select plan, on the left", page: .plan, says: "three plans side by side, with the button Select plan under Zero Trust Free, on the left, marked"),
        Step(title: "Add a way to pay", detail: "Nothing is charged", page: .pay, says: "the page Activate Zero Trust Free with the ways to pay marked, and beside it Due today 0 dollars a month"),
        Step(title: "Continue to Zero Trust", page: .paid, says: "the words Purchase complete and below them the button Continue to Zero Trust"),
    ]
}

/// A page in a window, in a few lines. Words are only on what helps to find the
/// way, as Cloudflare writes them. Red is on what to click or fill in.
struct Sketch: View {
    enum Page { case logIn, account, authorize, signUp, email, app, welcome, plan, pay, paid }
    var page: Page

    private static let line = Color(hex: 0xD2CECC)
    private static let grey = Color(hex: 0xEAE7E5)

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 5) {
                ForEach(0..<3, id: \.self) { _ in Circle().strokeBorder(Self.line, lineWidth: 1.5).frame(width: 8, height: 8) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay {
                if page == .app {
                    word("Bear Bridge")
                } else if let address {
                    Text(address).font(.system(size: 11.5)).foregroundStyle(Color.soft)
                        .frame(width: 250, height: 18).background(Color(hex: 0xF4F2F1), in: .capsule)
                }
            }
            .padding(.horizontal, 12).frame(height: 30)
            rule
            content.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .frame(width: 464, height: 300)
        .background(.white)
        .clipShape(.rect(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Self.line, lineWidth: 1.5))
    }

    private var address: String? {
        switch page {
        case .logIn: "dash.cloudflare.com/login"
        case .account, .authorize, .welcome, .plan, .pay, .paid: "dash.cloudflare.com"
        case .signUp: "dash.cloudflare.com/sign-up"
        case .email, .app: nil
        }
    }

    @ViewBuilder private var content: some View {
        switch page {
        case .logIn: form("Log in")
        case .signUp: form("Create Account")
        case .account: account
        case .authorize: authorize
        case .email: email
        case .app: app
        case .welcome: welcome
        case .plan: plan
        case .pay: pay
        case .paid: paid
        }
    }

    private func form(_ button: String) -> some View {
        VStack(alignment: .leading, spacing: 13) {
            bar(130, 11).frame(maxWidth: .infinity)
            field("Email")
            field("Password")
            key(button, wide: true).padding(.top, 5)
        }
        .frame(width: 230)
    }

    private var account: some View {
        VStack(alignment: .leading, spacing: 10) {
            bar(190, 11).frame(maxWidth: .infinity).padding(.bottom, 6)
            word("Select account(s)")
            choice(ticked: true, width: 150)
            choice(ticked: false, width: 110)
            key("Review permissions", wide: true).padding(.top, 8)
        }
        .frame(width: 270)
    }

    private func choice(ticked: Bool, width: CGFloat) -> some View {
        HStack(spacing: 10) {
            ZStack {
                if ticked {
                    Circle().fill(Color.red1)
                    Image(systemName: "checkmark").font(.system(size: 8, weight: .black)).foregroundStyle(.white)
                } else {
                    Circle().strokeBorder(Self.line, lineWidth: 1.5)
                }
            }
            .frame(width: 15, height: 15)
            bar(width)
            Spacer()
        }
        .padding(.horizontal, 10).frame(height: 34)
        .overlay(RoundedRectangle(cornerRadius: 7).strokeBorder(ticked ? Color.red1 : Self.line, lineWidth: 1.5))
    }

    private var authorize: some View {
        VStack(spacing: 11) {
            bar(190, 11).padding(.bottom, 8)
            ForEach(Array([150.0, 185, 125].enumerated()), id: \.offset) { _, width in
                HStack(spacing: 10) {
                    RoundedRectangle(cornerRadius: 5).strokeBorder(Self.line, lineWidth: 1.5).frame(width: 22, height: 22)
                    bar(width)
                    Spacer()
                }
            }
            key("Authorize", wide: true).padding(.top, 10)
            Text("Cancel").font(.system(size: 12)).foregroundStyle(Color.soft)
        }
        .frame(width: 260)
    }

    private var email: some View {
        HStack(spacing: 0) {
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 6) {
                    word("Cloudflare")
                    bar(110, 7)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 14).frame(height: 52)
                .background(Color(hex: 0xFBF1F0))
                ForEach(0..<3, id: \.self) { _ in
                    rule
                    VStack(alignment: .leading, spacing: 8) {
                        bar(70, 7)
                        bar(110, 7)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 14).frame(height: 52)
                }
                Spacer(minLength: 0)
            }
            .frame(width: 160)
            Rectangle().fill(Self.line).frame(width: 1)
            VStack(alignment: .leading, spacing: 13) {
                bar(190, 11).padding(.bottom, 8)
                bar(240)
                bar(215)
                RoundedRectangle(cornerRadius: 6).fill(Color.red1).frame(width: 150, height: 30)
                    .overlay(Capsule().fill(.white.opacity(0.85)).frame(width: 90, height: 6))
                    .marked().padding(.vertical, 10)
                bar(230)
                bar(160)
            }
            .padding(24).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private var app: some View {
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 14) {
                bar(200, 11).padding(.bottom, 6)
                ForEach(0..<3, id: \.self) { _ in
                    HStack(spacing: 10) {
                        Circle().strokeBorder(Self.line, lineWidth: 1.5).frame(width: 16, height: 16)
                        bar(120)
                    }
                }
            }
            .padding(28).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            rule
            HStack(spacing: 10) {
                ghost("Back")
                Spacer()
                ghost("Open again")
                Text("Log in with Cloudflare").font(.system(size: 12.5, weight: .semibold)).foregroundStyle(Color.red1)
                    .padding(.horizontal, 12).frame(height: 30)
                    .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Color.red1, lineWidth: 2))
                    .marked()
            }
            .padding(.horizontal, 16).frame(height: 56)
        }
    }

    private var welcome: some View {
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 0) {
                item { word("Account home") }
                item { bar(70) }
                item { bar(95) }
                item { bar(60) }
                item { word("Application security", size: 11.5) }
                item { word("Zero Trust") }
                Text("Overview").font(.system(size: 12, weight: .semibold)).foregroundStyle(Color.ink)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 10).frame(height: 26)
                    .background(Color(hex: 0xF0EDEC), in: .rect(cornerRadius: 6))
                    .padding(.leading, 20).padding(.trailing, 8)
                item { bar(75) }
            }
            .padding(.vertical, 8)
            .frame(width: 140)
            .frame(maxHeight: .infinity, alignment: .top)
            Rectangle().fill(Self.line).frame(width: 1)
            VStack(alignment: .leading, spacing: 11) {
                HStack(spacing: 8) {
                    Spacer()
                    ghost("Zero Trust documentation", size: 11)
                    key("Get started")
                }
                .padding(.bottom, 14)
                Text("Welcome to Cloudflare Zero Trust").font(.system(size: 15, weight: .semibold)).foregroundStyle(Color(hex: 0x4A4543))
                bar(260)
                bar(200).padding(.bottom, 10)
                ForEach(0..<3, id: \.self) { _ in
                    HStack(spacing: 8) {
                        Image(systemName: "checkmark").font(.system(size: 9, weight: .bold)).foregroundStyle(Self.line)
                        bar(140)
                    }
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func item(@ViewBuilder _ inside: () -> some View) -> some View {
        inside().frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 12).frame(height: 27)
    }

    private var plan: some View {
        VStack(spacing: 14) {
            Text("Choose a plan").font(.system(size: 17)).foregroundStyle(Color(hex: 0x4A4543))
            HStack(spacing: 10) {
                column("Zero Trust Free", "$0 / seat / month", "Select plan", marked: true)
                column("Zero Trust Standard", "$7 / seat / month", "Select plan", marked: false)
                column("Zero Trust Enterprise", "Custom", "Contact sales", marked: false)
            }
        }
    }

    private func column(_ name: String, _ price: String, _ button: String, marked: Bool) -> some View {
        VStack(alignment: .leading, spacing: 9) {
            Text(name).font(.system(size: 11.5, weight: .semibold)).foregroundStyle(marked ? Color.red1 : Color.soft)
                .lineLimit(1).minimumScaleFactor(0.9)
            Text(price).font(.system(size: 11, weight: .medium)).foregroundStyle(Color(hex: 0x4A4543))
            Text(button).font(.system(size: 12, weight: .semibold)).foregroundStyle(marked ? Color.white : .soft)
                .frame(maxWidth: .infinity).frame(height: 28)
                .background(marked ? Color.red1 : .white, in: .rect(cornerRadius: 6))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(marked ? Color.red1 : Self.line, lineWidth: 1.5))
                .background { if marked { Color.clear.marked() } }
                .padding(.vertical, 5)
            bar(100, 7)
            bar(84, 7)
            bar(108, 7)
            bar(76, 7)
        }
        .padding(10).frame(width: 138, alignment: .leading)
        .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(marked ? Color.red1 : Self.line, lineWidth: marked ? 2 : 1.5))
    }

    private var pay: some View {
        checkout {
            VStack(spacing: 7) {
                way("Apple Pay")
                way("Google Pay")
                way("PayPal")
                HStack(spacing: 8) {
                    rule
                    Text("OR").font(.system(size: 10)).foregroundStyle(Color.soft)
                    rule
                }
                VStack(spacing: 0) {
                    cardRow
                    rule
                    HStack(spacing: 0) {
                        cardRow
                        Rectangle().fill(Self.line).frame(width: 1, height: 26)
                        cardRow
                    }
                }
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Self.line, lineWidth: 1.5))
            }
            .padding(9)
            .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Color.red1, lineWidth: 2))
            .marked(radius: 9)
        }
    }

    private var paid: some View {
        checkout {
            VStack(alignment: .leading, spacing: 10) {
                word("Purchase complete").padding(.top, 8)
                bar(210)
                bar(170)
                key("Continue to Zero Trust", wide: true).padding(.top, 14)
            }
        }
    }

    /// The page where the plan is bought: on the left what to do, on the right
    /// what it costs.
    private func checkout(@ViewBuilder _ inside: () -> some View) -> some View {
        HStack(alignment: .top, spacing: 12) {
            VStack(alignment: .leading, spacing: 10) {
                Text("Activate Zero Trust Free").font(.system(size: 15, weight: .semibold)).foregroundStyle(Color(hex: 0x4A4543))
                inside()
            }
            .padding(12)
            .frame(width: 266, alignment: .leading)
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Self.line, lineWidth: 1.5))
            VStack(alignment: .leading, spacing: 10) {
                word("Order summary")
                rule
                bar(120)
                bar(90).padding(.bottom, 8)
                rule
                HStack {
                    word("Due today")
                    Spacer()
                    word("$0/month")
                }
            }
            .padding(12)
            .frame(width: 162, alignment: .leading)
            .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Self.line, lineWidth: 1.5))
        }
        .padding(.top, 10)
        .frame(maxHeight: .infinity, alignment: .top)
    }

    private func way(_ name: String) -> some View {
        Text(name).font(.system(size: 12, weight: .semibold)).foregroundStyle(Color(hex: 0x4A4543))
            .frame(maxWidth: .infinity).frame(height: 27)
            .background(Self.grey, in: .rect(cornerRadius: 6))
    }

    private var cardRow: some View {
        bar(52, 6).frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 9).frame(height: 26)
    }

    private var rule: some View { Rectangle().fill(Self.line).frame(height: 1) }

    private func bar(_ width: CGFloat, _ height: CGFloat = 8) -> some View {
        Capsule().fill(Self.grey).frame(width: width, height: height)
    }

    private func word(_ text: String, size: CGFloat = 12.5) -> some View {
        Text(text).font(.system(size: size, weight: .medium)).foregroundStyle(Color(hex: 0x4A4543)).fixedSize()
    }

    private func field(_ name: String) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            word(name)
            RoundedRectangle(cornerRadius: 6).strokeBorder(Self.line, lineWidth: 1.5).frame(height: 30)
        }
    }

    /// The red button to click.
    private func key(_ text: String, wide: Bool = false) -> some View {
        Text(text).font(.system(size: 13, weight: .semibold)).foregroundStyle(.white)
            .fixedSize(horizontal: !wide, vertical: false).padding(.horizontal, wide ? 0 : 14)
            .frame(maxWidth: wide ? .infinity : nil).frame(height: 32)
            .background(Color.red1, in: .rect(cornerRadius: 6))
            .marked()
    }

    private func ghost(_ text: String, size: CGFloat = 12.5) -> some View {
        Text(text).font(.system(size: size, weight: .medium)).foregroundStyle(Color.soft).fixedSize()
            .padding(.horizontal, 12).frame(height: 30)
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Self.line, lineWidth: 1.5))
    }
}

extension View {
    /// A soft red ring, so that the eye goes there first.
    fileprivate func marked(radius: CGFloat = 6) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius + 5).stroke(Color.red1.opacity(0.22), lineWidth: 4).padding(-4).allowsHitTesting(false))
    }
}
