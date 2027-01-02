@testable import BearBridge
import SwiftUI
import XCTest

final class ReportTests: XCTestCase {
    func testNothingPersonalIsInAReport() {
        let error = """
        bear.example.com does not answer: https://bear.example.com/mcp, owner@example.com, /Users/anna/Library/x.log, \
        note "My secret plan" and “Diary”, 0f8fad5b-d9cb-469f-a165-70867728950e, made-up-client-0000-1111-2222-3333, Anna’s account, my-bot
        """
        let clean = Problem.clean(error, secrets: ["Anna’s account", "my-bot", "bear.example.com"])
        for bad in ["example", "owner", "anna", "Anna", "secret plan", "Diary", "0f8fad5b", "made-up", "my-bot"] {
            XCTAssertFalse(clean.contains(bad), "\(bad) is in: \(clean)")
        }
        XCTAssertTrue(clean.contains("does not answer"))
        XCTAssertTrue(clean.contains("~/Library/x.log"))
    }

    func testAPlainErrorStays() {
        let error = "Cloudflare answered 500: internal error (code 10013)"
        XCTAssertEqual(Problem.clean(error), error)
    }

    func testTheReportFillsInTheTemplate() throws {
        let address = Problem(place: "Setup", step: "Front door", error: "1 + 1 & more", code: "error").address(version: "1.0.0")
        let query = try XCTUnwrap(URLComponents(string: address)?.queryItems)
        let fields = Dictionary(uniqueKeysWithValues: query.map { ($0.name, $0.value ?? "") })
        XCTAssertEqual(fields["template"], "bug_report.yml")
        XCTAssertTrue(fields["doctor"]?.contains("1 + 1 & more") == true)
        // Each field is one of the template. GitHub ignores others without a word.
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("../../..")
        let template = try String(contentsOf: root.appendingPathComponent(".github/ISSUE_TEMPLATE/bug_report.yml"), encoding: .utf8)
        for field in fields.keys where !["template", "title"].contains(field) {
            XCTAssertTrue(template.contains("id: \(field)\n"), "the template has no field \(field)")
        }
    }
}

final class HelpTests: XCTestCase {
    func testTheEmailHasTheDetailsOfTheReportAndNothingPersonal() throws {
        let problem = Problem(place: "Setup", step: "Front door", error: "1 + 1 & more for owner@example.com at bear.example.com", code: "error")
        let mail = problem.mail(version: "1.0.0", secrets: ["bear.example.com"])
        XCTAssertTrue(mail.hasPrefix("mailto:bear-bridge@grzzly-enterprises.com?"))
        XCTAssertFalse(mail.contains("+") || mail.contains(" "))
        let query = try XCTUnwrap(URLComponents(string: mail)?.queryItems)
        let fields = Dictionary(uniqueKeysWithValues: query.map { ($0.name, $0.value ?? "") })
        XCTAssertEqual(fields["subject"], "Bear Bridge: Setup stopped at: Front door")
        let body = try XCTUnwrap(fields["body"])
        XCTAssertTrue(body.contains("1 + 1 & more for (email) at …"), body)
        XCTAssertTrue(body.contains("Code: error\r\nBear Bridge 1.0.0, macOS "), body)
        XCTAssertFalse(body.contains("owner") || body.contains("example"), body)
    }
}

final class AnswersTests: XCTestCase {
    func testAnswersAreKeptForAnotherRun() {
        var before = SetupState()
        (before.word, before.own, before.domain, before.who, before.days) = ("notes", true, "example.com", "owner@example.com", "90")
        before.askedAddress = true
        before.verdict["notes.example.com"] = ""
        var next = SetupState()
        next.keep(before)
        XCTAssertEqual(next.host, "notes.example.com")
        XCTAssertEqual([next.who, next.days], ["owner@example.com", "90"])
        XCTAssertTrue(next.askedAddress)
        XCTAssertNil(next.hostSays) // it is looked up again
    }
}

final class ReleaseTests: XCTestCase {
    func testNewer() {
        XCTAssertTrue(Release.newer("1.0.0", than: "0.2.1"))
        XCTAssertTrue(Release.newer("1.10.0", than: "1.9.9"))
        XCTAssertFalse(Release.newer("1.0.0", than: "1.0.0"))
        XCTAssertFalse(Release.newer("1.0.0", than: "1.0.1"))
        XCTAssertFalse(Release.newer("dev", than: "1.0.0"))
        XCTAssertFalse(Release.newer("1.0.0", than: "dev"))
    }

    func testOnlyOurPageIsOpened() {
        func read(_ page: String) -> Release? { Release.read(Data(#"{"tag_name":"v9.0.0","html_url":"\#(page)"}"#.utf8)) }
        XCTAssertEqual(read("https://github.com/TobiasPrt/bear-bridge/releases/tag/v9.0.0")?.version, "9.0.0")
        XCTAssertNil(read("https://example.com/releases/tag/v9.0.0"))
        XCTAssertNil(Release.read(Data("not JSON".utf8)))
    }
}

@MainActor
final class CommandTests: XCTestCase {
    /// Runs a made-up bear-bridge.
    private func run(_ script: String, onEvent: @escaping (Command?, Event) -> Void = { _, _ in }) async throws -> Outcome {
        let program = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try ("#!/bin/sh\n" + script).write(to: program, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: program.path)
        defer { try? FileManager.default.removeItem(at: program) }
        var command: Command?
        let outcome = await withCheckedContinuation { next in
            command = Command(["x"], program: program, onEvent: { onEvent(command, $0) }, onEnd: { next.resume(returning: $0) })
        }
        return outcome
    }

    func testQuestionAnswerAndResult() async throws {
        var seen: [String] = []
        let outcome = try await run("""
        [ "$*" = "x --json" ] || exit 9
        echo '{"event":"start"}'
        echo 'no JSON'
        echo '{"event":"question","id":"email"}'
        read answer
        echo "{\\"event\\":\\"end\\",\\"ok\\":true,\\"result\\":$answer}"
        """) { command, event in
            seen.append(event.kind)
            if event.kind == "question" { command?.send(["id": "email", "answer": "owner@example.com"]) }
        }
        XCTAssertEqual(seen, ["start", "question"])
        guard case .done(let result) = outcome else { return XCTFail("\(outcome)") }
        XCTAssertEqual(result["answer"], "owner@example.com")
    }

    func testErrors() async throws {
        let refused = try await run(#"echo '{"event":"end","ok":false,"error":{"code":"not_allowed","text":"no"}}'; exit 1"#)
        guard case .failed("not_allowed", "no") = refused else { return XCTFail("\(refused)") }
        let crashed = try await run("exit 2")
        guard case .failed("stopped", _) = crashed else { return XCTFail("\(crashed)") }
    }
}

@MainActor
final class ModelTests: XCTestCase {
    private func event(_ id: String, _ state: String, _ more: [String: Any] = [:]) -> Event {
        Event(["event": "check", "id": id, "state": state].merging(more) { $1 })
    }

    private func ready() -> Model {
        let model = Model()
        for id in ["bear_installed", "bear_readable", "bear_lock", "bear_pro", "icloud", "awake"] { model.checks[id] = event(id, "done") }
        return model
    }

    func testTheMacIsReady() {
        let model = ready()
        XCTAssertTrue(model.macReady)
        XCTAssertEqual(model.macRows.map(\.mark), Array(repeating: .good, count: 5))
    }

    func testWhatIsNotKnownIsNeverFine() {
        for id in ["bear_lock", "bear_pro", "icloud", "awake"] {
            let model = ready()
            model.checks[id] = event(id, "unknown", ["reason": "missing"])
            XCTAssertEqual(model.macRows.filter { $0.mark == .unknown }.count, 1, id)
            XCTAssertTrue(model.macReady, id) // it does not keep anybody out
        }
    }

    func testThePersonLooksAtBearsSettings() {
        let model = ready()
        for id in ["bear_pro", "icloud"] { model.checks[id] = event(id, "unknown", ["reason": "not_asked"]) }
        let rows = model.macRows.filter { $0.mark == .unknown }
        XCTAssertEqual(rows.map(\.title), ["Bear Pro must be active", "iCloud sync must be on"])
        XCTAssertTrue(rows.allSatisfy { $0.detail.hasPrefix("In Bear, open ") && $0.button == "Open Bear" })
        XCTAssertTrue(model.macReady)
    }

    func testTheAppLock() {
        let model = ready()
        model.checks["bear_readable"] = event("bear_readable", "failed")
        model.checks["bear_lock"] = event("bear_lock", "failed")
        XCTAssertEqual(model.macRows[1].title, "Bear’s app lock is on")
        // Bear does not say why, so the lock is one of the reasons.
        model.checks["bear_lock"] = event("bear_lock", "unknown", ["reason": "not_asked"])
        XCTAssertEqual(model.macRows[1].title, "Bear cannot be read")
        XCTAssertTrue(model.macRows[1].detail.contains("app lock"))
        XCTAssertEqual(model.macRows.filter { $0.mark == .bad }.count, 1)
        XCTAssertFalse(model.macReady)
    }

    /// The check screen is as wide as its longest row needs.
    func testEveryRowOfTheCheckFitsOnOneLine() {
        func height(_ row: Row) -> CGFloat {
            NSHostingView(rootView: RowView(row: row).font(.text).frame(width: CheckScreen.width)).fittingSize.height
        }
        let line = height(Row(id: "", mark: .bad, title: "Short", detail: "Short", button: "Short"))
        XCTAssertGreaterThan(height(Row(id: "", mark: .bad, title: "Short", detail: String(repeating: "long ", count: 30), button: "Short")), line)
        var seen: Set<String> = []
        for checking in [false, true] {
            for id in ["bear_installed", "bear_readable", "bear_lock", "bear_pro", "icloud", "awake"] {
                for state in ["failed", "warning", "unknown", "running", "done"] {
                    let model = ready()
                    model.checking = checking
                    model.checks[id] = event(id, state)
                    for row in model.macRows where !row.detail.isEmpty {
                        XCTAssertEqual(height(row), line, "\(row.detail) | \(row.button)")
                        seen.insert(row.detail)
                    }
                }
            }
        }
        XCTAssertEqual(seen.count, 6, "\(seen)")
    }

    func testAnAddressIsLookedAt() {
        var setup = SetupState()
        XCTAssertFalse(setup.looksAtHost) // there is no name yet
        setup.subdomain = "yourname"
        XCTAssertTrue(setup.looksAtHost)
        setup.verdict[setup.host] = "Already used"
        XCTAssertFalse(setup.looksAtHost)
        setup.own = true
        setup.domain = "example.com"
        XCTAssertTrue(setup.looksAtHost)
        setup.verdict[setup.host] = ""
        XCTAssertFalse(setup.looksAtHost)
    }

    func testWhatStopsTheSetup() {
        for (id, stops) in ["bear_installed": true, "bear_readable": true, "bear_lock": true, "bear_pro": true, "icloud": true, "awake": false] {
            let model = ready()
            model.checks[id] = event(id, id == "awake" ? "warning" : "failed")
            XCTAssertEqual(model.macReady, !stops, id)
            XCTAssertEqual(model.macRows.filter { $0.mark == .bad }.count, 1, id)
        }
    }

    func testStatusShowsTheWorstThing() {
        let model = Model()
        for id in ["bear_installed", "bear_running", "local", "line", "login", "history"] { model.status[id] = event(id, "done") }
        XCTAssertEqual(model.statusTitle, "Everything works")
        XCTAssertNil(model.statusProblem)
        model.status["bear_new"] = event("bear_new", "warning") // nothing to do about it
        XCTAssertEqual(model.statusTitle, "Everything works")
        model.status["line"] = event("line", "failed", ["error": "not connected"])
        XCTAssertEqual(model.statusTitle, "One thing to fix")
        XCTAssertFalse(model.nothingBroken)
        XCTAssertEqual(model.statusProblem?.error, "not connected")
        model.status["line"] = event("line", "done")
        model.status["update"] = event("update", "warning")
        XCTAssertEqual(model.statusTitle, "One update needed")
        XCTAssertTrue(model.nothingBroken)
        model.release = Release(version: "9.0.0", page: "")
        XCTAssertTrue(model.nothingBroken)
        model.status["awake"] = event("awake", "warning")
        XCTAssertFalse(model.nothingBroken)
    }

    func testTheAddressOnTheScreen() {
        var setup = SetupState()
        XCTAssertEqual(setup.host, "")
        setup.name = " Anna "
        XCTAssertEqual(setup.host, "bear.anna.workers.dev")
        setup.subdomain = "example"
        XCTAssertEqual(setup.host, "bear.example.workers.dev")
        setup.own = true
        XCTAssertEqual(setup.host, "")
        setup.domain = "example.com"
        setup.word = "notes"
        XCTAssertEqual(setup.host, "notes.example.com")
    }

    func testProgressSaysWhichStepFailed() {
        let model = Model()
        model.setup.checks["line"] = event("line", "done")
        model.setup.checks["login"] = event("login", "failed", ["error": "Cloudflare answered 500"])
        let rows = model.progressRows
        XCTAssertEqual(rows.map(\.mark), [.good, .bad, .wait, .wait, .wait, .wait])
        XCTAssertEqual(rows[1].detail, "Cloudflare answered 500")
    }

    func testTheDateOfABot() {
        XCTAssertEqual(Model.month("2028-01-15T10:00:00Z"), "January 2028")
        XCTAssertEqual(Model.month("2028-01-15T10:00:00.123456Z"), "January 2028")
        XCTAssertEqual(Model.month("soon"), "")
    }
}
