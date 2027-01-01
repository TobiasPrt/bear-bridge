# bear-bridge

Use your [Bear](https://bear.app) notes from Claude, Claude Code, Grok and other AI agents, wherever they run.

Bear's own MCP server works only on the Mac it runs on. bear-bridge puts it online at an address of yours, behind a login, and saves every note before an agent changes it.

**Unofficial. Not affiliated with Bear or Shiny Frog. Use at your own risk, and read [the risks](#risks) first.**

```
agent  →  Cloudflare (login)  →  tunnel  →  bear-bridge on your Mac  →  Bear
```

- **Login:** only your email address gets in, with a code sent to it. Bots get their own token.
- **Undo:** the state of a note is saved before every change. Agents can list and restore versions.
- **Private notes:** notes tagged `#private` and locked notes stay invisible.
- **House rules:** one note in Bear, the "Agent guide", is sent to every agent. Agents cannot change it.
- **Not possible for agents:** deleting attachments, renaming or deleting tags across notes, and everything that Bear adds later until it was reviewed here.

## What you need

- A Mac that is always on, with you logged in. It must not sleep.
- Bear 3.0.8 or newer on that Mac, with Bear Pro and iCloud sync on, and its app lock off.
- A domain of your own on Cloudflare. The free plan is enough.
- [Homebrew](https://brew.sh) and git.

## Install

```sh
brew tap tobiasprt/bear-bridge https://github.com/TobiasPrt/bear-cloud-mcp.git
brew install tobiasprt/bear-bridge/bear-bridge
bear-bridge setup
```

Use the full name in the second line: it tells Homebrew that you trust this formula. If Homebrew still refuses, run `brew trust --formula tobiasprt/bear-bridge/bear-bridge`.

`setup` asks for:

1. **The address**, one level below your domain, such as `bear.example.com`. Nothing else may use it.
2. **Your email address.** Nobody else may sign in.
3. **Days until you have to sign in again**, from 1 to 365. The default is 30. To change it later, run `setup` again.
4. **A Cloudflare API token.** It is used once and not stored.

Create the token at [dash.cloudflare.com/profile/api-tokens](https://dash.cloudflare.com/profile/api-tokens) as a custom token with exactly these permissions. Limit it to your account and your domain, and delete it after the setup.

| Scope | Permission | Access | What for |
| --- | --- | --- | --- |
| Account | Cloudflare Tunnel | Edit | the connection to your Mac |
| Account | Access: Apps and Policies | Edit | the login, and who may pass |
| Account | Access: Organizations, Identity Providers, and Groups | Edit | the login with a code by email |
| Zone | Zone | Read | find your domain |
| Zone | DNS | Edit | the address |
| Zone | Transform Rules | Edit | keep the address out of search engines |

You can run `setup` again at any time. It keeps what is right and repairs the rest. It never changes DNS records, Access applications or rules that it did not create.

## Connect your agents

| Agent | How |
| --- | --- |
| Claude (web, desktop, phone) | Settings > Connectors > Add custom connector, paste `https://bear.example.com/mcp` |
| Claude Code | `claude mcp add --transport http bear https://bear.example.com/mcp`, then `/mcp` to sign in |
| Grok | add a custom connector with the same address |
| Other apps on your computer | add the address as a remote MCP server; the sign-in opens in the browser |
| Unattended bots | `bear-bridge token add`, see below |

Sign-in works for apps that return to `localhost`, and for these addresses:

- `https://claude.ai/api/mcp/auth_callback`
- `https://claude.com/api/mcp/auth_callback`
- `https://grok.com/connectors-oauth-exchange-code/`

For another hosted agent, add its return address in the Cloudflare dashboard, in the Access application "bear-bridge …" under Managed OAuth. `setup` keeps what you add there.

An agent's access is renewed every 15 minutes in the background, until your sign-in period ends.

### Bots without a person

```sh
bear-bridge token add my-bot
bear-bridge token remove my-bot
```

`token add` shows two HTTP headers that the bot has to send. The secret is shown once and is valid for a year. Both commands need an API token with two permissions: **Account · Access: Apps and Policies · Edit** and **Account · Access: Service Tokens · Edit**.

## The Agent guide

`setup` creates a note named "Agent guide" in Bear. Write your rules there: how to tag, where things go, what to leave alone. Agents get the new text within seconds, at their next connection. Keep it below 2,000 characters, because some agents cut off the rest.

## Hide notes

Tag a note `#private` and agents cannot see it, its tag or its saved versions. `#private/anything` works too. Until you tag something, agents can read every note that is not locked.

To show agents only some notes, add this to the settings file. It takes effect at once:

```json
"only_tags": ["agents"]
```

The settings are in `~/Library/Application Support/bear-bridge/config.json`. `exclude_tags` there holds the tags that hide a note.

Agents get the Agent guide even if it has none of the `only_tags`. A tag in `exclude_tags` hides it too. Agents then get a built-in text instead.

## Undo

Ask the agent: "Show me the history of this note and restore the version from this morning." It uses the tools `note_history` and `restore_version`. A restore can be undone too.

The versions are a git repository in `~/Library/Application Support/bear-bridge/history`. It stays on your Mac. If a version cannot be saved, the change is refused.

Undo does not cover:

- changes you make in Bear yourself. Bear has its own version history for those.
- notes you delete from Bear's trash.
- the files of attachments. That is why agents cannot remove them.

The history keeps the text of changed notes, also after you delete a note in Bear. To erase it, delete the `history` folder and run `bear-bridge restart`.

## When something does not work

```sh
bear-bridge doctor
```

It checks every part and says what to do. `bear-bridge doctor --cloudflare` also compares the settings at Cloudflare. That needs an API token with the permissions of `setup`; Read is enough everywhere.

The log is `~/Library/Application Support/bear-bridge/logs/bridge.log`. It has the caller, the tool, the note's id, the time and the result. It never has note text, titles, tokens or email addresses.

## Update

```sh
brew update && brew upgrade bear-bridge
bear-bridge restart
```

## Remove

```sh
for job in server tunnel bear; do
  launchctl bootout gui/$(id -u)/bear-bridge.$job
  rm ~/Library/LaunchAgents/bear-bridge.$job.plist
done
brew uninstall bear-bridge
```

Then delete `~/Library/Application Support/bear-bridge`. That also deletes the undo history.

In the Cloudflare dashboard, delete the DNS record first, then the tunnel, the Access application and the service tokens whose names start with "bear-bridge", and the response header rule for your address.

## Risks

- **Agents can read a lot.** What an agent reads goes to its provider. Hide what must not leave.
- **Agents can be tricked.** Text in a note or on a web page can talk an agent into leaking or changing notes. Undo brings notes back, but it does not undo a leak.
- **Your mailbox is the key.** Who can read your email can sign in.
- **Cloudflare can see the traffic.** It decrypts and forwards it.
- **A bot's secret is a password** for all notes that are not hidden. Remove the token if it leaks.
- **Bear can change.** An update of Bear can break this until bear-bridge is updated. `doctor` tells you.

See [SECURITY.md](SECURITY.md) for how the protection works and how to report a problem.

## Develop

```sh
go vet ./... && go test -race ./...
```

The tests use a stand-in for Bear and for Cloudflare. `BEAR_LIVE=1 go test -count=1 -v -run TestLive ./internal/bridge` runs against the real Bear on your Mac. It sees only notes tagged `#bridge-test`, makes two and puts them in the trash.

## License

[MIT](LICENSE)
