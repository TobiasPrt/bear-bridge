import SwiftUI

/// The window: its name, the tabs after the setup, and the screen.
struct Screen: View {
    var model: Model

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 24, height: 24).accessibilityHidden(true)
                Text("Bear Bridge").font(.system(size: 14, weight: .semibold)).foregroundStyle(Color(hex: 0x575150))
            }
            .frame(height: 42)
            if let tab { Tabs(model: model, now: tab) }
            page.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .font(.text)
        .foregroundStyle(Color.ink)
        .background(.white)
        .tint(.red1)
    }

    private var tab: Tab? {
        switch model.page {
        case .tab(let tab): tab
        case .removeSure, .removing, .removed: .remove
        default: nil
        }
    }

    @ViewBuilder private var page: some View {
        switch model.page {
        case .starting: Middle("") { Spinner() }
        case .welcome: Welcome(model: model)
        case .check: CheckScreen(model: model)
        case .account: AccountScreen(model: model)
        case .signUp: SignUpScreen(model: model)
        case .browser: BrowserScreen(model: model) { Opener.open(model.signInPage) } back: { model.leaveBrowser() }
        case .notConnected: NotConnected(model: model)
        case .signedIn: SignedIn(model: model)
        case .accounts: Accounts(model: model)
        case .login, .loginWait: LoginScreen(model: model)
        case .loginOn: LoginOn(model: model)
        case .address: AddressScreen(model: model)
        case .takeAddress: TakeAddress(model: model)
        case .who: WhoScreen(model: model)
        case .progress: ProgressScreen(model: model)
        case .done: DoneScreen(model: model)
        case .guide(let agent): GuideScreen(model: model, agent: agent)
        case .others: OthersScreen(model: model)
        case .bot: BotScreen(model: model)
        case .secret: SecretScreen(model: model)
        case .tab(.status): StatusScreen(model: model)
        case .tab(.connect): ConnectScreen(model: model)
        case .tab(.bots): BotsScreen(model: model)
        case .tab(.remove): RemoveScreen(model: model)
        case .removeSure: RemoveSure(model: model)
        case .removing: Removing(model: model)
        case .removed: Removed()
        case .takeOver: TakeOverScreen(model: model)
        case .changing: Middle("Updating the background jobs") { Spinner() }
        case .newerVersion: NewerVersion()
        case .failed: FailedScreen(model: model)
        }
    }
}

struct Tabs: View {
    var model: Model
    var now: Tab

    var body: some View {
        HStack(spacing: 4) {
            ForEach(Tab.allCases, id: \.self) { tab in
                Button { if model.page != .removing, model.page != .removed { model.show(tab) } } label: {
                    Text(tab.rawValue).font(.system(size: 15, weight: tab == now ? .semibold : .regular))
                        .foregroundStyle(tab == now ? Color(hex: 0xA81D21) : .soft)
                        .padding(.horizontal, 16).frame(height: 32)
                        .background(tab == now ? Color(hex: 0xFBECEB) : .clear, in: .rect(cornerRadius: 7))
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(tab == now ? [.isSelected] : [])
            }
        }
        .padding(.top, 2).padding(.bottom, 12).frame(maxWidth: .infinity)
        .overlay(alignment: .bottom) { Rectangle().fill(Color(hex: 0xE9E6E4)).frame(height: 1) }
    }
}

/// A screen with a title, a drawing at the bottom and a bar with the buttons.
struct Board<Inside: View, Left: View, Right: View>: View {
    var title: String
    var lead = ""
    var mayClose = false // says that the app is not needed any more
    var art: Art? // beside the text, in the middle of what is left
    var width: CGFloat = 444 // of the text, when there is a drawing beside it
    var trees: CGFloat? // below it
    var tabs = false
    @ViewBuilder var inside: Inside
    @ViewBuilder var left: Left
    @ViewBuilder var right: Right

    var body: some View {
        VStack(spacing: 0) {
            ZStack(alignment: .bottomLeading) {
                if let trees { Trees(height: trees).padding(.bottom, 14) }
                if let art { art.view.position(x: (64 + width + 880) / 2, y: 0).frame(width: 880, height: 0).offset(y: -32 - art.size.height / 2) }
                VStack(alignment: .leading, spacing: 0) {
                    Text(title).font(.system(size: 28, weight: .semibold)).tracking(-0.4).accessibilityAddTraits(.isHeader)
                        .frame(maxWidth: 752, alignment: .leading)
                    if !lead.isEmpty { Text(lead).font(.system(size: 17)).foregroundStyle(Color(hex: 0x524C4A)).padding(.top, 8).fixedSize(horizontal: false, vertical: true) }
                    if mayClose {
                        Text("You can close this app. Bear Bridge keeps working while this Mac is on and awake.")
                            .font(.small).foregroundStyle(Color.soft).fixedSize().padding(.top, 4)
                    }
                    inside.padding(.top, tabs ? 18 : 24)
                }
                .frame(width: art == nil ? 752 : width, alignment: .leading)
                .padding(.top, tabs ? 26 : 34).padding(.leading, 64)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            }
            .clipped()
            HStack(spacing: 12) {
                left
                Spacer()
                right
            }
            .padding(.horizontal, 24).frame(height: 66)
            .overlay(alignment: .top) { Rectangle().fill(Color(hex: 0xE9E6E4)).frame(height: 1) }
        }
    }
}

/// A screen with little on it, in the middle.
struct Middle<Inside: View>: View {
    var title: String
    var back: (() -> Void)?
    var inside: Inside

    init(_ title: String, back: (() -> Void)? = nil, @ViewBuilder inside: () -> Inside) {
        self.title = title
        self.back = back
        self.inside = inside()
    }

    var body: some View {
        VStack(spacing: 0) {
            ZStack(alignment: .bottom) {
                Trees(height: 194).padding(.bottom, 14)
                VStack(spacing: 30) {
                    Text(title).font(.system(size: 28, weight: .semibold)).tracking(-0.4).accessibilityAddTraits(.isHeader)
                    inside
                }
                .padding(.top, 84)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            }
            HStack {
                if let back { Button("Back", action: back).buttonStyle(Push()).keyboardShortcut(.cancelAction) }
                Spacer()
            }
            .padding(.horizontal, 24).frame(height: 66)
            .overlay(alignment: .top) { Rectangle().fill(Color(hex: 0xE9E6E4)).frame(height: 1) }
        }
    }
}

/// The button for the next step. It turns a spinner while the app waits for
/// something, and is grey when the person has to do something first.
struct Next: View {
    var title = "Continue"
    var busy = false
    var ready = true
    var action: () -> Void

    var body: some View {
        Button(title, action: action).buttonStyle(Push(kind: .main, busy: busy)).disabled(busy || !ready).keyboardShortcut(.defaultAction)
    }
}

struct Back: View {
    var action: () -> Void
    var body: some View { Button("Back", action: action).buttonStyle(Push()).keyboardShortcut(.cancelAction) }
}

/// The way to ask for help, wherever something went wrong or could.
struct Help: View {
    var model: Model
    var problem: Problem
    var quiet = false // while nothing is known to be wrong
    @State private var open = false

    var body: some View {
        Button(quiet ? "Need help?" : "Get help") { open.toggle() }.buttonStyle(Link1(quiet: quiet))
            .popover(isPresented: $open, arrowEdge: .top) { HelpChoices(model: model, problem: problem) }
    }
}

struct HelpChoices: View {
    var model: Model
    var problem: Problem

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button { model.email(problem) } label: { Text("Email us").frame(maxWidth: .infinity) }.buttonStyle(Push())
            Button { model.report(problem) } label: { Text("Report on GitHub").frame(maxWidth: .infinity) }.buttonStyle(Push())
            Text("The details are filled in. You send it.").font(.small).foregroundStyle(Color.soft)
            HStack(spacing: 8) {
                Text(Problem.email).font(.small).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                CopyButton(text: Problem.email, of: "the email address")
            }
        }
        .padding(16).frame(width: 400)
        .foregroundStyle(Color.ink)
    }
}
