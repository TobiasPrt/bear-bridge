import AppKit

/// Opens pages and other apps. In a test setup the stand-in's "open" does it, so
/// that a test can leave the screen alone.
@MainActor
enum Opener {
    static let mac = ProcessInfo.processInfo.environment["BEAR_BRIDGE_TEST_MAC"]

    static func open(_ address: String) {
        if standIn([address]) { return }
        if let url = URL(string: address) { NSWorkspace.shared.open(url) }
    }

    static func openApp(_ id: String) {
        if standIn(["-b", id]) { return }
        if let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: id) {
            NSWorkspace.shared.openApplication(at: url, configuration: .init())
        }
    }

    static func bear() { openApp("net.shinyfrog.bear") }
    static func terminal() { openApp("com.apple.Terminal") }
    static func appStore() { open("https://apps.apple.com/app/bear-markdown-notes/id1091189122") }
    static func energy() { open("x-apple.systempreferences:com.apple.Battery-Settings.extension") }
    static func privacy() { open("x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_FilesAndFolders") }

    private static func standIn(_ arguments: [String]) -> Bool {
        guard let mac else { return false }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: mac).appendingPathComponent("bin/open")
        process.arguments = arguments
        return (try? process.run()) != nil
    }

    static func copy(_ text: String, secret: Bool = false) {
        let board = NSPasteboard.general
        board.clearContents()
        // Clipboard managers leave out what has this type.
        if secret { board.setString("", forType: .init("org.nspasteboard.ConcealedType")) }
        board.setString(text, forType: .string)
    }

    /// Comes back to the front, for example after the browser.
    static func comeBack() {
        NSApp.activate()
        NSApp.requestUserAttention(.informationalRequest)
    }
}
