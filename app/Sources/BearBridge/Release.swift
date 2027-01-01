import Foundation

/// The newest version on GitHub. The app only says that there is one and opens
/// its page; it replaces nothing by itself.
struct Release: Equatable {
    var version: String
    var page: String

    static func newest() async -> Release? {
        let stand = ProcessInfo.processInfo.environment["BEAR_BRIDGE_TEST_CLOUDFLARE"]
        guard let url = URL(string: (stand ?? "https://api.github.com") + "/repos/TobiasPrt/bear-bridge/releases/latest") else { return nil }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 15)
        request.setValue("bear-bridge", forHTTPHeaderField: "User-Agent")
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        guard let (data, answer) = try? await URLSession.shared.data(for: request), (answer as? HTTPURLResponse)?.statusCode == 200 else { return nil }
        return read(data)
    }

    static func read(_ data: Data) -> Release? {
        let event = Event(line: data)
        guard let tag = event?["tag_name"], let page = event?["html_url"], tag.hasPrefix("v"),
              page.hasPrefix("https://github.com/TobiasPrt/bear-bridge/releases/") else { return nil }
        return Release(version: String(tag.dropFirst()), page: page)
    }

    /// Says whether a is newer than b. A build without a number is as new as any.
    static func newer(_ a: String, than b: String) -> Bool {
        guard let a = numbers(a), let b = numbers(b) else { return false }
        return b.lexicographicallyPrecedes(a)
    }

    private static func numbers(_ version: String) -> [Int]? {
        let parts = version.prefix { $0 != "-" && $0 != "+" }.split(separator: ".", omittingEmptySubsequences: false).map { Int($0) }
        guard parts.count == 3, !parts.contains(nil) else { return nil }
        return parts.compactMap { $0 }
    }
}
