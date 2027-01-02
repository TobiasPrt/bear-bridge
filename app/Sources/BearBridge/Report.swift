import Foundation

/// A problem that the owner can report, on GitHub or by email. Both are filled
/// in, and the owner sends them. The page on GitHub is public, so nothing
/// personal may be in either.
struct Problem: Equatable {
    var place: String // such as "Setup" or "Status"
    var step: String
    var error: String
    var code = ""

    static let page = "https://github.com/TobiasPrt/bear-bridge/issues/new"
    static let email = "bear-bridge@grzzly-enterprises.com"

    private var title: String { step.isEmpty ? place : "\(place) stopped at: \(step)" }

    private func details(_ secrets: [String]) -> String {
        let clean = Self.clean(error, secrets: secrets)
        return "Step: \(step)\nError: \(clean.isEmpty ? "none" : clean)\(code.isEmpty ? "" : "\nCode: \(code)")"
    }

    private static func versions(_ version: String) -> String {
        let os = ProcessInfo.processInfo.operatingSystemVersion
        return "Bear Bridge \(version), macOS \(os.majorVersion).\(os.minorVersion)"
    }

    /// A message with the same details as the page on GitHub, ready to edit.
    func mail(version: String, secrets: [String] = []) -> String {
        let body = "(Write here what happened, or what you did before.)\n\n\(step.isEmpty ? "" : details(secrets) + "\n")\(Self.versions(version))"
        var parts = URLComponents()
        parts.scheme = "mailto"
        parts.path = Self.email
        parts.queryItems = [
            .init(name: "subject", value: "Bear Bridge: \(title)"),
            .init(name: "body", value: body.replacingOccurrences(of: "\n", with: "\r\n")),
        ]
        parts.percentEncodedQuery = parts.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        return parts.string ?? "mailto:" + Self.email
    }

    func address(version: String, secrets: [String] = []) -> String {
        var parts = URLComponents(string: Self.page)!
        parts.queryItems = [
            .init(name: "template", value: "bug_report.yml"),
            .init(name: "title", value: title),
            .init(name: "what", value: "\(place) in the app stopped at: \(step)\n\n(You can add what you did before.)"),
            .init(name: "doctor", value: details(secrets)),
            .init(name: "versions", value: Self.versions(version)),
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
