import Foundation

/// One line of the program. docs/json.md explains the events.
struct Event {
    let fields: [String: Any]

    init(_ fields: [String: Any]) { self.fields = fields }

    init?(line: Data) {
        guard let fields = try? JSONSerialization.jsonObject(with: line) as? [String: Any] else { return nil }
        self.fields = fields
    }

    var kind: String { self["event"] }
    var id: String { self["id"] }
    subscript(key: String) -> String { fields[key] as? String ?? "" }
    func flag(_ key: String) -> Bool { fields[key] as? Bool ?? false }
    func list(_ key: String) -> [[String: Any]] { fields[key] as? [[String: Any]] ?? [] }
    func texts(_ key: String) -> [String] { fields[key] as? [String] ?? [] }
    func object(_ key: String) -> Event { Event(fields[key] as? [String: Any] ?? [:]) }
}

/// How a command ended.
enum Outcome {
    case done(Event)
    case failed(code: String, text: String)
}

/// Runs the bear-bridge program that is inside the app, with --json. The app
/// does nothing by itself: all work is in that program.
@MainActor
final class Command {
    private let process = Process()
    private let input = Pipe()
    private let onEvent: (Event) -> Void
    private let onEnd: (Outcome) -> Void
    private var outcome: Outcome?
    private(set) var running = true
    private var quiet = false

    nonisolated static let program = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/bear-bridge")

    init(_ arguments: [String], program: URL = Command.program, onEvent: @escaping (Event) -> Void = { _ in }, onEnd: @escaping (Outcome) -> Void) {
        self.onEvent = onEvent
        self.onEnd = onEnd
        let output = Pipe()
        process.executableURL = program
        process.arguments = arguments + ["--json"]
        process.standardInput = input
        process.standardOutput = output
        process.standardError = FileHandle.nullDevice
        // Writing to a command that has just ended must not end the app.
        signal(SIGPIPE, SIG_IGN)
        do {
            try process.run()
        } catch {
            Task { self.end(.failed(code: "error", text: "A part of the app is missing. Download Bear Bridge again.")) }
            return
        }
        let handle = output.fileHandleForReading
        let process = process
        Thread.detachNewThread { [weak self] in
            var rest = Data()
            while true {
                let data = handle.availableData
                if data.isEmpty { break }
                rest.append(data)
                while let end = rest.firstIndex(of: 10) {
                    let line = Data(rest[rest.startIndex..<end])
                    rest = Data(rest[rest.index(after: end)...])
                    DispatchQueue.main.async { MainActor.assumeIsolated { self?.receive(line) } }
                }
            }
            process.waitUntilExit()
            DispatchQueue.main.async {
                MainActor.assumeIsolated { self?.end(.failed(code: "stopped", text: "Stopped.")) }
            }
        }
    }

    private func receive(_ line: Data) {
        guard !quiet, let event = Event(line: line) else { return }
        if event.kind == "end" {
            let error = event.object("error")
            outcome = event.flag("ok") ? .done(event.object("result")) : .failed(code: error["code"], text: error["text"])
            return
        }
        onEvent(event)
    }

    private func end(_ fallback: Outcome) {
        running = false
        if !quiet { onEnd(outcome ?? fallback) }
    }

    func send(_ message: [String: Any]) {
        guard running, var line = try? JSONSerialization.data(withJSONObject: message) else { return }
        line.append(10)
        try? input.fileHandleForWriting.write(contentsOf: line)
    }

    /// Stops it. It gives its access to Cloudflare back first. No more events come.
    func stop() {
        quiet = true
        if running, process.isRunning { process.terminate() }
    }

    /// Waits for a stopped command, when the app quits.
    func waitForEnd(seconds: Double) async {
        let end = Date().addingTimeInterval(seconds)
        while process.isRunning, Date() < end { try? await Task.sleep(for: .milliseconds(50)) }
    }
}
