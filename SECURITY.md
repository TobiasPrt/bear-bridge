# Security

## Report a problem

Please do not open a public issue. [Report it privately on GitHub](https://github.com/TobiasPrt/bear-bridge/security/advisories/new) instead. Never include note text, tokens or your address.

This is a spare-time project. There is no guaranteed response time. Only the newest version gets fixes.

## How the protection works

1. **Cloudflare Access** asks everybody for a login before a request reaches your Mac. It lets in one email address, and the bots you add. After a sign-in it sends you back only to apps on your own computer and to a [list of known addresses](README.md#which-apps-may-sign-in). ChatGPT's ends in `*`, because the last part differs for every connection. The addresses of the Gemini app are not on the list, because other developers who use Google's service can get addresses there too. Add them yourself only if you want to use Gemini. Approve a sign-in only when you started it yourself.
2. **The tunnel** is opened from your Mac. No port is open to the internet.
3. **bear-bridge checks again.** It listens on a loopback address only. Every request needs a token signed by your Cloudflare team, for this application, not expired, and for a caller in the settings file. Other headers are not trusted.
4. **Only reviewed tools and arguments pass.** What a Bear update adds stays off. Calls that would remove attachments are refused.
5. **Hidden notes** are hidden by Bear itself, with `--exclude-tags`. The history is shown only for notes that are visible right now.
6. **A note is saved before it changes.** Without a saved state there is no change. Changes run one at a time.
7. **The Agent guide** is protected by its note id.

## What is stored where

| What | Where |
| --- | --- |
| Settings: address, email address, ids | `config.json`, readable by you only |
| Key of the tunnel | `tunnel-token`, readable by you only |
| Settings of the tunnel program, without anything personal | `cloudflared.yml`, readable by you only |
| Earlier versions of notes, as plain text | `history/`, readable by you only |
| Log without note text, titles, tokens and email addresses | `logs/`, readable by you only |
| Cloudflare API token | nowhere |
| Secrets of bots | nowhere; you copy them once |

All files are in `~/Library/Application Support/bear-bridge`.

## What it does not protect against

- An agent you let in that is tricked or careless. It can read and change every note that is not hidden.
- Somebody who can read your email or use your Cloudflare account.
- Programs and people that use your Mac as you.
- Cloudflare, which decrypts the traffic.
