import Foundation

/// What the setup knows so far.
struct SetupState {
    enum Login { case unknown, off, on }

    var account = ""
    var email = "" // of the account
    var accounts: [(id: String, name: String)] = []
    var login = Login.unknown
    var turnedOn = false // just now, with the app
    var loginPage = ""
    var question: Event? // what the command waits for

    // The address
    var subdomain = "" // of the free addresses; empty when there is none yet
    var domains: [String] = []
    var own = false
    var word = "bear"
    var name = ""
    var domain = ""
    var wordIsTaken = false // so the word of a free address can be changed
    var verdict: [String: String] = [:] // what was said about an address; empty is fine
    var unchecked: Set<String> = [] // fine, but nobody could confirm it
    var nameNote = "" // why the name is another one now
    var takeText = ""

    // Who may sign in
    var who = ""
    var days = "30"
    var whoError = ""
    var daysError = ""

    var wants = Page.signedIn // where the person wants to go
    var returns = false // to the address, after a failure
    var back = false
    var askedAddress = false
    var answeredWho = ""
    var correctsWho = false
    /// Answers without a question to the person: after a failure, or to repair.
    var automatic = false
    var chosen: (address: String, who: String, days: String)?
    var checks: [String: Event] = [:]
    var notes: [String] = []
    var conflict = false
    var finished = false
    var noAnswer = false // everything is there, but the address does not answer
}

/// The setup, from the sign-in to the test.
extension Model {
    func startSetup(automatic: Bool = false, returns: Bool = false) {
        let before = setup
        setup = SetupState()
        setup.name = before.name // the same suggestion again
        setup.automatic = automatic
        if automatic || returns { setup.keep(before) }
        if returns {
            setup.returns = true
            setup.wants = .address
        }
        problem = nil
        page = .browser
        signInPage = ""
        leaveBrowser = {
            self.stop()
            if automatic { self.show(.status) } else { self.page = .account }
        }
        run(["setup"], onEvent: setupEvent, onEnd: setupEnd)
    }

    /// One step back after a failure. The command has ended, so it starts again
    /// and stops where the answers can be changed.
    func backFromSetupFailure() {
        if setup.askedAddress { return startSetup(returns: true) }
        stop()
        if setup.automatic { show(.status) } else { page = .account }
    }

    private func setupEvent(_ event: Event) {
        if signIn(event) { return }
        switch event.kind {
        case "question":
            ask(event)
        case "checked":
            setup.verdict[event["value"]] = event.flag("ok") ? "" : event["error"]
            if event.flag("unsure") { setup.unchecked.insert(event["value"]) } else { setup.unchecked.remove(event["value"]) }
            if event["error"].hasPrefix("Already used"), !setup.own, event["value"] == setup.host { setup.wordIsTaken = true }
        case "open":
            if event.id == "zero_trust" { setup.loginPage = event["url"] }
        case "step":
            if event.id == "install" {
                busy = false
                page = .progress
            }
        case "check":
            setup.checks[event.id] = event
            check(event)
        default:
            break
        }
        settle()
    }

    private func check(_ event: Event) {
        let state = event["state"]
        switch event.id {
        case "account" where state == "done":
            setup.account = event["account"]
            setup.email = event["email"]
            secrets.formUnion([setup.account, setup.email])
            if setup.returns { break } // on to the address
            if setup.automatic || page == .accounts { setup.wants = .login } else { page = .signedIn }
        case "zero_trust" where state == "done":
            let waited = page == .loginWait
            setup.turnedOn = setup.login == .off
            setup.login = .on
            if waited || page == .login {
                poll?.cancel()
                page = .loginOn
                Opener.comeBack()
            }
        case "policy", "bot", "history", "login_design":
            if state == "warning" { setup.notes.append(event["text"]) }
        default:
            break
        }
    }

    private func ask(_ event: Event) {
        setup.question = event
        switch event.id {
        case "bear_settings":
            answer("") // the screen before has shown it
        case "bear_installed", "bear_readable":
            checkMac() // something changed meanwhile
        case "account":
            setup.accounts = event.list("options").map { (Event($0)["value"], Event($0)["text"]) }
            page = .accounts
        case "zero_trust":
            setup.login = .off
            if setup.returns || setup.automatic && page == .browser { setup.wants = .login }
            setup.returns = false
        case "address":
            askAddress(event)
        case "take_over":
            setup.takeText = event["text"]
            if setup.automatic { return answer("yes") }
            setup.wants = .takeAddress
            page = .takeAddress
            busy = false
        case "email":
            if setup.automatic, event["error"].isEmpty { return answer(setup.chosen?.who ?? "") }
            setup.automatic = false
            if setup.back { return goBack() }
            if setup.correctsWho {
                setup.correctsWho = false
                return answer(setup.who)
            }
            if setup.who.isEmpty { setup.who = event["preset"] }
            setup.whoError = event["error"]
            busy = false
        case "session_days":
            if setup.automatic, event["error"].isEmpty { return answer(setup.chosen?.days ?? "") }
            setup.automatic = false
            if setup.back { return goBack() }
            setup.daysError = event["error"]
            if event["error"].isEmpty, busy { return answer(setup.days) }
            busy = false
            page = .who
        case "conflict":
            setup.conflict = true
        default:
            break
        }
    }

    private func askAddress(_ event: Event) {
        setup.back = false
        setup.subdomain = event["subdomain"]
        setup.domains = event.texts("domains")
        if setup.automatic, event["error"].isEmpty, setup.chosen != nil || !event["preset"].isEmpty {
            return answer(setup.chosen?.address ?? "")
        }
        setup.automatic = false
        if !setup.askedAddress, !event["preset"].isEmpty {
            // The address of an earlier run, or the first free one.
            let preset = event["preset"]
            let word = preset.prefix { $0 != "." }
            let rest = preset.dropFirst(word.count + 1)
            setup.word = String(word)
            setup.own = !preset.hasSuffix(".workers.dev")
            if setup.own { setup.domain = String(rest) }
        }
        setup.askedAddress = true
        setup.returns = false
        if setup.domain.isEmpty { setup.domain = setup.domains.first ?? "" }
        if setup.subdomain.isEmpty, setup.name.isEmpty { setup.name = event["suggestion"] }
        if !event["error"].isEmpty {
            let taken = event["taken"]
            if !taken.isEmpty, setup.name.trimmingCharacters(in: .whitespaces).lowercased() == taken {
                // The name was taken after all. Another one takes its place.
                setup.verdict[setup.host] = "That name is taken. Try another one"
                if !event["suggestion"].isEmpty {
                    setup.name = event["suggestion"]
                    setup.nameNote = event["error"] + "."
                }
            } else {
                setup.verdict[setup.host] = event["error"]
            }
            setup.wants = .address
        }
        busy = false
        lookAtAddress()
    }

    /// Shows the screen that the person wants, as soon as it can be shown.
    private func settle() {
        switch setup.wants {
        case .login:
            if setup.login == .unknown { return busy = page != .browser }
            busy = false
            setup.wants = .loginOn
            if setup.automatic, setup.login == .on { return setup.wants = .progress }
            page = setup.login == .on ? .loginOn : .login
        case .address where setup.question?.id == "address":
            busy = false
            setup.wants = .progress
            page = .address
        case .who where setup.question?.id == "email":
            busy = false
            setup.wants = .progress
            page = .who
        case .address, .who:
            busy = true
        default:
            break
        }
    }

    func go(_ to: Page) {
        setup.wants = to
        settle()
    }

    func answer(_ value: String) {
        guard let question = setup.question else { return }
        setup.question = nil
        command?.send(["id": question.id, "answer": value])
    }

    func chooseAccount(_ id: String) {
        answer(id)
        busy = true
    }

    // MARK: Turn on the login

    func openLogin() {
        page = .loginWait
        Opener.open(setup.loginPage)
        poll?.cancel()
        // The command looks again each time.
        poll = Task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(4))
                if !Task.isCancelled, self.setup.question?.id == "zero_trust" { self.answer("") }
            }
        }
    }

    // MARK: Address

    func lookAtAddress() {
        let host = setup.host
        poll?.cancel()
        guard !host.isEmpty, setup.verdict[host] == nil else { return }
        poll = Task {
            try? await Task.sleep(for: .milliseconds(400))
            if !Task.isCancelled, self.setup.question?.id == "address", self.setup.host == host {
                self.command?.send(["id": "address", "check": host])
            }
        }
    }

    func takeAddressOfScreen() {
        secrets.formUnion([setup.host, setup.name.trimmingCharacters(in: .whitespaces)]) // not for a report
        setup.nameNote = ""
        busy = true
        setup.wants = .who
        answer(setup.host)
    }

    func lookForDomains() {
        busy = true
        setup.question = nil
        command?.send(["id": "address", "again": true])
    }

    func backToAddress() {
        setup.back = true
        busy = true
        setup.wants = .address
        goBack()
    }

    private func goBack() {
        guard let question = setup.question else { return }
        setup.question = nil
        command?.send(["id": question.id, "back": true])
    }

    // MARK: Who may sign in

    func setUpNow() {
        setup.whoError = ""
        setup.daysError = ""
        secrets.insert(setup.who)
        setup.chosen = (setup.host, setup.who, setup.days)
        busy = true
        if setup.question?.id == "session_days" {
            // The days were wrong before. The email address may be another one now.
            guard setup.who != setup.answeredWho else { return answer(setup.days) }
            setup.correctsWho = true
            setup.answeredWho = setup.who
            return goBack()
        }
        setup.answeredWho = setup.who
        answer(setup.who)
    }

    // MARK: Set up

    /// The steps in the order in which they happen.
    var progressRows: [Row] {
        var rows: [Row] = []
        let parts: [(String, String, [String])] = [
            ("line", "Private line", ["line"]), ("login", "Login", ["login"]), ("guide", "“Agent guide” note", ["guide"]),
            ("start", "Starts with this Mac", ["start"]), ("door", "Front door", ["door"]), ("test", "Test", ["local", "line_test", "public", "way"]),
        ]
        for (id, title, checks) in parts {
            let states = checks.map { setup.checks[$0]?["state"] ?? "" }
            var row = Row(id: id, mark: .wait, title: title)
            if let last = checks.last(where: { ["failed", "warning"].contains(setup.checks[$0]?["state"]) }), !(id == "guide" && states == ["warning"]) {
                row.mark = .bad
                row.title = id == "test" ? "Test: no answer" : title
                row.detail = id == "test" ? Self.testSays[last] ?? "" : setup.checks[last]?["error"] ?? ""
            } else if states.allSatisfy({ $0 == "done" }) {
                row.mark = .good
            } else if states.contains(where: { !$0.isEmpty }) {
                row.mark = .run
                if id == "test" { row.detail = "This can take some minutes." }
            }
            if id == "door", setup.conflict {
                row.mark = .bad
                row.detail = "Something else took the address. Delete it at Cloudflare, or start again with another address."
            } else if row.mark == .bad, row.detail.isEmpty, id != "test", let problem {
                row.detail = Self.short(problem.error)
            }
            rows.append(row)
        }
        return rows
    }

    private static let testSays = [
        "local": "Bear Bridge does not answer on this Mac.",
        "line_test": "The private line does not connect. Your network has to allow UDP to port 7844.",
        "public": "The address is not online yet. This can take some minutes.",
        "way": "The address does not lead to this Mac yet.",
    ]

    static func short(_ error: String) -> String {
        String(error.split(separator: "\n").first ?? "").replacingOccurrences(of: "bear-bridge setup", with: "the setup")
    }

    private func setupEnd(_ outcome: Outcome) {
        poll?.cancel()
        busy = false
        switch outcome {
        case .done(let result):
            know(address: result["address"])
            if result.flag("works") {
                setup.finished = true
            } else {
                setup.noAnswer = true
                let bad = progressRows.first { $0.mark == .bad }
                problem = Problem(place: "Setup", step: "Test", error: bad?.detail ?? "The address did not answer")
            }
        case .failed(let code, let text):
            let step = progressRows.first { $0.mark == .bad || $0.mark == .run }
            problem = Problem(place: "Setup", step: step?.title ?? "Cloudflare", error: text, code: code)
            if page == .progress, step != nil {
                if let step, setup.checks[step.id]?["state"] == "running" {
                    setup.checks[step.id] = Event(["state": "failed", "error": Self.short(text)])
                }
                return
            }
            let title = code == "sign_in_port" ? "The sign-in cannot start" : code == "moved_back" ? "Nothing changed" : "That did not work"
            fail(title, problem!, back: backFromSetupFailure) { self.startSetup(automatic: self.setup.automatic) }
        }
    }

    func trySetupAgain() {
        if setup.conflict {
            setup.conflict = false
            return answer("")
        }
        guard setup.noAnswer else { return startSetup(automatic: true) }
        // Nothing is missing, so it only looks again. No sign-in is needed.
        setup.noAnswer = false
        problem = nil
        for id in ["local", "line_test", "public", "way"] { setup.checks[id] = Event(["state": "running"]) }
        status = [:]
        run(["doctor"]) { event in
            if event.kind == "check" { self.status[event.id] = event }
        } onEnd: { outcome in
            self.statusChecked = Date()
            guard case .done = outcome else { return self.page = .tab(.status) }
            for id in ["local", "line_test", "public", "way"] { self.setup.checks[id] = Event(["state": "done"]) }
            self.setup.finished = true
        }
    }
}

extension SetupState {
    /// What the person has answered, for another run of the command.
    mutating func keep(_ before: SetupState) {
        (word, own, domain, who, days) = (before.word, before.own, before.domain, before.who, before.days)
        (askedAddress, chosen) = (before.askedAddress, before.chosen)
    }

    /// The address on the screen, or nothing when it is not complete.
    var host: String {
        let word = self.word.trimmingCharacters(in: .whitespaces).lowercased()
        let rest = own ? domain : (subdomain.isEmpty ? name.trimmingCharacters(in: .whitespaces).lowercased() : subdomain) + ".workers.dev"
        return word.isEmpty || rest.isEmpty || rest.hasPrefix(".") ? "" : word + "." + rest
    }

    var hostSays: String? { verdict[host] }

    /// Nothing is known yet about the address on the screen.
    var looksAtHost: Bool { !host.isEmpty && hostSays == nil }
}
