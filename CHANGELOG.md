# Changelog

All notable changes to bear-bridge. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the versions follow [Semantic Versioning](https://semver.org/).

## [1.0.0] - 2027-01-02

### Added

- **A Mac app.** Download it, sign in with Cloudflare, pick an address, and your notes are online. It checks your Mac and Bear, says what to fix, and shows later whether everything works. It connects assistants, adds and removes bots, and takes everything away again. It is signed and checked by Apple, and needs macOS 15 or newer and no Homebrew. While you work in the browser, a short list with drawings shows where to click, and you can tick off what is done. If you used Homebrew before, it can take over your setup.
- You no longer need a domain. Setup gives you a free address, such as `bear.yourname.workers.dev`, or one on your own domain as before. In an account that has no name for free addresses yet, it suggests one that is free, and says at once when the one you type is taken.
- You sign in with Cloudflare in the browser instead of creating an API token. The access is used once, given back at the end and not stored. An API token still works as the second choice.
- Setup tests the whole way at the end, from the internet to your Mac.
- `bear-bridge check` tells you whether your Mac is ready, `bear-bridge token list` shows your bots, and `bear-bridge remove` takes everything away from your Mac and from Cloudflare. The saved versions of notes stay unless you choose otherwise.
- Programs can run the commands with `--json`.
- Before the setup, bear-bridge finds out by itself whether Bear's app lock is off, and says where to see in Bear whether Bear Pro is active and iCloud sync is on. In the Terminal, `bear-bridge check --bear-settings` looks for those two as well. macOS wants your permission for that.
- `bear-bridge jobs` shows which version runs in the background, and `bear-bridge take-over` changes it to this one.
- Setup and `doctor` warn you when your Mac goes to sleep by itself.
- Cloudflare's login page gets the look of bear-bridge, unless you designed it yourself.
- Where something goes wrong, the app and the Terminal say where to get help: by email to bear-bridge@grzzly-enterprises.com or on GitHub. The app fills in the message, and you send it.

### Changed

- Your address leads to a small front door at Cloudflare, behind the login, and from there through a private line to your Mac. The tunnel has no address of its own any more. If you already use bear-bridge, nothing changes until you run `bear-bridge setup` again. Your address, bots, settings, history and the connections of your assistants stay.
- git is no longer needed. Every saved version of a note is a file of its own. The history of older versions is copied once. The old one stays untouched next to it. Only for this copy git has to be there.
- The private line needs a network that allows outgoing UDP traffic to port 7844.
- An API token needs more permissions than before. The README lists them.

### Fixed

- While Bear's app lock is on, agents are told that Bear is not available. Before, they could be told that a note does not exist.
- Setup uses a note "Agent guide" that is already in Bear. Before, it created a second one when it started without its settings.

## [0.2.1] - 2027-01-01

### Changed

- The README explains every command and every setting in `config.json`.

### Fixed

- `bear-bridge restart` and `bear-bridge setup` could fail with "Bootstrap failed: 5: Input/output error" and leave a background job switched off. They now wait long enough for the old one to stop.
- When one background job does not start, `restart` and `setup` still start the others, and say which one failed.
- The bridge stops within a few seconds when an agent only keeps a connection open. A change that has begun is still finished first.

## [0.2.0] - 2027-01-01

### Added

- The commands have a new look in the terminal: clear steps and headings, even spacing, a few calm colours, and a spinner while something is waited for. Addresses and commands to copy stand out and are never broken into two lines.
- Without a terminal, such as in a pipe or a log, the output stays plain text. `NO_COLOR` and `TERM=dumb` are respected.
- `bear-bridge doctor` groups its checks: this Mac, Bear, online and bots.
- Setup now allows the sign-in addresses of ChatGPT, Google Antigravity, Perplexity, Cursor and VS Code, as their makers document them. These apps are not tested with bear-bridge yet. If you already use bear-bridge, run `bear-bridge setup` once more to get them. Addresses you added yourself stay.
- The README has steps for more assistants, also for the Gemini app, whose addresses you have to allow yourself at Cloudflare, and answers to common questions.
- A logo, a new README, a guide for contributors, and tests that run on every change.

### Changed

- The repository is now called `bear-bridge`, and so is the Go module: `github.com/TobiasPrt/bear-bridge`.

### Fixed

- Ctrl-C at the hidden token question now ends the line, so that the next prompt starts on its own line.

## [0.1.2] - 2027-01-01

### Fixed

- When another program uses port 8377 or 8378, `setup` now moves to the next free port. Before, the bridge and the tunnel crashed again and again. Later runs keep the ports.
- `bear-bridge doctor` names the port that is taken and advises `setup`, because a restart does not help.

## [0.1.1] - 2027-01-01

### Changed

- `setup` tells you to pick "7 days" for the Cloudflare API token. The old advice, "let it expire tomorrow", could lead to a token that also starts tomorrow, and Cloudflare rejects that.
- The error for a rejected token now mentions the start date.

## [0.1.0] - 2027-01-01

The first release.

### Added

- Bear's MCP server online at an address of your own, through a Cloudflare Tunnel and behind a login with a code by email.
- Connections for Claude, Claude Code, Grok and other apps, and tokens for bots that run without you.
- Undo: a note is saved before every change, and agents can list and restore versions.
- Hidden notes: `#private` and locked notes stay out of reach, and `only_tags` limits agents to some notes.
- The "Agent guide", one note in Bear with your rules for every agent.
- A reviewed list of allowed tools. Deleting attachments and changing tags across notes are off.
- `setup`, `doctor`, `token add`, `token remove` and `restart`, and a Homebrew formula.

[1.0.0]: https://github.com/TobiasPrt/bear-bridge/compare/v0.2.1...v1.0.0
[0.2.1]: https://github.com/TobiasPrt/bear-bridge/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/TobiasPrt/bear-bridge/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/TobiasPrt/bear-bridge/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/TobiasPrt/bear-bridge/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/TobiasPrt/bear-bridge/releases/tag/v0.1.0
