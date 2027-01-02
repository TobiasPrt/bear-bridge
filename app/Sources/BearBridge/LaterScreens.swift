import SwiftUI

/// What to connect first.
struct AgentPicks: View {
    @Bindable var model: Model

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Connect first").font(.system(size: 15, weight: .semibold))
            Grid(horizontalSpacing: 12, verticalSpacing: 12) {
                GridRow { pick(.claude); pick(.claudeCode) }
                GridRow { pick(.grok); pick(.bot) }
                GridRow { pick(.other).gridCellColumns(2) }
            }
        }
    }

    private func pick(_ agent: Agent) -> some View {
        Pick(title: agent.rawValue, on: model.agent == agent) { model.agent = agent }
    }

    static func title(_ agent: Agent) -> String {
        switch agent {
        case .claude, .claudeCode, .grok: "Connect \(agent.rawValue)"
        case .bot: "Add bot"
        case .other: "Show the list"
        }
    }

    @MainActor static func go(_ model: Model, from: Page) {
        switch model.agent {
        case .bot: model.askForBot(from: from)
        case .other: model.pageBefore = from; model.page = .others
        default: model.pageBefore = from; model.page = .guide(model.agent)
        }
    }
}

struct GuideScreen: View {
    var model: Model
    var agent: Agent

    var body: some View {
        Board(title: "Connect \(agent.rawValue)", trees: 97) {
            VStack(spacing: 14) {
                CopyBox(text: agent == .claudeCode ? "claude mcp add --transport http bear \(model.address)" : model.address)
                Rows(rows: steps.enumerated().map { Row(id: $1, mark: .number($0 + 1), title: $1) })
            }
        } left: {
            Back { model.page = model.pageBefore }
            Help(model: model, problem: Problem(place: "Connect", step: agent.rawValue, error: ""), quiet: true)
        } right: {
            Button("Done") { model.show(.status) }.buttonStyle(Push())
            Next(title: open.0, action: open.1)
        }
    }

    private var steps: [String] {
        switch agent {
        case .claudeCode: ["Paste into Terminal", "Type /mcp", "Pick bear, sign in"]
        case .grok: ["Add a Custom connector", "Sign in, click Allow"]
        default: ["Open Connectors", "Add the address", "Enter email and code", "Click Allow"]
        }
    }

    private var open: (String, () -> Void) {
        switch agent {
        case .claudeCode: ("Open Terminal", { Opener.terminal() })
        case .grok: ("Open Grok", { Opener.open("https://grok.com/connectors") })
        default: ("Open Claude", { Opener.open("https://claude.ai/settings/connectors") })
        }
    }
}

/// The other assistants of the README. Their makers say where the address goes.
struct OthersScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Connect another assistant", lead: "Add the address as a custom connector or MCP server, then sign in.") {
            VStack(spacing: 14) {
                CopyBox(text: model.address)
                ScrollView {
                    VStack(spacing: 0) {
                        ForEach(Array(Assistant.others.enumerated()), id: \.element) { i, one in
                            if i > 0 { Rectangle().fill(Color(hex: 0xEDEAE8)).frame(height: 1) }
                            row(one)
                        }
                    }
                }
                .framed()
                .padding(.bottom, 20)
            }
        } left: {
            Back { model.page = model.pageBefore }
        } right: {
            Button("Is one missing?") { Opener.open("https://github.com/TobiasPrt/bear-bridge/issues/new/choose") }.buttonStyle(Link1())
            Next(title: "Done") { model.show(.status) }
        }
    }

    private func row(_ one: Assistant) -> some View {
        HStack(spacing: 12) {
            Text(one.name).font(.bold)
            Text(one.cannot == true ? "Cannot connect yet" : one.tested ? "Tested" : "Not tested yet").font(.system(size: 13, weight: .medium))
                .foregroundStyle(one.tested ? Color.green1 : Color(hex: 0x6B4700))
                .padding(.horizontal, 9).padding(.vertical, 2)
                .background(one.tested ? Color(hex: 0xD2E6DD) : Color(hex: 0xFBE7B8), in: .capsule)
            Spacer()
            if let first = one.first { Button("First this") { Opener.open(first) }.buttonStyle(Push()).accessibilityLabel("First this, for \(one.name)") }
            Button("Guide") { Opener.open(one.guide) }.buttonStyle(Push()).accessibilityLabel("Guide for \(one.name)")
        }
        .padding(.horizontal, 16).frame(height: 52)
    }
}

struct BotScreen: View {
    @Bindable var model: Model

    var body: some View {
        Board(title: "Add bot", trees: 194) {
            VStack(alignment: .leading, spacing: 6) {
                Text("Name").font(.bold)
                Field(title: "Name", text: $model.botName, width: 340, wrong: !model.botError.isEmpty, submit: add)
                if !model.botError.isEmpty { Text(model.botError).font(.small).foregroundStyle(Color(hex: 0x97281E)) }
                Text("It can use every note that is not hidden.").note().padding(.top, 10)
            }
        } left: {
            Back { model.stop(); model.busy = false; if model.pageBefore == .tab(.bots) { model.show(.bots) } else { model.page = model.pageBefore } }
        } right: {
            Button(action: add) { CloudflareLabel(text: "Log in with Cloudflare") }.buttonStyle(Push(busy: model.busy)).disabled(model.busy || model.botName.isEmpty).keyboardShortcut(.defaultAction)
        }
    }

    private func add() { if !model.busy, !model.botName.isEmpty { model.addBot() } }
}

struct SecretScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Copy this into your bot", lead: "Shown only once. Works for one year.", trees: 97) {
            VStack(spacing: 0) {
                row("Address", model.botSecret?["address"] ?? "")
                Rectangle().fill(Color(hex: 0xEDEAE8)).frame(height: 1)
                row("Name: CF-Access-Client-Id", model.botSecret?["client_id"] ?? "", secret: true)
                Rectangle().fill(Color(hex: 0xEDEAE8)).frame(height: 1)
                row("Password: CF-Access-Client-Secret", model.botSecret?["client_secret"] ?? "", secret: true)
            }
            .framed()
        } left: {
        } right: {
            Next(title: "Done") { model.forgetSecret() }
        }
    }

    private func row(_ title: String, _ value: String, secret: Bool = false) -> some View {
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.bold)
                Text(value).font(.system(size: 14, design: .monospaced)).foregroundStyle(Color.soft).lineLimit(2).textSelection(.enabled)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            CopyButton(text: value, secret: secret, of: title)
        }
        .padding(.horizontal, 16).padding(.vertical, 11)
    }
}

struct StatusScreen: View {
    var model: Model

    var body: some View {
        let problem = model.statusProblem
        let rows = model.statusRows
        // The bear stands beside the list as long as the list leaves room.
        let bad = rows.filter { $0.mark == .bad }.count
        let bear = problem != nil && !rows.contains { $0.cloudflare } && bad < 3 && model.release == nil
        let full = bad + (model.release == nil ? 0 : 1) > 1 // no room for trees either
        Board(title: model.statusTitle, mayClose: model.nothingBroken, art: bear ? .broken : nil, trees: bear || full ? nil : 97, tabs: true) {
            Rows(rows: rows, tight: true)
        } left: {
            Button("Check again") { model.checkStatus() }.buttonStyle(Push(busy: model.statusRuns)).disabled(model.statusRuns)
            if let problem { Help(model: model, problem: problem) }
        } right: {
            Button("Connect an agent") { model.show(.connect) }.buttonStyle(Push())
        }
    }
}

struct ConnectScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Connect an agent", art: .waving, tabs: true) {
            VStack(alignment: .leading, spacing: 18) {
                CopyBox(text: model.address, small: true)
                AgentPicks(model: model)
            }
        } left: {
        } right: {
            Next(title: AgentPicks.title(model.agent)) { AgentPicks.go(model, from: .tab(.connect)) }
        }
    }
}

struct BotsScreen: View {
    var model: Model

    var body: some View {
        let bots = model.bots
        let none = bots?.isEmpty == true
        Board(title: none ? "No bots yet" : "Bots", lead: none ? "Claude and Grok are not bots." : "", trees: none ? 292 : (bots?.count ?? 0) > 3 ? 97 : 194, tabs: true) {
            if let bots, !bots.isEmpty {
                ScrollView {
                    VStack(spacing: 0) {
                        ForEach(Array(bots.enumerated()), id: \.element.id) { i, bot in
                            if i > 0 { Rectangle().fill(Color(hex: 0xEDEAE8)).frame(height: 1) }
                            row(bot)
                        }
                    }
                    .framed()
                }
                .scrollBounceBehavior(.basedOnSize)
            } else if bots == nil {
                Spinner(size: 24)
            }
        } left: {
        } right: {
            Button("Add bot") { model.askForBot(from: .tab(.bots)) }.buttonStyle(Push(kind: model.botAsked.isEmpty ? .main : .plain))
        }
    }

    @ViewBuilder private func row(_ bot: Bot) -> some View {
        if model.botAsked == bot.name {
            VStack(alignment: .leading, spacing: 12) {
                Text("Remove \(bot.name)?").font(.bold)
                HStack(spacing: 10) {
                    Button("Remove") { model.removeBot(bot.name) }.buttonStyle(Push(kind: .danger))
                    Button("Keep it") { model.botAsked = "" }.buttonStyle(Push()).keyboardShortcut(.cancelAction)
                }
            }
            .padding(16).frame(maxWidth: .infinity, alignment: .leading)
        } else {
            HStack(spacing: 14) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(bot.name).font(.bold)
                    Text(bot.endsSoon ? "Ends soon" : "Until \(bot.until)").font(.small).foregroundStyle(Color.soft)
                }
                Spacer()
                if bot.endsSoon { Circle().fill(Color(hex: 0xF0B93A)).frame(width: 24, height: 24).overlay(Text("!").font(.system(size: 14, weight: .bold)).foregroundStyle(Color(hex: 0x3B2800))) }
                if model.botAsked.isEmpty {
                    Button("Remove") { model.botAsked = bot.name }.buttonStyle(Push()).accessibilityLabel("Remove \(bot.name)")
                }
            }
            .padding(.horizontal, 16).padding(.vertical, 10)
        }
    }
}

struct RemoveScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Remove Bear Bridge", trees: 194, tabs: true) {
            HStack(alignment: .top, spacing: 28) {
                list("Deleted", "xmark", Color(hex: 0x736D6A), ["Your address", "Access for all agents", "Settings on this Mac", "Note backups"])
                list("Stays", "checkmark", Color(hex: 0x2C7A51), ["All your notes", "Your Cloudflare account"])
            }
        } left: {
        } right: {
            Button("Remove…") { model.page = .removeSure }.buttonStyle(Push(kind: .danger))
        }
    }

    private func list(_ title: String, _ sign: String, _ color: Color, _ items: [String]) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(.system(size: 15, weight: .semibold))
            ForEach(items, id: \.self) { item in
                HStack(spacing: 10) {
                    Image(systemName: sign).font(.system(size: 12, weight: .bold)).foregroundStyle(color).frame(width: 16).accessibilityHidden(true)
                    Text(item)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct RemoveSure: View {
    var model: Model

    var body: some View {
        Board(title: "Remove everything?", lead: "This cannot be undone.", trees: 292, tabs: true) {
        } left: {
            Button("Keep it") { model.show(.status) }.buttonStyle(Push()).keyboardShortcut(.cancelAction)
        } right: {
            Button("Remove") { model.removeAll() }.buttonStyle(Push(kind: .danger))
        }
    }
}

struct Removing: View {
    var model: Model
    var body: some View {
        Board(title: "Removing…", art: .building, tabs: true) { Rows(rows: model.removalRows) } left: {} right: {}
    }
}

struct Removed: View {
    var body: some View {
        Board(title: "All removed", art: .waving, tabs: true) {
            Rows(rows: [
                Row(id: "agents", mark: .number(1), title: "Remove Bear in Claude and Grok"),
                Row(id: "bin", mark: .number(2), title: "Move app to the Bin"),
                Row(id: "card", mark: .number(3), title: "Remove your Cloudflare card"),
            ])
        } left: {
        } right: {
            Next(title: "Quit") { NSApp.terminate(nil) }
        }
    }
}

/// There is a setup that the app has not made, usually with Homebrew.
struct TakeOverScreen: View {
    var model: Model

    var body: some View {
        Board(title: "Bear Bridge runs here already", lead: model.ownedBy == "homebrew" ? "It was installed with Homebrew." : "It was not installed with this app.", trees: 194) {
            Rows(rows: [
                Row(id: "keep", mark: .good, title: "Address, bots and backups stay"),
                Row(id: "app", mark: .good, title: "From now on it runs from this app", detail: model.ownedBy == "homebrew" ? "Then remove the old one: brew uninstall bear-bridge" : ""),
            ])
        } left: {
            Button("Leave it alone") { NSApp.terminate(nil) }.buttonStyle(Push()).keyboardShortcut(.cancelAction)
        } right: {
            Next(title: "Use this app") { model.takeOver() }
        }
    }
}

struct NewerVersion: View {
    var body: some View {
        Board(title: "This app is too old", lead: "A newer Bear Bridge runs on this Mac already. Open that one.", trees: 292) {
        } left: {
            Button("Download") { Opener.open("https://github.com/TobiasPrt/bear-bridge/releases/latest") }.buttonStyle(Push())
        } right: {
            Next(title: "Quit") { NSApp.terminate(nil) }
        }
    }
}
