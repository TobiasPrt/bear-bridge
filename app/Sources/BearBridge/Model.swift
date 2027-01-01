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

    // Bear
    var checks: [String: Event] = [:]
    var checking = false
    var mayAsk = false // macOS may show its question now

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

    func fail(_ title: String, _ problem: Problem, again: @escaping @MainActor () -> Void) {
        problemTitle = title
        self.problem = problem
        tryAgain = again
        page = .failed
    }

    func report() {
        guard let problem else { return }
        Opener.open(problem.address(version: Self.version, secrets: Array(secrets)))
    }

    // MARK: Is this Mac ready?

    /// Bear's settings are read only after the person has read what the Mac will
    /// say about it, and has clicked. To take this out of the app: remove this
    /// part, what uses it in CheckScreen, and NSAppDataUsageDescription.
    private static let looksKey = "looksIntoBear" + (ProcessInfo.processInfo.environment["BEAR_BRIDGE_TEST"] ?? "")

    var looksIntoBear = UserDefaults.standard.bool(forKey: Model.looksKey) {
        didSet { UserDefaults.standard.set(looksIntoBear, forKey: Self.looksKey) }
    }

    var looks: [String] { looksIntoBear ? ["--bear-settings"] : [] }

    func checkMac() {
        page = .check
        checking = true
        mayAsk = false
        checks = [:]
        poll?.cancel()
        run(looks + ["check"]) { event in
            if event.kind == "check" { self.checks[event.id] = event }
        } onEnd: { _ in
            self.checking = false
            self.mayAsk = false
        }
        poll = Task {
            try? await Task.sleep(for: .seconds(1.5))
            if !Task.isCancelled, Self.macAsks, self.checks["bear_lock"]?["state"] == "running" { self.mayAsk = true }
        }
    }

    /// The five things, in the order of the screen.
    var macRows: [Row] {
        let installed = row("installed", "bear_installed", good: "Bear is installed", bad: "Bear is missing", unknown: "Is Bear installed?", button: "Open App Store", action: Opener.appStore)
        var locked = row("locked", "bear_lock", good: "Bear is not locked", bad: "Bear is locked", unknown: "Is Bear locked?", button: "Open Bear settings", action: Opener.bear)
        if state("bear_lock") != "failed", state("bear_readable") == "failed" {
            locked = row("locked", "bear_readable", good: "", bad: "Bear cannot be read", unknown: "", button: "Open Bear", action: Opener.bear)
            locked.detail = "Open Bear, then update it if it is older than 3.0.8."
        } else if state("bear_lock") == "done", state("bear_readable") != "done" {
            locked.mark = checking ? .run : .wait
        }
        var awake = row("awake", "awake", good: "This Mac stays awake", bad: "This Mac may sleep", unknown: "Does this Mac stay awake?", button: "Keep it awake", action: Opener.energy)
        if awake.mark == .bad { awake.detail = "Switch on “Prevent automatic sleeping”." }
        return [
            installed, locked, awake,
            row("pro", "bear_pro", good: "Bear Pro is active", bad: "No Bear Pro", unknown: "Is Bear Pro active?", button: "Get Bear Pro", action: Opener.bear),
            row("sync", "icloud", good: "iCloud sync is on", bad: "iCloud sync is off", unknown: "Is iCloud sync on?", button: "Open Bear settings", action: Opener.bear),
        ]
    }

    private func state(_ id: String) -> String { checks[id]?["state"] ?? "" }

    /// The app could look, but has not been asked to.
    var mayLook: Bool { !checking && checks.values.contains { $0["reason"] == "not_asked" } }

    private func row(_ id: String, _ check: String, good: String, bad: String, unknown: String, button: String, action: @escaping @MainActor () -> Void) -> Row {
        let hints = [
            "bear_lock": "In Bear: Settings, General, “Lock at launch and when inactive”.",
            "bear_pro": "In Bear: the menu Bear, “Purchase Bear Pro”.",
            "icloud": "In Bear: Settings, Sync.",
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

    /// macOS did not let the app look.
    var refused: Bool { checks.values.contains { $0["reason"] == "refused" } }

    /// A Mac that may sleep works, and nobody is kept out because of something
    /// that the app cannot find out.
    var macReady: Bool {
        !checking && state("bear_readable") == "done" && macRows.allSatisfy { $0.mark != .bad || $0.id == "awake" }
    }

    static func title(problems: Int) -> String { problems == 1 ? "One thing to fix" : "\(problems) things to fix" }

    /// Up to macOS 26 the Mac asks whether the app may look into Bear. From 27 on
    /// it refuses, sends a notification, and has a switch in System Settings.
    static let macAsks = ProcessInfo.processInfo.operatingSystemVersion.majorVersion < 27

    /// The owner comes back from Bear or System Settings. Where the Mac asks, a
    /// question that was just answered with no must not come again.
    func cameBack() {
        switch page {
        case .check where !checking && !(refused && Self.macAsks) && macRows.contains { $0.mark != .good }:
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
