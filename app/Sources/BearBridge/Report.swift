import Foundation

/// A problem that the owner can report. The page on GitHub is filled in, and the
/// owner sends it. It is public, so nothing personal may be in it.
struct Problem: Equatable {
    var place: String // such as "Setup" or "Status"
    var step: String
    var error: String
    var code = ""

    static let page = "https://github.com/TobiasPrt/bear-bridge/issues/new"

    func address(version: String, secrets: [String] = []) -> String {
        let os = ProcessInfo.processInfo.operatingSystemVersion
        let clean = Self.clean(error, secrets: secrets)
        var parts = URLComponents(string: Self.page)!
        parts.queryItems = [
            .init(name: "template", value: "bug_report.yml"),
            .init(name: "title", value: "\(place) stopped at: \(step)"),
            .init(name: "what", value: "\(place) in the app stopped at: \(step)\n\n(You can add what you did before.)"),
            .init(name: "doctor", value: "Step: \(step)\nError: \(clean.isEmpty ? "none" : clean)\(code.isEmpty ? "" : "\nCode: \(code)")"),
            .init(name: "versions", value: "Bear Bridge \(version), macOS \(os.majorVersion).\(os.minorVersion)"),
        ]
        // A plus would arrive as a space.
        parts.percentEncodedQuery = parts.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return parts.string ?? Self.page
    }

    /// Takes out everything that could say whose Mac, account or notes these are:
    /// what the app knows, and what looks like an address, an id or a name.
    static func clean(_ text: String, secrets: [String] = []) -> String {
        var s = text
        for secret in secrets.filter({ $0.count > 2 }).sorted(by: { $0.count > $1.count }) {
            s = s.replacingOccurrences(of: secret, with: "…", options: .caseInsensitive)
        }
        for (pattern, with) in [
            (#"https?://\S+"#, "(address)"),
            (#"[^\s@<>"]+@[^\s@<>"]+"#, "(email)"),
            (#"/Users/[^/\s]+"#, "~"),
            (#""[^"\n]*""#, "\"…\""),
            (#"“[^”\n]*”"#, "“…”"),
            (#"\b[0-9a-fA-F]{8}-[0-9a-fA-F-]{27}\b"#, "(id)"),
            (#"\b[A-Za-z0-9_-]{24,}\b"#, "(id)"),
            (#"\b(?:[A-Za-z0-9-]+\.)+(?!log\b|json\b|yml\b|plist\b|txt\b|app\b)[A-Za-z]{2,}\b(?!/)"#, "(address)"),
        ] {
            s = s.replacingOccurrences(of: pattern, with: with, options: .regularExpression)
        }
        return String(s.prefix(400))
    }
}
