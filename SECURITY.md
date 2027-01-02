# Security

## Report a problem

Please do not open a public issue. [Report it privately on GitHub](https://github.com/TobiasPrt/bear-bridge/security/advisories/new) instead. Never include note text, tokens or your address.

This is a spare-time project. There is no guaranteed response time. Only the newest version gets fixes.

## How the protection works

1. **Cloudflare Access** asks everybody for a login before a request reaches your Mac. It lets in one email address, and the bots you add. After a sign-in it sends you back only to apps on your own computer and to a [list of known addresses](README.md#which-apps-may-sign-in). ChatGPT's ends in `*`, because the last part differs for every connection. The addresses of the Gemini app are not on the list, because other developers who use Google's service can get addresses there too. Add them yourself only if you want to use Gemini. Approve a sign-in only when you started it yourself.
2. **The front door** is a small program at Cloudflare (a Worker, [worker/worker.js](worker/worker.js)). It is the only way to your Mac. It refuses a request that did not pass the login, and passes the others on unchanged. Setup creates the login first and opens the address last. Other addresses that Cloudflare could give the front door, such as preview addresses, are switched off.
3. **The tunnel** is opened from your Mac. It has no address of its own, and no port is open to the internet. An address from version 0.2.1 or older leads straight into the tunnel, behind the same login, until you run `bear-bridge setup` again.
4. **bear-bridge checks again.** It listens on a loopback address only. Every request needs a token signed by your Cloudflare team, for this application, not expired, and for a caller in the settings file. Other headers are not trusted.
5. **Only reviewed tools and arguments pass.** What a Bear update adds stays off. Calls that would remove attachments are refused.
6. **Hidden notes** are hidden by Bear itself, with `--exclude-tags`. The history is shown only for notes that are visible right now.
7. **A note is saved before it changes.** Without a saved state there is no change. Changes run one at a time.
8. **The Agent guide** is protected by its note id. Setup uses the oldest note with this title that agents can read, and creates one only when there is none. If agents could write in Bear before, read this note once.

## The access to your Cloudflare account

Setup needs a lot of rights in your account for a few minutes, so it holds them as briefly as it can:

- You sign in at Cloudflare's own page. bear-bridge never sees your password. The answer comes back to your Mac only (OAuth with PKCE).
- The access stays in memory. It is given back when the command ends, also when you stop it or when it fails. bear-bridge does not ask for access that lasts longer.
- bear-bridge changes only what it created. If something else has the name or the address, it asks you for another one.
- One thing belongs to the whole account: the look of Cloudflare's login page. Setup changes it only while it is empty or already ours, and nothing else there. `bear-bridge remove` empties it again when no other application uses the login. The page shows our logo from GitHub, so GitHub can see the IP address of somebody who opens it.
- To test the whole way, setup creates a login for itself. The bridge refuses this login, so it opens no note. It is deleted after the test, and it ends by itself after an hour.

## What is stored where

| What | Where |
| --- | --- |
| Settings: address, email address, ids | `config.json`, readable by you only |
| Key of the tunnel | `tunnel-token`, readable by you only |
| Settings of the tunnel program, without anything personal | `cloudflared.yml`, readable by you only |
| Earlier versions of notes, as plain text | `history/`, readable by you only |
| Log without note text, titles, tokens and email addresses | `logs/`, readable by you only |
| The programs that run in the background, when you use the Mac app | `programs/` |
| Access to your Cloudflare account, by sign-in or API token | nowhere |
| Secrets of bots | nowhere; you copy them once |

All files are in `~/Library/Application Support/bear-bridge`.

## What it reads from Bear

Notes are read and changed only with Bear's own command line tool. The Mac app reads nothing else of Bear and never asks for access to Bear's folders.

In the Terminal, with `--bear-settings`, bear-bridge also looks in Bear's settings files whether Bear Pro is active, and whether and when iCloud sync ran. Only when Bear cannot be read, it also looks there whether the app lock is on. Without this option it does not. It changes nothing there and keeps nothing of it. macOS wants your permission for this, and has no smaller one than reading and changing everything in Bear's two folders. Leave the option out if you do not want that, and look at these settings yourself.

## The Mac app

GitHub builds the app from the public code, signs it, and lets Apple check it before it is published. The key for this is only there. To look yourself, run `spctl --assess --verbose /Applications/bear-bridge.app`. It must say "Notarized Developer ID".

The app shows what the `bear-bridge` program inside it does, and has no rights of its own. It asks GitHub for the number of the newest version when you look at the status. GitHub sees your IP address then, and nothing about your setup. The app replaces nothing by itself. "Report a problem" opens a page on GitHub that is filled in. The app leaves out addresses, names and note text, and nothing is sent until you send it.

## What it does not protect against

- An agent you let in that is tricked or careless. It can read and change every note that is not hidden.
- Somebody who can read your email or use your Cloudflare account.
- Programs and people that use your Mac as you.
- Cloudflare, which decrypts the traffic.
- Somebody who finds your address. It is not a secret: they see the login, and nothing behind it.
