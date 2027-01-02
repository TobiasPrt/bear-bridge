import Foundation

/// The assistants of the README, from assistants.json. A test compares the two.
struct Assistant: Decodable, Hashable {
    var name: String
    var guide: String
    var tested: Bool
    var first: String? // something to do before
    var cannot: Bool? // it cannot connect yet

    static let all: [Assistant] = {
        guard let url = Bundle.main.url(forResource: "assistants", withExtension: "json"), let data = try? Data(contentsOf: url) else { return [] }
        return (try? JSONDecoder().decode([Assistant].self, from: data)) ?? []
    }()

    /// Those without steps of their own in the app.
    static var others: [Assistant] { all.filter { !["Claude (web, desktop, phone)", "Claude Code", "Grok (web, phone)"].contains($0.name) } }
}
