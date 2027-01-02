<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <img src="docs/assets/banner-light.svg" alt="bear-bridge, an MCP server for the notes app Bear" width="620">
  </picture>
</p>

<p align="center">
  <strong>Let Claude, ChatGPT, Gemini, Grok and your own bots work with your Bear notes, wherever you are.</strong>
</p>

<p align="center">
  <a href="https://github.com/TobiasPrt/bear-bridge/actions/workflows/ci.yml"><img src="https://github.com/TobiasPrt/bear-bridge/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-ca292d" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/runs_on-macOS-444444" alt="Runs on macOS">
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.27-444444" alt="Go 1.27"></a>
</p>

<p align="center">
  <a href="#2-install">Download</a> &nbsp;&nbsp;
  <a href="#quick-start">Quick&nbsp;start</a> &nbsp;&nbsp;
  <a href="#connect-claude-chatgpt-gemini-or-grok-to-bear">Connect&nbsp;your&nbsp;assistants</a> &nbsp;&nbsp;
  <a href="#security-and-privacy">Security&nbsp;and&nbsp;privacy</a> &nbsp;&nbsp;
  <a href="#common-questions">Questions</a> &nbsp;&nbsp;
  <a href="#problems">Problems</a>
</p>

**bear-bridge is a free, open-source remote MCP server that lets AI assistants such as Claude, ChatGPT, Gemini and Grok read and write your notes in [Bear](https://bear.app), from anywhere.** It runs on your own Mac, behind a login that only you can pass. Claude and Grok Bot are tested. The others should work according to their makers' documentation.

## Why

Ask Claude on your phone, or Grok Bot, and it works with your Bear notes:

- "Find my notes about the kitchen and list what is still open."
- "Add this to my packing list."
- "Undo what you changed in that note this morning."

On its own, Bear is open only to assistants on the same Mac. It uses MCP, a common standard that lets AI assistants (agents) work with other apps. bear-bridge opens that connection to you and your bots from anywhere.

That makes Bear a second brain you share with your assistants. What one of them writes down, the next one can read, so you don't have to explain the same things in every chat.

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/how-it-works-dark.svg">
    <img src="docs/assets/how-it-works-light.svg" alt="On one side your AI assistants: Claude, ChatGPT, Gemini, Grok and your bots. A bridge with your login leads to your Mac. There, bear-bridge checks every request and saves a note before a change, and Bear holds your notes." width="860">
  </picture>
</p>

1. **A Mac that is always on** runs Bear and bear-bridge. Your notes stay in Bear.
2. **You sign in** with a code sent to your email address.
3. **Cloudflare**, a service between the internet and your Mac, checks the login. Behind it, a small front door passes requests on through a private line that your Mac opens. No port of your Mac is open to the internet.
4. **bear-bridge** checks every request again. Before a note is changed, it saves the old version on your Mac.

bear-bridge has no server of its own and collects nothing. What an assistant reads passes through Cloudflare and goes to the company behind that assistant.

## What you get

- **Only you can sign in.** No other email address is accepted. Each of your bots gets its own token, a kind of password.
- **You can undo.** Ask the assistant for the earlier versions of a note, and let it bring one back.
- **You can hide notes.** Assistants do not see notes that are locked or tagged `#private`.
- **You set the rules.** Write them in one note in Bear, the "Agent guide". Every assistant gets it, and none can change it.
- **No risky actions.** Assistants cannot delete attachments, or rename and delete tags across notes. New tools in a Bear update stay off until they are reviewed here.
- **Help with problems.** The app shows what is wrong and has a button for it. In the Terminal, `bear-bridge doctor` and `bear-bridge setup` do the same.

## Quick start

### 1. Check what you need

- A Mac that is always on, with you logged in. It must not sleep.
- Bear 3.0.8 or newer on that Mac, with Bear Pro and iCloud sync on, and its app lock off.
- A [Cloudflare](https://dash.cloudflare.com/sign-up) account. The free plan is enough. You do not need a domain.

The app and `bear-bridge check` help you with this list.

### 2. Install

#### With the app

**[Download Bear Bridge for Mac](https://github.com/TobiasPrt/bear-bridge/releases/latest/download/Bear-Bridge.dmg)**

1. Open the file and drag Bear Bridge into Applications.
2. Open Bear Bridge. It leads you through the setup, step by step.

It needs macOS 15 or newer and brings everything with it. The app comes with version 1.0.0, so before that the link does not work. From then on it is signed, and Apple has checked it for malware, so your Mac opens it without a warning. If your Mac does warn you, do not open it, and [tell us](https://github.com/TobiasPrt/bear-bridge/issues/new/choose). [More about the app](#the-app)

#### Or with the Terminal

It does the same without an app. You need [Homebrew](https://brew.sh):

```sh
brew tap TobiasPrt/bear-bridge https://github.com/TobiasPrt/bear-bridge
brew install TobiasPrt/bear-bridge/bear-bridge
```

### 3. Set it up

Click Start in the app, or run this in the Terminal:

```sh
bear-bridge setup
```

<p align="center">
  <img src="docs/assets/setup.svg" alt="A run of bear-bridge setup with made-up values. It checks the Mac, lets you sign in with Cloudflare, asks for an address such as bear.yourname.workers.dev, an email address and the days until the next sign-in, sets everything up, tests it and ends with the address." width="860">
</p>

It goes through four things:

1. **Sign in with Cloudflare.** Your browser opens, you pick your account and click on Authorize. Setup uses this access once, gives it back at the end and stores nothing.
2. **An address for your notes.** Take a free one, such as `bear.yourname.workers.dev`, or one on your own domain at Cloudflare, such as `bear.example.com`. If your account has no name for free addresses yet, setup suggests one that is free, and you can type another. Any name you like works.
3. **Your email address.** Nobody else may sign in.
4. **Days until you have to sign in again**, from 1 to 365. The default is 30.

If Zero Trust, Cloudflare's login service, is not switched on yet, setup opens the page for it:

1. Click **Get started**.
2. Choose the **Free** plan with **Select plan**.
3. Add a way to pay. Cloudflare charges nothing.
4. Click **Continue to Zero Trust**.

Setup also gives Cloudflare's login page the look of bear-bridge. All applications in your account share this page, so setup leaves it alone if you designed it yourself.

`bear-bridge check` tells you before the setup whether your Mac is ready. Look yourself whether Bear Pro and iCloud sync are on, because macOS protects Bear's settings. You do not have to look for the app lock: while it is on, Bear lets nobody read your notes, so bear-bridge notices it.

<details>
<summary><strong>Let bear-bridge look at Bear's settings, in the Terminal</strong></summary>

<br>

The app never looks there. It tells you where to find the two settings. In the Terminal, you can let bear-bridge look: run `bear-bridge check --bear-settings`. Your Mac then wants your permission for the Terminal app. Up to macOS 26 it asks whether Terminal may access data from other apps. macOS 27 blocks it first. Open System Settings, Privacy & Security, Files & Folders, and switch on both lines for Bear under Terminal.

This permission covers everything in Bear's folders. bear-bridge reads only these two settings, and the app lock when Bear cannot be read. It changes nothing there. Everything else works without it.

</details>

<details>
<summary><strong>Use an API token instead of signing in</strong></summary>

<br>

Choose the second way when setup asks how to connect. It opens [the right page](https://dash.cloudflare.com/profile/api-tokens). Create a custom token there with exactly these permissions:

| Scope | Permission | Access | What for |
| --- | --- | --- | --- |
| Account | Workers Scripts | Edit | the front door and its free address |
| Account | Connectivity Directory | Admin | the private line to your Mac |
| Account | Cloudflare Tunnel | Edit | the tunnel that your Mac opens |
| Account | Access: Apps and Policies | Edit | the login, and who may pass |
| Account | Access: Organizations, Identity Providers, and Groups | Edit | the login with a code by email, and the look of its page |
| Account | Access: Service Tokens | Edit | the test at the end, and your bots |
| Account | Account Settings | Read | find your account |
| Zone | Zone | Read | find your domain |
| Zone | DNS | Edit | an address on your domain |
| Zone | Workers Routes | Edit | an address on your domain |
| Zone | Transform Rules | Edit | keep that address out of search engines |

Limit it to your account and your domain. Without a domain, leave out the four lines with "Zone". Under "Token expiration", pick **7 days**. Do not set a start date: a token that starts in the future is rejected.

You can delete the token after the setup.

</details>

### 4. Connect an agent

Setup ends with your address. Give it to your agents as shown in the next section.

### 5. Write your rules

Open the note "Agent guide" in Bear. Setup makes it, or uses the oldest one if you already have a note with this title. Write how to tag, where things go and what to leave alone. Keep it below 2,000 characters, because some agents cut off the rest.

## Connect Claude, ChatGPT, Gemini or Grok to Bear

Give your assistant your address, such as `https://bear.yourname.workers.dev/mcp`, as a custom connector or MCP server. Its maker's guide shows where. Choose OAuth if it asks. The first time, you get a code by email and enter it. After that, access renews itself until your sign-in period ends.

| Assistant | Maker's guide | Tested and working |
| --- | --- | :---: |
| Claude (web, desktop, phone) | [Custom connectors](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp) | ✅ |
| Claude Code | [MCP in Claude Code](https://code.claude.com/docs/en/mcp) | ✅ |
| Grok Bot | [Connect apps](https://docs.grok.com/grok-bot/computer-and-apps) | ✅ |
| Grok (web, phone) | [Connectors](https://docs.grok.com/grok/connectors) | |
| ChatGPT | [Custom MCP servers](https://help.openai.com/en/articles/12584461) | |
| ChatGPT dots | [Dots](https://learn.chatgpt.com/docs/dots) | |
| Codex | [MCP in Codex](https://developers.openai.com/codex/mcp) | |
| Gemini | [Custom apps](https://support.google.com/gemini/answer/17209137), after [one extra step](#which-apps-may-sign-in) | |
| Gemini CLI | [MCP servers](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md) | |
| Google Antigravity | [MCP](https://antigravity.google/docs/mcp) | |
| Perplexity | [Custom connectors](https://www.perplexity.ai/help-center/en/articles/13915507-adding-custom-remote-connectors) | |
| Cursor | [MCP](https://cursor.com/docs/mcp) | |
| VS Code with Copilot | [MCP servers](https://code.visualstudio.com/docs/agent-customization/mcp-servers) | |
| Le Chat (Mistral Vibe) | [MCP connectors](https://docs.mistral.ai/le-chat/knowledge-integrations/connectors/mcp-connectors) | Cannot connect yet |

**Did one without a ✅ work for you, or is your assistant missing?** [Tell us](https://github.com/TobiasPrt/bear-bridge/issues), and we will add it.

### Bots that run without you

A bot that runs with nobody there to enter a code needs a token. In the app, open Bots and click Add bot. Or run `bear-bridge token add my-bot` on the Mac. Give the bot what it shows.

<details>
<summary><strong>How tokens work</strong></summary>

<br>

`bear-bridge token add my-bot` shows an address and two HTTP headers, `CF-Access-Client-Id` and `CF-Access-Client-Secret`, that the bot has to send. The secret is shown once and is valid for a year. `bear-bridge token remove my-bot` shuts the bot out again, and `bear-bridge token list` shows your bots and until when they may come in.

To add or remove a bot, you sign in with Cloudflare again. If you use an API token instead, it needs these permissions:

| Scope | Permission | Access |
| --- | --- | --- |
| Account | Access: Apps and Policies | Edit |
| Account | Access: Service Tokens | Edit |

</details>

### Which apps may sign in

<details>
<summary><strong>The list, and how to add an app</strong></summary>

<br>

After you sign in, Cloudflare sends you back to the app, but only to addresses on a list. Apps on your own computer (`localhost`) are always allowed. Setup adds these:

| App | Return address |
| --- | --- |
| Claude | `https://claude.ai/api/mcp/auth_callback`<br>`https://claude.com/api/mcp/auth_callback` |
| Grok | `https://grok.com/connectors-oauth-exchange-code/` |
| ChatGPT | `https://chatgpt.com/connector_platform_oauth_redirect`<br>`https://chatgpt.com/connector/oauth/*` |
| Antigravity | `https://antigravity.google/oauth-callback`<br>`https://antigravity.google.com/oauth/callback` |
| Perplexity | `https://www.perplexity.ai/rest/connections/oauth_callback`<br>`https://enterprise.perplexity.ai/rest/connections/oauth_callback` |
| Cursor | `https://www.cursor.com/agents/mcp/oauth/callback` |
| VS Code | `https://vscode.dev/redirect` |

Did you install a version before 0.2.0? Run `bear-bridge setup` once more to get the new ones.

For another app, add its return address in the Cloudflare dashboard: open the Access application "bear-bridge …" and look under Managed OAuth. Setup keeps what you add there.

Gemini needs this. Add `https://oauth-redirect.googleusercontent.com/r/*` and `https://oauth-redirect.googleusercontent.com/a/*`. Setup does not add them, because other developers who use Google's service can get addresses there too.

</details>

## The app

Your notes stay online when the app is closed: small programs in the background do the work, and they start with your Mac. You can move the app. Open it again to see whether everything works, to connect another assistant, or to add and remove bots.

- **Update.** The app says when there is a newer version, and opens its page. Download it, replace the app in Applications and open it once. It then updates the programs in the background.
- **You used Homebrew before.** Open the app and click "Use this app". Your address, answers, bots and the saved versions of notes stay. Both never run at the same time. Afterwards you can remove the old one with `brew uninstall bear-bridge`. If you click "Leave it alone", nothing changes.
- **Remove it.** Click Remove in the app first. That takes everything away from your Mac and from Cloudflare. Then put the app in the Bin. If you only put it in the Bin, your notes stay online.

## Everyday commands

The app needs none of these. They are for the Terminal.

```sh
# Check everything and see what to fix
bear-bridge doctor

# Change an answer, or fix things
bear-bridge setup

# Let a bot in, or shut it out
bear-bridge token add my-bot
bear-bridge token remove my-bot
bear-bridge token list

# Restart everything
bear-bridge restart

# Update to the newest version
brew update && brew upgrade bear-bridge
bear-bridge restart

# Take it away again
bear-bridge remove
```

`bear-bridge doctor --cloudflare` also compares the settings at Cloudflare. For that you sign in, or use an API token with the permissions of setup; Read is enough everywhere. `bear-bridge jobs` shows which version runs in the background, and `bear-bridge take-over` lets this one do it, for example after you used the app. `bear-bridge version` shows the version, and `bear-bridge help` lists all commands. With `--dir` and a full path before the command, bear-bridge uses another folder for its settings and history. Programs can run the commands too, such as `bear-bridge setup --json`: [docs/json.md](docs/json.md) explains how.

### Update from version 0.2.1 or older

After the update, everything works as before. Nothing changes at Cloudflare until you run `bear-bridge setup` again. Then your address moves behind the new front door, and the tunnel no longer has an address of its own.

Your address, your answers, your bots, the connections of your assistants and the undo history stay. If the new way does not work in your network, setup goes back to the old one and says why.

### Undo a change

Ask the agent: "Show me the history of this note and restore the version from this morning." A restore can be undone too.

Undo does not cover:

- changes that you make in Bear yourself
- notes that you delete from Bear's trash
- the files of attachments, which is why agents cannot remove them

If a version cannot be saved, the change is refused.

### Hide notes

Tag a note `#private`, and agents cannot see the note, its tag or its saved versions. `#private/anything` works too. **Until you tag something, agents can read every note that is not locked.**

To show agents only some notes, add this to `~/Library/Application Support/bear-bridge/config.json`. It takes effect at once:

```json
"only_tags": ["agents"]
```

`exclude_tags` in the same file holds the tags that hide a note. Agents still get the text of the Agent guide when it has none of the `only_tags`. A tag in `exclude_tags` hides the guide too, and agents get a built-in text instead.

<details>
<summary><strong>Everything in config.json</strong></summary>

<br>

You can edit these:

| Key | What it is |
| --- | --- |
| `exclude_tags` | Tags that hide a note. Without this key it is `private`. An empty list hides nothing but locked notes. |
| `only_tags` | When it is not empty, agents see only notes with one of these tags. |
| `bearcli` | The path of Bear's command line tool, when Bear is not in the Applications folder. |

The others are written by `bear-bridge setup` and `bear-bridge token`. Use these commands to change them:

| Key | What it is |
| --- | --- |
| `host` | The address of your notes |
| `allowed_emails` | Who may sign in |
| `session_days` | Days until you have to sign in again |
| `service_tokens` | Your bots, without their secrets |
| `guide_note_id` | The note "Agent guide" |
| `listen`, `tunnel_metrics` | The two ports inside your Mac |
| `team_domain`, `audience` | What bear-bridge checks a login against |
| `cloudflare` | The ids and names of what setup created at Cloudflare |

An unknown key is an error, so that a typing mistake cannot switch off a protection.

</details>

## Security and privacy

No port of your Mac is open to the internet. Cloudflare asks for the login, and bear-bridge checks every request again on your Mac.

Please read the risks before you start:

- **The address is not a secret.** Anyone can find it, but without your login it only shows Cloudflare's sign-in. On your own domain it also tells search engines to stay away. Cloudflare's login page at a free address does not do that.
- **Agents can read a lot.** What an agent reads goes to its provider. Hide what must not leave.
- **Agents can be tricked.** Text in a note or on a web page can talk an agent into leaking or changing notes. Undo brings notes back, but it cannot undo a leak.
- **Your mailbox is the key.** Who can read your email can sign in.
- **Approve only what you started.** If a sign-in page for your notes appears and you did not just connect an app, close it.
- **Cloudflare can see the traffic.** It decrypts and forwards it.
- **A bot's secret is a password** for all notes that are not hidden. Remove the token if it leaks.
- **The history keeps old text**, also after you delete a note in Bear. It is stored on your Mac as plain text.
- **Bear can change.** An update of Bear can break this until bear-bridge is updated. `bear-bridge doctor` tells you.

[SECURITY.md](SECURITY.md) explains how the protection works, what is stored where, and how to report a problem.

## Common questions

### How do I connect ChatGPT to my Bear notes?

Set up bear-bridge on a Mac that is always on. Then add your address, such as `https://bear.yourname.workers.dev/mcp`, as a custom MCP server in ChatGPT on the web. [OpenAI's guide](https://help.openai.com/en/articles/12584461) shows where. This is not tested with bear-bridge yet, and your ChatGPT plan has to allow custom servers.

### Can Gemini read my Bear notes?

Yes, according to Google's documentation: Gemini can use your own MCP server as a custom app. You first have to [allow Gemini's sign-in addresses](#which-apps-may-sign-in) at Cloudflare. For now Google offers that only in the US and in English. Gemini CLI and Google Antigravity can connect too. None of them is tested with bear-bridge yet.

### Do my notes leave my Mac?

Your notes stay in Bear, and bear-bridge stores nothing outside your Mac. But what an assistant reads does leave it: it passes through Cloudflare and goes to the company behind the assistant. Hide the notes that must not leave with the tag `#private`.

### Bear has its own MCP server. Why do I need this?

Bear's own server works only for assistants on the same Mac. You don't need bear-bridge if you only use those. You need it for your phone, for assistants on the web, and for bots that run elsewhere. bear-bridge adds the way in, the login and undo.

### Can I use Bear as a second brain for my AI assistants?

Yes. Keep what they should know in Bear: projects, decisions, people, how you like things done. Every assistant you connect can look up what it needs there and write new notes. You may know the idea as personal knowledge management or as a shared context layer. It also makes context management simple: you read, correct or delete what your assistants know in a normal notes app.

### Is this an alternative to Obsidian?

Not by itself: bear-bridge is not a notes app, and it does not work with Obsidian. It fits if you use Bear, or if you want a second brain in Bear that your assistants can reach. Obsidian keeps notes as Markdown files in a folder and also runs on Windows, Linux and Android. If you want that, stay with it and look for a tool made for Obsidian. If you want to switch, Bear can [import an Obsidian vault](https://bear.app/faq/migrate-from-obsidian/).

### What does it cost?

bear-bridge is free. You need Bear Pro and a Mac that stays on. Cloudflare's free plan is enough, and so is its free address. Your assistant may need a paid plan.

## Problems

Run `bear-bridge doctor` first. It finds most problems and says what to do.

If you are stuck, write to bear-bridge@grzzly-enterprises.com or [open an issue](https://github.com/TobiasPrt/bear-bridge/issues). In the app, click "Get help" or "Need help?": it fills in the message for you, and you send it.

<details>
<summary><strong>The sign-in with Cloudflare does not work</strong></summary>

<br>

- Sign in with an administrator of the Cloudflare account. Others may not create what setup needs.
- The browser has to run on the same Mac, because it comes back to port 8976 there. If another program uses that port, close it.
- If it still fails, choose the [API token](#3-set-it-up) instead. Under "Token expiration", pick **7 days** and enter no dates by hand. Check that all permissions are there, and copy the whole token. It stays invisible when you paste it.

</details>

<details>
<summary><strong>The private line does not connect</strong></summary>

<br>

Your network has to allow outgoing UDP traffic to port 7844. Some companies and hotels block it. Then bear-bridge works only in another network. An address that was set up with version 0.2.1 or older goes back to its old way, which also works without it.

</details>

<details>
<summary><strong>Another program uses the same port</strong></summary>

<br>

bear-bridge uses the ports 8377 and 8378, inside your Mac only. If another program has one of them, `bear-bridge setup` moves to the next free port. If `doctor` reports a port later, run `setup` again.

</details>

<details>
<summary><strong>The address does not answer right after setup</strong></summary>

<br>

Wait two minutes, then run `bear-bridge doctor`. A new address can take a moment, above all the first free address of an account.

</details>

<details>
<summary><strong>Setup wants an address one level below my domain. Why?</strong></summary>

<br>

Cloudflare's free certificate covers `bear.example.com`, but not `notes.bear.example.com`. The domain itself, `example.com`, is not possible either.

</details>

<details>
<summary><strong>Setup says that something else uses my address</strong></summary>

<br>

bear-bridge never changes anything at Cloudflare that it did not create. Choose another word for the address, or delete the old entry in the Cloudflare dashboard.

</details>

<details>
<summary><strong>Homebrew refuses to install it</strong></summary>

<br>

Use the full name, `brew install TobiasPrt/bear-bridge/bear-bridge`. It tells Homebrew that you trust this formula. If that is not enough, run:

```sh
brew trust --formula TobiasPrt/bear-bridge/bear-bridge
```

</details>

<details>
<summary><strong>An agent does not find a note, or sees an old version</strong></summary>

<br>

- Look for a `#private` tag, a lock on the note, or `only_tags` in the settings.
- Bear syncs only while it is open. bear-bridge starts it again when it is closed, but the Mac must be awake and you must be logged in.
- Check in Bear's settings that iCloud sync is on.

</details>

<details>
<summary><strong>Can a second person use it?</strong></summary>

<br>

Setup lets one email address in. For a second person, set up bear-bridge on their own Mac with their own notes.

</details>

<details>
<summary><strong>Where are the logs, and what is in them?</strong></summary>

<br>

In `~/Library/Application Support/bear-bridge/logs/bridge.log`. Each line has the caller, the tool, the note's id, the time and the result. There is never note text, a title, a token or an email address in it.

</details>

<details>
<summary><strong>How do I erase the undo history?</strong></summary>

<br>

Delete the folder `~/Library/Application Support/bear-bridge/history` and run `bear-bridge restart`.

</details>

<details>
<summary><strong>How do I remove bear-bridge?</strong></summary>

<br>

```sh
bear-bridge remove
brew uninstall bear-bridge
```

The first command asks what should go, and then removes the background jobs, the settings, and the address, the login and the bots at Cloudflare. It keeps the saved versions of your notes unless you choose otherwise. Your notes in Bear stay in any case.

With the app: open it, click "Remove" at the top, then "Remove…". This also deletes the saved versions. Then put the app in the Bin.

Is the program gone already? Then do it by hand:

```sh
for job in server tunnel bear; do
  launchctl bootout gui/$(id -u)/bear-bridge.$job
  rm ~/Library/LaunchAgents/bear-bridge.$job.plist
done
```

Delete `~/Library/Application Support/bear-bridge`. That also deletes the undo history. In the Cloudflare dashboard, delete the Worker and the DNS record of your address first. Then delete the VPC service, the tunnel, the Access application and the service tokens whose names start with "bear-bridge", and the response header rule for your address.

</details>

## Contributing

Bug reports, ideas and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) shows how to build it and how to test without a Cloudflare account. What changed in each version is in the [changelog](CHANGELOG.md).

## License

[MIT](LICENSE)

Made by [Tobias](https://tobiaspoertner.com). The names of Bear and of the other apps and companies here belong to their owners. Use it at your own risk.
