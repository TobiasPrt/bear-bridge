import SwiftUI

struct Welcome: View {
    var model: Model

    var body: some View {
        VStack(spacing: 0) {
            Art.hero.view.padding(.top, 62)
            Text("Your Bear notes, in Claude and Grok").font(.system(size: 32, weight: .semibold)).tracking(-0.5).padding(.top, 32).accessibilityAddTraits(.isHeader)
            Text("First, a quick check of this Mac.").font(.system(size: 17)).foregroundStyle(Color(hex: 0x524C4A)).padding(.top, 6)
            Button("Start") { model.checkMac() }.buttonStyle(Push(kind: .main, big: true)).keyboardShortcut(.defaultAction).padding(.top, 22)
            Spacer()
            Button("Made by Tobias") { Opener.open("https://tobiaspoertner.com") }.buttonStyle(Link1(quiet: true)).accessibilityAddTraits(.isLink).padding(.bottom, 20)
        }
    }
}

struct CheckScreen: View {
    /// Just wide enough for the small text of every row on one line.
    static let width: CGFloat = 540
    var model: Model

    var body: some View {
        let rows = model.macRows
        let bad = rows.filter { $0.mark == .bad }.count
        let open = rows.contains { $0.mark == .bad || $0.mark == .unknown }
        // With a lot to say there is no room for the bear.
        let full = rows.filter { !$0.detail.isEmpty }.count > 3
        Board(title: bad == 0 || model.checking ? "Is this Mac ready?" : Model.title(problems: bad), art: .reading, width: Self.width) {
            Rows(rows: rows, tight: full)
        } left: {
            Back { model.stop(); model.page = .welcome }
            if open, !model.checking {
                Help(model: model, problem: Problem(place: "Setup", step: "Is this Mac ready", error: rows.filter { $0.mark != .good }.map(\.title).joined(separator: ", ")), quiet: bad == 0)
            }
        } right: {
            if open, !model.checking { Button("Check again") { model.checkMac() }.buttonStyle(Push()) }
            Next(busy: model.checking, ready: model.macReady) { model.stop(); model.page = .account }
        }
    }
}

struct AccountScreen: View {
    var model: Model

    var body: some View {
        Middle("Do you have a Cloudflare account?", back: { model.checkMac() }) {
            VStack(spacing: 14) {
                button("Log in with Cloudflare") { model.startSetup() }
                button("Sign up with Cloudflare") {
                    model.page = .signUp
                    Opener.open(SignUpScreen.address)
                }
            }
        }
    }

    private func button(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            CloudflareLabel(text: title).font(.system(size: 17, weight: .medium)).padding(.leading, 8).frame(width: 298, height: 56, alignment: .leading)
        }
        .buttonStyle(Push())
    }
}

/// Nobody tells the app when the account is there, so the person does.
struct SignUpScreen: View {
    static let address = "https://dash.cloudflare.com/sign-up"
    var model: Model

    var body: some View {
        Board(title: "Continue in your browser", trees: 92) {
            Steps(steps: Step.signUp)
        } left: {
            Back { model.page = .account }
            Help(model: model, problem: Problem(place: "Setup", step: "Create an account", error: ""), quiet: true)
        } right: {
            Button("Open again") { Opener.open(Self.address) }.buttonStyle(Push())
            Button { model.startSetup() } label: { CloudflareLabel(text: "Log in with Cloudflare") }.buttonStyle(Push())
        }
    }
}

/// The sign-in happens in the browser, and the app notices by itself.
struct BrowserScreen: View {
    var model: Model
    var open: () -> Void
    var back: () -> Void

    var body: some View {
        Board(title: "Continue in your browser", trees: 92) {
            Steps(steps: Step.signIn)
        } left: {
            Back(action: back)
            Help(model: model, problem: Problem(place: "Sign in", step: "Continue in your browser", error: ""), quiet: true)
        } right: {
            Spinner(size: 22)
            Button("Open again", action: open).buttonStyle(Push())
        }
    }
}

struct NotConnected: View {
    var model: Model

    var body: some View {
        Board(title: "Not connected", lead: "Nothing was changed at Cloudflare.", art: .broken) {
            if let error = model.problem?.error, !error.isEmpty, !error.hasPrefix("stopped") {
                Text(error.prefix(1).uppercased() + error.dropFirst() + ".").foregroundStyle(Color.soft).fixedSize(horizontal: false, vertical: true)
            }
        } left: {
            Help(model: model, problem: model.problem ?? Problem(place: "Sign in", step: "Not connected", error: ""))
        } right: {
            Button("Cancel") { model.leaveBrowser() }.buttonStyle(Push()).keyboardShortcut(.cancelAction)
            Next(title: "Try again") { model.signInAgain() }
        }
    }
}

struct SignedIn: View {
    var model: Model

    var body: some View {
        Board(title: "You are signed in", trees: 292) {
            Rows(rows: [Row(id: "account", mark: .good, title: model.setup.account, detail: model.setup.email)])
        } left: {
            Back { model.stop(); model.page = .account }
        } right: {
            Next(busy: model.busy) { model.go(.login) }
        }
    }
}

struct Accounts: View {
    var model: Model
    @State private var chosen = ""

    var body: some View {
        Board(title: "Which account?", trees: model.setup.accounts.count > 3 ? 97 : 194) {
            ScrollView {
                VStack(spacing: 12) {
                    ForEach(model.setup.accounts, id: \.id) { account in
                        Pick(title: account.name, on: chosen == account.id) { chosen = account.id }
                    }
                }
                .padding(1)
            }
            .scrollBounceBehavior(.basedOnSize)
        } left: {
            Back { model.stop(); model.page = .account }
        } right: {
            Next(busy: model.busy, ready: !chosen.isEmpty) { model.chooseAccount(chosen) }
        }
    }
}

/// The same screen before and while the person turns on the login, so that
/// the list stays in sight.
struct LoginScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Turn on the login", lead: "So only you get in.", trees: 92) {
            Steps(steps: Step.turnOnLogin)
        } left: {
            Back { model.page = .signedIn }
            if model.page == .loginWait {
                Help(model: model, problem: Problem(place: "Setup", step: "Turn on the login", error: ""), quiet: true)
            }
        } right: {
            if model.page == .loginWait {
                Spinner(size: 22)
                Button("Open again") { model.openLogin() }.buttonStyle(Push())
            } else {
                Next(title: "Open Cloudflare") { model.openLogin() }
            }
        }
    }
}

struct LoginOn: View {
    var model: Model

    var body: some View {
        Board(title: model.setup.turnedOn ? "The login is on" : "The login is already on", trees: 292) {
            Rows(rows: model.setup.turnedOn
                ? [Row(id: "in", mark: .good, title: "Signed in to Cloudflare"), Row(id: "you", mark: .good, title: "Only you get in")]
                : [Row(id: "on", mark: .good, title: "No plan or card needed")])
        } left: {
            Back { model.page = .signedIn }
        } right: {
            Next(busy: model.busy) { model.go(.address) }
        }
    }
}

struct AddressScreen: View {
    @Bindable var model: Model

    var body: some View {
        let setup = model.setup
        let empty = setup.own && setup.domains.isEmpty
        Board(title: "Pick your address", trees: 194) {
            VStack(spacing: 12) {
                Pick(title: "Free address", on: !setup.own) { choose(own: false) } inside: {
                    VStack(alignment: .leading, spacing: 10) {
                        if setup.subdomain.isEmpty || setup.wordIsTaken {
                            HStack(spacing: 8) {
                                if setup.wordIsTaken {
                                    Field(title: "Word in front", text: $model.setup.word, width: 150, wrong: wrong)
                                    Text(".")
                                } else {
                                    Text("bear.")
                                }
                                if setup.subdomain.isEmpty {
                                    Field(title: "Your name", text: $model.setup.name, width: 220, wrong: wrong && !setup.wordIsTaken, submit: next)
                                    Text(".workers.dev")
                                } else {
                                    Text(setup.subdomain + ".workers.dev")
                                }
                            }
                            if setup.subdomain.isEmpty {
                                if setup.nameNote.isEmpty {
                                    Text("Any name you like. It becomes part of your address.").font(.small).foregroundStyle(Color.soft)
                                } else {
                                    Text(setup.nameNote).font(.small).foregroundStyle(Color.amber)
                                }
                            }
                        } else {
                            Text(setup.host).font(.system(size: 15, design: .monospaced)).textSelection(.enabled)
                        }
                        verdict
                    }
                }
                Pick(title: "My own domain", on: setup.own) { choose(own: true) } inside: {
                    if empty {
                        HStack {
                            Text("No domain at Cloudflare yet.").foregroundStyle(Color.soft)
                            Spacer()
                            Button("Check again") { model.lookForDomains() }.buttonStyle(Push()).disabled(model.busy)
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 8) {
                                Field(title: "Word in front", text: $model.setup.word, width: 170, wrong: wrong, submit: next)
                                Text(".")
                                Picker("Domain", selection: $model.setup.domain) {
                                    ForEach(setup.domains, id: \.self) { Text($0).tag($0) }
                                }
                                .labelsHidden().controlSize(.large).frame(maxWidth: 340)
                            }
                            verdict
                        }
                    }
                }
            }
        } left: {
            Back { model.page = .loginOn }
            if wrong { Help(model: model, problem: Problem(place: "Setup", step: "Pick your address", error: setup.hostSays ?? ""), quiet: true) }
        } right: {
            if empty {
                Next(title: "Use the free address", busy: model.busy) { choose(own: false) }
            } else {
                Next(busy: model.busy || setup.looksAtHost, ready: setup.hostSays == "", action: next)
            }
        }
        .onChange(of: setup.host) { model.lookAtAddress() }
    }

    private var wrong: Bool { !(model.setup.hostSays ?? "").isEmpty }

    private func next() { if model.setup.hostSays == "", !model.busy { model.takeAddressOfScreen() } }

    private func choose(own: Bool) {
        model.setup.own = own
        model.lookAtAddress()
    }

    /// The line below the address. It always has its place, so nothing jumps.
    private var verdict: some View {
        HStack(spacing: 8) {
            switch model.setup.hostSays {
            case nil where model.setup.looksAtHost:
                Spinner(size: 14, line: 2)
                Text("Checking…").foregroundStyle(Color.soft)
            case "" where !model.setup.unchecked.contains(model.setup.host):
                Text("✓ Available").foregroundStyle(Color.green1)
            case let text? where !text.isEmpty:
                // What exactly uses it stands in brackets, for the Terminal.
                Text(FailedScreen.says(text.components(separatedBy: " (It is").first ?? text)).foregroundStyle(Color(hex: 0x97281E)).fixedSize(horizontal: false, vertical: true)
            default:
                EmptyView()
            }
        }
        .font(.small).frame(minHeight: 20, alignment: .leading)
    }
}

/// The address belongs to an earlier bear-bridge, perhaps on another Mac.
struct TakeAddress: View {
    var model: Model

    var body: some View {
        Board(title: "Use this address again?", lead: "It belongs to an earlier Bear Bridge. If another Mac still runs it, stop it there first.", trees: 292) {
            Rows(rows: [Row(id: "host", mark: .unknown, title: model.setup.host)])
        } left: {
            Button("Pick another") {
                model.setup.wants = .address
                model.busy = true
                model.answer("no")
            }
            .buttonStyle(Push())
        } right: {
            Next(title: "Use it here", busy: model.busy) {
                model.setup.wants = .who
                model.busy = true
                model.answer("yes")
            }
        }
    }
}

struct WhoScreen: View {
    @Bindable var model: Model

    var body: some View {
        Board(title: "Who may sign in?", trees: 194) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Your email").font(.bold)
                Field(title: "Your email", text: $model.setup.who, width: 420, wrong: !model.setup.whoError.isEmpty, submit: next)
                wrong(model.setup.whoError)
                Text("Ask again after").font(.bold).padding(.top, 16)
                HStack(spacing: 10) {
                    Field(title: "Days", text: $model.setup.days, width: 84, wrong: !model.setup.daysError.isEmpty, submit: next)
                    Text("days")
                }
                wrong(model.setup.daysError)
            }
        } left: {
            Back { model.backToAddress() }
        } right: {
            Next(title: "Set up now", busy: model.busy, ready: !model.setup.who.isEmpty && !model.setup.days.isEmpty, action: next)
        }
    }

    private func next() { if !model.busy { model.setUpNow() } }

    @ViewBuilder private func wrong(_ text: String) -> some View {
        if !text.isEmpty { Text(text + ".").font(.small).foregroundStyle(Color(hex: 0x97281E)) }
    }
}

struct ProgressScreen: View {
    var model: Model

    var body: some View {
        let rows = model.progressRows
        let bad = rows.contains { $0.mark == .bad }
        Board(title: bad ? "One step failed" : model.setup.finished ? "Everything is set up" : "Setting things up", art: bad ? .broken : .building) {
            Rows(rows: rows, tight: bad)
        } left: {
            if bad {
                Back { model.backFromSetupFailure() }
                Help(model: model, problem: model.problem ?? Problem(place: "Setup", step: rows.first { $0.mark == .bad }?.title ?? "", error: rows.first { $0.mark == .bad }?.detail ?? ""))
            }
        } right: {
            if bad {
                Next(title: "Try again") { model.trySetupAgain() }
            } else {
                Next(busy: !model.setup.finished) { model.stop(); model.page = .done }
            }
        }
    }
}

struct DoneScreen: View {
    @Bindable var model: Model

    var body: some View {
        Board(title: "Ready", mayClose: true, art: .waving) {
            VStack(alignment: .leading, spacing: 18) {
                CopyBox(text: model.address, small: true)
                AgentPicks(model: model)
                ForEach(model.setup.notes, id: \.self) { Text($0).note() }
            }
        } left: {
            Button("Later") { model.show(.status) }.buttonStyle(Push()).keyboardShortcut(.cancelAction)
            if !model.setup.notes.isEmpty {
                Help(model: model, problem: Problem(place: "Setup", step: "Ready, with a note", error: model.setup.notes.joined(separator: " ")))
            }
        } right: {
            Next(title: AgentPicks.title(model.agent)) { AgentPicks.go(model, from: .done) }
        }
    }
}

struct FailedScreen: View {
    var model: Model

    var body: some View {
        Board(title: model.problemTitle, art: .broken) {
            Text(Self.says(model.problem?.error ?? "")).foregroundStyle(Color.soft).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
        } left: {
            if let back = model.backFromProblem { Back(action: back) }
            if let problem = model.problem { Help(model: model, problem: problem) }
        } right: {
            Button("Close") { model.start() }.buttonStyle(Push()).keyboardShortcut(model.backFromProblem == nil ? .cancelAction : nil)
            Next(title: "Try again") { model.tryAgain() }
        }
    }

    static func says(_ error: String) -> String {
        let text = error.prefix(1).uppercased() + error.dropFirst()
        return text.hasSuffix(".") ? text : text + "."
    }
}
