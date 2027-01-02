import SwiftUI

@main
struct BearBridgeApp: App {
    @NSApplicationDelegateAdaptor(Delegate.self) private var delegate

    var body: some Scene {
        Window("Bear Bridge", id: "main") {
            // The title bar is part of the screen, and the window gets its height on top.
            Screen(model: delegate.model)
                .ignoresSafeArea()
                .frame(width: 880, height: 612)
                .onAppear { if delegate.model.page == .starting { delegate.model.start() } }
        }
        .windowStyle(.hiddenTitleBar)
        .windowResizability(.contentSize)
        .commands {
            CommandGroup(replacing: .newItem) {}
            CommandGroup(replacing: .help) {
                Button("Bear Bridge Help") { Opener.open("https://github.com/TobiasPrt/bear-bridge#readme") }
                Button("Email Us") { Opener.open(Problem(place: "A question", step: "", error: "").mail(version: Model.version)) }
                Button("Report a Problem") { Opener.open(Problem(place: "The app", step: "", error: "").address(version: Model.version)) }
            }
        }
    }
}

@MainActor
final class Delegate: NSObject, NSApplicationDelegate {
    let model = Model()

    func applicationWillFinishLaunching(_ notification: Notification) {
        // The drawings are made for a light page.
        NSApp.appearance = NSAppearance(named: .aqua)
        NSWindow.allowsAutomaticWindowTabbing = false
    }

    func applicationDidBecomeActive(_ notification: Notification) { model.cameBack() }

    /// The background jobs do the work, so nothing is lost when the app is closed.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    /// A command that is running gives its access to Cloudflare back first.
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard let command = model.command, command.running else { return .terminateNow }
        model.stop()
        Task {
            await command.waitForEnd(seconds: 8)
            sender.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }
}
