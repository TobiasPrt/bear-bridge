import AppKit
import Observation

/// What a row shows on its left side.
enum Mark: Equatable {
    case wait, run, good, bad, unknown, update
    case number(Int)
}

/// One row of a list, and what its button does.
struct Row: Identifiable {
    var id: String
    var mark: Mark
    var title: String
    var detail = ""
    var button = ""
    var main = false // the red button
    var cloudflare = false // with the logo of Cloudflare
    var action: @MainActor () -> Void = {}
}

enum Tab: String, CaseIterable { case status = "Status", connect = "Connect", bots = "Bots", remove = "Remove" }

/// The screens. Those of the setup come first, in their order.
enum Page: Equatable {
    case starting
    case welcome, check
    case account, signUp, browser, notConnected
    case signedIn, accounts
    case login, loginWait, loginOn
    case address, takeAddress, who
    case progress, done
    case guide(Agent), others
    case bot, secret
    case tab(Tab)
    case removeSure, removing, removed
    case takeOver, changing, newerVersion
    case failed
}

/// What can be connected from the first list.
enum Agent: String, CaseIterable {
    case claude = "Claude", claudeCode = "Claude Code", grok = "Grok", bot = "A bot", other = "Another assistant"
}

struct Bot: Identifiable, Equatable {
    var id: String { name }
    var name: String
    var until: String
    var endsSoon: Bool
}

/// Everything that the screens show. It runs the commands of bear-bridge and
/// turns their events into screens. The setup is in Setup.swift, what comes
/// after it in Later.swift.
@MainActor
@Observable
final class Model {
    static let version = Bundle.main.object(forInfoDictionaryKey: "BearBridgeVersion") as? String ?? "dev"

    var page = Page.starting
    var address = ""
    var busy = false // the next screen is not ready yet
    var problem: Problem?
    var problemTitle = ""
    var tryAgain: @MainActor () -> Void = {}
    var backFromProblem: (@MainActor () -> Void)? // to the step before, when there is one

    // Bear
    var checks: [String: Event] = [:]
    var checking = false

    // Setup
    var setup = SetupState()

    // Later
    var status: [String: Event] = [:]
    var statusRuns = false
    var statusChecked: Date?
    var release: Release?
    var bots: [Bot]?
    var botAsked = "" // the bot that may be removed
    var botName = ""
    var botError = ""
    var botSecret: Event?
    var agent = Agent.claude
    var pageBefore = Page.tab(.connect)
    var removal: [String: Event] = [:]
    var ownedBy = "" // who installed what runs now

    // The browser
    var signInPage = ""
    @ObservationIgnored var leaveBrowser: @MainActor () -> Void = {}

    @ObservationIgnored var command: Command?
    @ObservationIgnored var poll: Task<Void, Never>?
    /// What must not be in a report.
    @ObservationIgnored var secrets: Set<String> = []

    /// Starts a command. There is only one at a time.
    func run(_ arguments: [String], onEvent: @escaping (Event) -> Void = { _ in }, onEnd: @escaping (Outcome) -> Void) {
        stop()
        command = Command(arguments, onEvent: onEvent, onEnd: onEnd)
    }

    func stop() {
        poll?.cancel()
        poll = nil
        command?.stop()
        command = nil
    }

    // MARK: Start

    /// Looks what is on this Mac already.
    func start() {
        page = .starting
        run(["jobs"]) { outcome in
            guard case .done(let found) = outcome else {
                if case .failed(let code, let text) = outcome { self.fail("Bear Bridge cannot start", Problem(place: "Start", step: "Look at this Mac", error: text, code: code)) { self.start() } }
                return
            }
            guard found.flag("installed") else {
                self.page = .welcome
                return
            }
            self.know(address: found["address"])
            self.ownedBy = found["by"]
            if found.flag("same") || found["by"].isEmpty {
                self.show(.status)
            } else if Release.newer(found["version"], than: Self.version) {
                self.page = .newerVersion
            } else if found["by"] == "app" {
                self.takeOver()
            } else {
                self.page = .takeOver
            }
        }
    }

    /// Lets the background jobs run the programs of this app.
    func takeOver() {
        page = .changing
        run(["take-over"]) { outcome in
            switch outcome {
            case .done:
                self.show(.status)
            case .failed(let code, let text):
                self.fail("The update did not work", Problem(place: "Update", step: "Background jobs", error: text, code: code)) { self.takeOver() }
                if self.ownedBy != "app" { self.backFromProblem = { self.page = .takeOver } }
            }
        }
    }

    func know(address: String) {
        self.address = address
        if let host = URL(string: address)?.host {
            secrets.insert(host)
            let parts = host.split(separator: ".").map(String.init)
            if parts.count > 2 { secrets.insert(parts.dropFirst().joined(separator: ".")) }
            if host.hasSuffix(".workers.dev"), parts.count > 3 { secrets.insert(parts[parts.count - 3]) }
        }
    }

    func fail(_ title: String, _ problem: Problem, back: (@MainActor () -> Void)? = nil, again: @escaping @MainActor () -> Void) {
        problemTitle = title
        self.problem = problem
        backFromProblem = back
        tryAgain = again
        page = .failed
    }

    func report(_ problem: Problem) {
        Opener.open(problem.address(version: Self.version, secrets: Array(secrets)))
    }

    func email(_ problem: Problem) {
        Opener.open(problem.mail(version: Self.version, secrets: Array(secrets)))
    }

    // MARK: Is this Mac ready?

    func checkMac() {
        page = .check
        checking = true
        checks = [:]
        run(["check"]) { event in
            if event.kind == "check" { self.checks[event.id] = event }
        } onEnd: { _ in
            self.checking = false
        }
    }

    /// The five things, in the order of the screen. macOS protects Bear's
    /// settings, so the person looks at the last two.
    var macRows: [Row] {
        let installed = row("installed", "bear_installed", good: "Bear is installed", bad: "Bear is missing", unknown: "Is Bear installed?", button: "Open App Store", action: Opener.appStore)
        var locked = row("locked", "bear_lock", good: "Bear’s app lock is off", bad: "Bear’s app lock is on", unknown: "Bear’s app lock must be off", button: "Open Bear settings", action: Opener.bear)
        if state("bear_lock") != "failed", state("bear_readable") == "failed" {
            locked = row("locked", "bear_readable", good: "", bad: "Bear cannot be read", unknown: "", button: "Open Bear", action: Opener.bear)
            locked.detail = "Switch its app lock off in Settings, or update Bear."
        } else if state("bear_lock") == "done", state("bear_readable") != "done" {
            locked.mark = checking ? .run : .wait
        }
        var awake = row("awake", "awake", good: "This Mac stays awake", bad: "This Mac may sleep", unknown: "Does this Mac stay awake?", button: "Keep it awake", action: Opener.energy)
        if awake.mark == .bad { awake.detail = "Switch on “Prevent automatic sleeping”." }
        return [
            installed, locked, awake,
            row("pro", "bear_pro", good: "Bear Pro is active", bad: "No Bear Pro", unknown: "Bear Pro must be active", button: "Get Bear Pro", action: Opener.bear),
            row("sync", "icloud", good: "iCloud sync is on", bad: "iCloud sync is off", unknown: "iCloud sync must be on", button: "Open Bear settings", action: Opener.bear),
        ]
    }

    private func state(_ id: String) -> String { checks[id]?["state"] ?? "" }

    private func row(_ id: String, _ check: String, good: String, bad: String, unknown: String, button: String, action: @escaping @MainActor () -> Void) -> Row {
        let hints = [
            "bear_lock": "Switch it off in Bear: Settings, General.",
            "bear_pro": "In Bear, open the menu Bear, then Bear Pro.",
            "icloud": "In Bear, open Settings, then Sync.",
        ]
        switch state(check) {
        case "done":
            return Row(id: id, mark: .good, title: good)
        case "failed", "warning":
            return Row(id: id, mark: .bad, title: bad, detail: hints[check] ?? "", button: button, action: action)
        case "unknown":
            let open = check == "awake" ? "Open settings" : "Open Bear"
            return Row(id: id, mark: .unknown, title: unknown, detail: hints[check] ?? "Please look yourself.", button: open, action: action)
        case "running":
            return Row(id: id, mark: .run, title: good)
        default:
            return Row(id: id, mark: checking ? .run : .wait, title: good)
        }
    }

    /// A Mac that may sleep works, and nobody is kept out because of something
    /// that the app cannot find out.
    var macReady: Bool {
        !checking && state("bear_readable") == "done" && macRows.allSatisfy { $0.mark != .bad || $0.id == "awake" }
    }

    static func title(problems: Int) -> String { problems == 1 ? "One thing to fix" : "\(problems) things to fix" }

    /// The owner comes back from Bear or System Settings.
    func cameBack() {
        switch page {
        case .check where !checking && macRows.contains { $0.mark != .good }:
            checkMac()
        case .tab(.status) where !statusRuns && Date().timeIntervalSince(statusChecked ?? .distantPast) > 20:
            checkStatus()
        default:
            break
        }
    }

    // MARK: Sign in to Cloudflare

    /// Handles what every command does that needs access to Cloudflare. It
    /// returns false for other events.
    func signIn(_ event: Event) -> Bool {
        switch (event.kind, event.id) {
        case ("question", "sign_in"):
            // The first time the person has just clicked on it. After that, the
            // screen says what happened and waits.
            if page != .notConnected { command?.send(["id": "sign_in", "answer": "browser"]) }
        case ("open", "sign_in"):
            signInPage = event["url"]
            page = .browser
            Opener.open(signInPage)
        case ("check", "sign_in"):
            if event["state"] == "failed" {
                problem = Problem(place: "Setup", step: "Sign in to Cloudflare", error: event["error"])
                page = .notConnected
            } else if event["state"] == "done" {
                Opener.comeBack()
            }
        default:
            return false
        }
        return true
    }

    func signInAgain() {
        page = .browser
        command?.send(["id": "sign_in", "answer": "browser"])
    }
}
