import AppKit

/// What comes after the setup: status, bots and removing it.
extension Model {
    func show(_ tab: Tab) {
        stop()
        problem = nil
        botAsked = ""
        page = .tab(tab)
        switch tab {
        case .status: checkStatus()
        case .bots: listBots()
        default: break
        }
    }

    // MARK: Status

    func checkStatus() {
        statusRuns = true
        var fresh: [String: Event] = [:]
        run(["doctor"]) { event in
            guard event.kind == "check", event["state"] != "running" else { return }
            // Several checks can have the same id, and the worst one counts.
            if let before = fresh[event.id], before["state"] != "done" { return }
            fresh[event.id] = event
        } onEnd: { _ in
            self.status = fresh
            self.statusRuns = false
            self.statusChecked = Date()
        }
        Task { if let newest = await Release.newest(), Release.newer(newest.version, than: Self.version) { self.release = newest } }
    }

    var statusRows: [Row] {
        var rows: [Row] = []
        if let release {
            rows.append(Row(id: "release", mark: .update, title: "Version \(release.version) is ready", button: "Update", main: true) { Opener.open(release.page) })
        }
        rows += [bearRow, macRow]
        rows.append(part("line", "Private line") { _ in
            Row(id: "line", mark: .bad, title: "The private line is down", detail: "Check the internet connection.", button: "Restart", action: self.restart)
        })
        rows.append(part("login", "Login") { event in
            event.id == "update"
                ? Row(id: "login", mark: .bad, title: Self.loginUpdate, button: "Log in with Cloudflare", cloudflare: true) { self.startSetup(automatic: true) }
                : self.repair("login", "The login does not answer")
        })
        rows.append(part("backups", "Note backups") { event in
            event.id == "history"
                ? Row(id: "backups", mark: .bad, title: "Note backups do not work", detail: "Notes are not changed until they do. Is the disk full?", button: "Restart", action: self.restart)
                : Row(id: "backups", mark: .bad, title: "Old backups are not copied yet", detail: "Install git with xcode-select --install in Terminal.", button: "Restart", action: self.restart)
        })
        return rows
    }

    private var bearRow: Row {
        part("bear", "Bear is running") { event in
            switch event.id {
            case "bear_installed": return Row(id: "bear", mark: .bad, title: "Bear is missing", button: "Open App Store", action: Opener.appStore)
            case "bear_running": return Row(id: "bear", mark: .bad, title: "Bear is closed", button: "Start Bear", main: true, action: self.startBear)
            case "bear_lock": return Row(id: "bear", mark: .bad, title: "Bear’s app lock is on", detail: "Switch it off in Bear: Settings, General.", button: "Open Bear", action: Opener.bear)
            case "bear_readable": return Row(id: "bear", mark: .bad, title: "Bear cannot be read", detail: "Is its app lock on, or is it too old?", button: "Open Bear", action: Opener.bear)
            case "bear_pro": return Row(id: "bear", mark: .bad, title: "No Bear Pro", detail: "Without it, notes do not sync.", button: "Open Bear", action: Opener.bear)
            case "icloud": return Row(id: "bear", mark: .bad, title: "iCloud sync is off", detail: "In Bear: Settings, Sync.", button: "Open Bear", action: Opener.bear)
            default:
                if event["state"] == "warning" { return Row(id: "bear", mark: .good, title: "Bear is running", detail: "The note “Agent guide” is long. Some agents read only its start.") }
                return Row(id: "bear", mark: .bad, title: "The note “Agent guide” is gone", detail: "Restore it in Bear, or let the app make a new one.", button: "Make a new one") { self.startSetup(automatic: true) }
            }
        }
    }

    private var macRow: Row {
        part("mac", "This Mac answers") { event in
            switch event.id {
            case "awake": return Row(id: "mac", mark: .bad, title: "This Mac may sleep", detail: "Switch on “Prevent automatic sleeping”.", button: "Keep it awake", action: Opener.energy)
            case "local" where event["do"] == "restart": return Row(id: "mac", mark: .bad, title: "This Mac does not answer", button: "Restart", main: true, action: self.restart)
            default: return self.repair("mac", "This Mac does not answer")
            }
        }
    }

    private func repair(_ id: String, _ title: String) -> Row {
        Row(id: id, mark: .bad, title: title, detail: "Setting it up again repairs it.", button: "Log in with Cloudflare", cloudflare: true) { self.startSetup(automatic: true) }
    }

    /// The checks of each row, the most important one first.
    private static let partChecks = [
        "bear": ["bear_installed", "bear_running", "bear_lock", "bear_readable", "bear_pro", "icloud", "guide"],
        "mac": ["settings", "secrets", "job_bear", "job_server", "job_tunnel", "local", "awake"],
        "line": ["line"],
        "login": ["login", "keys", "update"],
        "backups": ["history", "old_history"],
    ]

    /// One row for several checks. The first one that is not fine decides.
    private func part(_ id: String, _ title: String, bad: (Event) -> Row) -> Row {
        let known = Self.partChecks[id, default: []].compactMap { status[$0] }
        if let event = known.first(where: { ["failed", "warning"].contains($0["state"]) }) { return bad(event) }
        // After a problem with the settings, doctor looks at nothing else.
        if known.isEmpty { return Row(id: id, mark: status.isEmpty && statusRuns ? .run : .wait, title: title) }
        return Row(id: id, mark: .good, title: title)
    }

    private static let loginUpdate = "Login needs an update"

    /// An update that waits is not broken: until then, everything works as before.
    var nothingBroken: Bool { !statusRows.contains { $0.mark == .bad && $0.title != Self.loginUpdate } }

    var statusTitle: String {
        if status.isEmpty { return "Checking…" }
        let bad = statusRows.filter { $0.mark == .bad }
        if bad.isEmpty { return "Everything works" }
        if bad.count == 1, bad[0].title == Self.loginUpdate { return "One update needed" }
        return Self.title(problems: bad.count)
    }

    var statusProblem: Problem? {
        guard let row = statusRows.first(where: { $0.mark == .bad }),
              let event = Self.partChecks[row.id, default: []].compactMap({ status[$0] }).first(where: { ["failed", "warning"].contains($0["state"]) }) else { return nil }
        return Problem(place: "Status", step: "\(row.title) (\(event.id))", error: event["error"].isEmpty ? event["text"] : event["error"])
    }

    func startBear() { repairWith(["keep-bear"]) }
    func restart() { repairWith(["restart"]) }

    private func repairWith(_ command: [String]) {
        statusRuns = true
        run(command) { _ in
            // What was started needs a moment.
            self.poll = Task {
                try? await Task.sleep(for: .seconds(2))
                if !Task.isCancelled { self.checkStatus() }
            }
        }
    }

    // MARK: Bots

    func listBots() {
        run(["token", "list"]) { outcome in
            guard case .done(let result) = outcome else { return self.bots = [] }
            self.bots = result.list("bots").map(Event.init).map {
                Bot(name: $0["name"], until: Self.month($0["expires"]), endsSoon: $0.flag("ends_soon"))
            }
            self.secrets.formUnion(self.bots?.map(\.name) ?? [])
        }
    }

    static func month(_ date: String) -> String {
        let day = ISO8601DateFormatter()
        day.formatOptions = [.withInternetDateTime]
        guard let d = day.date(from: date) ?? ISO8601DateFormatter.withFractions.date(from: date) else { return "" }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US")
        f.dateFormat = "MMMM yyyy"
        return f.string(from: d)
    }

    func askForBot(from: Page) {
        pageBefore = from
        botName = bots?.contains { $0.name == "my-bot" } == true ? "" : "my-bot"
        botError = ""
        page = .bot
    }

    func addBot() {
        botError = ""
        busy = true
        // "Home robot" is a fine name too.
        botName = botName.trimmingCharacters(in: .whitespaces).lowercased().replacingOccurrences(of: " ", with: "-")
        var asked = false
        leaveBrowser = { self.stop(); self.page = .bot }
        run(["token", "add"]) { event in
            if self.signIn(event) { return self.busy = false }
            guard event.kind == "question" else { return }
            if event.id == "bot", !asked {
                asked = true
                self.command?.send(["id": "bot", "answer": self.botName])
            } else if event.id == "bot" {
                self.botError = event["error"].hasPrefix("There is") ? "There is a bot with this name already." : event["error"] + "."
                self.busy = false
                self.stop()
            }
        } onEnd: { outcome in
            self.busy = false
            switch outcome {
            case .done(let result):
                self.secrets.formUnion([result["client_id"], result["client_secret"], result["name"]])
                self.know(address: result["address"])
                self.botSecret = result
                self.page = .secret
            case .failed(let code, let text):
                self.fail("The bot was not added", Problem(place: "Bots", step: "Add bot", error: text, code: code), back: { self.page = .bot }) { self.page = .bot; self.addBot() }
            }
        }
    }

    func forgetSecret() {
        botSecret = nil
        show(.bots)
    }

    func removeBot(_ name: String) {
        leaveBrowser = { self.show(.bots) }
        run(["token", "remove", name]) { event in
            _ = self.signIn(event)
        } onEnd: { outcome in
            if case .failed(let code, let text) = outcome {
                return self.fail("The bot was not removed", Problem(place: "Bots", step: "Remove bot", error: text, code: code), back: { self.show(.bots) }) { self.removeBot(name) }
            }
            self.bots?.removeAll { $0.name == name }
            self.show(.bots)
        }
    }

    // MARK: Remove

    func removeAll() {
        removal = [:]
        leaveBrowser = { self.show(.remove) }
        run(["remove"]) { event in
            if self.signIn(event) { return }
            if event.kind == "question", event.id == "remove" { self.command?.send(["id": "remove", "answer": "everything"]) }
            if event.kind == "check" {
                self.removal[event.id] = event
                if event.id == "jobs" { self.page = .removing }
            }
        } onEnd: { outcome in
            if case .failed(let code, let text) = outcome {
                return self.fail("Not everything is removed", Problem(place: "Remove", step: "Remove", error: text, code: code), back: { self.show(.remove) }) { self.removeAll() }
            }
            self.page = .removed
        }
    }

    var removalRows: [Row] {
        [("jobs", "Stop on this Mac"), ("cloudflare", "Address, login and bots"), ("files", "Settings")].map { id, title in
            let marks: [String: Mark] = ["running": .run, "done": .good, "failed": .bad]
            return Row(id: id, mark: marks[removal[id]?["state"] ?? ""] ?? .wait, title: title)
        }
    }
}

extension ISO8601DateFormatter {
    static var withFractions: ISO8601DateFormatter {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }
}
