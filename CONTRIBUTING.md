# Contributing

Thank you for helping. bear-bridge is a spare-time project, so an answer can take a while.

## Report a bug or suggest something

Open an [issue](https://github.com/TobiasPrt/bear-bridge/issues/new/choose). For a bug, run `bear-bridge doctor` and paste what it says.

Never post note text, tokens, your address or your email address. For a security problem, follow [SECURITY.md](SECURITY.md) instead of opening an issue.

## Build and test

You need a Mac and the Go version named in [go.mod](go.mod).

```sh
go build ./cmd/bear-bridge
gofmt -l .
go vet ./...
go test -race ./...
node --test worker/*.test.mjs
```

The last one tests the front door and needs Node 22 or newer, but no packages. `gofmt` must print nothing. The tests use stand-ins for Bear, Cloudflare and the background jobs. They need no account, and they do not touch an installed bear-bridge.

### Build and test the Mac app

You need Xcode or its command line tools, with Swift 5.10 or newer. You do not open Xcode.

```sh
swift test --package-path app
app/build.sh
```

The script puts `bear-bridge.app` and `Bear-Bridge.dmg` into `dist`, for Apple silicon and Intel. It builds bear-bridge, downloads cloudflared once, compares its checksum, and puts both into the app. While you work on the app, `app/build.sh --native --no-dmg` is faster. `--version 9.9.9` gives it another version.

This app is signed for your own Mac only. GitHub signs the one that others download, see "Releasing". Every script in `app` explains itself at the top.

The window of the disk image is ready in `app/disk-image`, and `app/pack.sh` only copies it. To change the text, the bear or the arrow, edit `background.swift` and run `swift app/disk-image/background.swift`. To change the size of the window or the places of the icons, edit `layout.py` and run it as it says at the top. Commit the new `background.tiff` or `DS_Store`, and look at the window in light and dark mode.

To update cloudflared, change its version and the two checksums at the top of `app/build.sh`. The script stops when cloudflared needs a newer macOS than the app.

The app knows nothing about Bear or Cloudflare. It runs bear-bridge with `--json`, and shows what it says. If a screen needs more, add it there, with a test and a line in [docs/json.md](docs/json.md).

### See the commands without an account

This runs the real dialogs in your terminal, with the same stand-ins:

```sh
go test -c -o /tmp/demo ./internal/setup
BEAR_DEMO=setup /tmp/demo -test.run TestDemo
```

Other values are `check`, `upgrade`, `doctor`, `problems`, `token`, `restart` and `remove`. The sign-in works by itself. The API token is `made-up-api-token`.

### Run a complete test setup next to a real one

With these variables, bear-bridge uses names, a folder and ports of its own, on the Mac and at Cloudflare. It does not touch an installed bear-bridge:

| Variable | What it is |
| --- | --- |
| `BEAR_BRIDGE_TEST` | A name, such as `demo`. Everything is then called `bear-bridge-test-demo`. |
| `BEAR_BRIDGE_TEST_PORT` | The first of two ports. Without it, 18377. |
| `BEAR_BRIDGE_TEST_CLOUDFLARE` | A stand-in for Cloudflare on this Mac. Without it, the real Cloudflare is used. |
| `BEAR_BRIDGE_TEST_CLOUDFLARED` | A stand-in for the tunnel program. |
| `BEAR_BRIDGE_TEST_MAC` | A folder with a stand-in for Bear, its settings and the browser. Without it, those of this Mac are used. |

The stand-in also brings a Bear with made-up notes:

```sh
go run ./scripts/standin
```

It prints the variables. Set them in another window and run the commands there. `--new-account` makes an account without anything in it, `--no-tunnel` a network that blocks the private line, and `--slow 5` an address that needs a moment. Run `bear-bridge remove` before you end the stand-in.

To try the app with it, give the app the same variables:

```sh
open -n --env BEAR_BRIDGE_TEST=demo --env BEAR_BRIDGE_TEST_CLOUDFLARE=http://127.0.0.1:18376 dist/bear-bridge.app
```

Add one `--env` for each line that the stand-in prints. In the end, click "Remove" in the app.

While the stand-in runs, you can make things go wrong, to see each screen:

```sh
curl -X POST 'http://127.0.0.1:18376/standin?bear=closed&sleep=on'
```

| Switch | What it does |
| --- | --- |
| `bear=fine`, `closed` or `missing` | Bear runs, is closed, or is not installed |
| `lock=on`, `pro=off`, `sync=off` | Bear's settings; `unknown` is as if Bear does not say |
| `sleep=on` | this Mac may sleep |
| `login=off`, `accounts=two`, `domain=off`, `name=off` | what the Cloudflare account has |
| `tunnel=off` | the private line is down |
| `permission=off` | the sign-in may not create the front door |
| `refuse=POST /accounts` | Cloudflare refuses what contains this; empty ends it |
| `wait=500`, `slow=5` | each answer takes 500 ms; the address needs a moment |
| `release=9.0.0` | GitHub has this version |
| `browser=off` | the sign-in page does not open by itself |

### Test with the real Bear

```sh
BEAR_LIVE=1 go test -count=1 -v -run TestLive ./internal/bridge
```

This uses Bear on your Mac. It sees only notes tagged `#bridge-test`, makes a few of them and puts them in the trash.

## Where things are

| Folder | What is in it |
| --- | --- |
| `cmd/bear-bridge` | the command line |
| `internal/setup` | the commands, for people and for programs |
| `internal/ui` | how the commands look in a terminal and in a pipe |
| `internal/cloudflare` | the sign-in, and everything that setup creates at Cloudflare |
| `worker` | the front door, which runs at Cloudflare |
| `internal/access` | checks who sends a request |
| `internal/bridge` | decides what an agent may do, and the undo tools |
| `internal/bear` | talks to Bear |
| `internal/history` | the saved versions |
| `internal/config` | the settings file |
| `internal/logfile` | the log |
| `app` | the Mac app, and how it is built and signed |
| `deploy` | the background jobs |
| `docs/json.md` | how programs talk to the commands |
| `docs/releases` | what is new in each version |
| `scripts/standin` | a made-up Cloudflare and Bear, to try everything |
| `scripts/release` | publishes a new version on GitHub |

## Pull requests

- Keep a pull request to one change, and add a test for it.
- Agents may only use tools and arguments that are listed in `internal/bridge/rules.go`. If you add one, say in the pull request how its effect can be undone.
- Text for users is plain and short. Say what to do.
- What users notice goes into README.md, and into CHANGELOG.md under "Unreleased", in the same pull request. Add the heading `## [Unreleased]` at the top if it is missing.
- If you change a command, a setting, a sign-in address or a permission, a test tells you what to change in the README.
- Output must also work without colour and in a pipe. Use `internal/ui` instead of printing yourself.

## Releasing

Everything is in one pull request. For version 1.2.3:

1. In `Formula/bear-bridge.rb`, write `tag: "v1.2.3"`.
2. In `CHANGELOG.md`, rename `## [Unreleased]` to `## [1.2.3] - YYYY-MM-DD`. Add the link for the version at the end of the file.
3. Write `docs/releases/v1.2.3.md`, see below.
4. Run `go test ./...`. It says what is missing. `go run ./scripts/release` shows the text of the release and changes nothing. It asks GitHub what is there, so it needs the `gh` command, signed in.
5. Merge. GitHub runs the tests, signs the Mac app, lets Apple check it, and then creates the tag and the release with `Bear-Bridge.dmg`. This takes about half an hour. Until then, Homebrew cannot install the new version.

Never create a tag or a release by hand. If a job fails, there is no new release yet, and its log says what to do. Then run the failed jobs again: they do only what is missing. While a release is being prepared, it is a draft, which only the owner sees.

### Try the signing

Do this before a release, above all before the first one and after you replaced a secret:

```sh
gh workflow run ci.yml --ref main
```

GitHub then signs and checks the app on `main` exactly as for a release, but creates no tag and no release. Under Actions, the finished run has the file `signed`. Download it with the browser, unpack it and open the disk image: the Mac must not warn you. Everybody who is signed in to GitHub can download it for seven days.

### The certificate of the app

macOS opens an app from the internet without a warning only when its maker has signed it and Apple has checked it. For both, the environment "release" has these secrets. Only the job "sign" on `main` gets them, never a pull request.

| Secret | What it is |
| --- | --- |
| `APP_CERTIFICATE` | the Developer ID certificate with its private key, a .p12 file in base64 |
| `APP_CERTIFICATE_PASSWORD` | the password of this file |
| `NOTARY_KEY` | the key for App Store Connect, a .p8 file |
| `NOTARY_KEY_ID` | the Key ID of it |
| `NOTARY_ISSUER_ID` | the Issuer ID of the team |

Create the certificate. This needs a membership in the Apple Developer Program, and only its Account Holder can do it:

1. Open Keychain Access. In the menu Keychain Access, choose Certificate Assistant, "Request a Certificate From a Certificate Authority…". Enter your email address, choose "Saved to disk" and save the file.
2. Open [Certificates](https://developer.apple.com/account/resources/certificates/add) on developer.apple.com. Choose "Developer ID Application" and click Continue.
3. Choose **G2 Sub-CA**, and the file from step 1. Certificates of the older one end on February 1, 2027.
4. Download the certificate and double-click it.
5. In Keychain Access, choose "login" and "My Certificates". Right-click "Developer ID Application: …", choose Export, the format .p12, and a new, long password.

Create the key:

1. Open [Users and Access](https://appstoreconnect.apple.com/access/integrations/api) in App Store Connect, and there Integrations, App Store Connect API, Team Keys. The first time, the Account Holder has to click "Request Access".
2. Click "Generate API Key" or +. Call it `bear-bridge notarization` and choose the access **Developer**.
3. Download the key. This works only once. Leave the name of the file as it is, because it has the Key ID.
4. Copy the Issuer ID. It is above the list.

Save both on GitHub. The script tries them first and prints no secret:

```sh
app/secrets.sh ~/Downloads/certificate.p12 ~/Downloads/AuthKey_ABC123.p8
```

Put the two files and the password into your password manager, and delete the files. Then try the signing.

**When the certificate ends.** It is valid for one year. From 30 days before, the job "sign" warns you. Create a new one in the same way and run `app/secrets.sh` with the .p12 file only. Apps that are signed already still open. Do **not** revoke the old certificate: then the app no longer opens on any Mac. Revoke it only when somebody else has the private key.

**The key** does not end. To replace it, create a new one, run `app/secrets.sh` with the .p8 file only, try the signing, and then revoke the old key.

**Why a key and not an Apple Account with an app password?** The key can do only what the access "Developer" allows, and you can revoke it alone. An app password belongs to the account of a person and ends each time that person changes their password.

### The key for the tag

The job signs the tag with an SSH key, so that GitHub shows it as "Verified". Each run on `main` tries the key, also when there is nothing to release. To replace it, the owner makes a new key with `ssh-keygen -t ed25519 -N "" -f release-key`, adds `release-key.pub` to the GitHub account as a "Signing Key", puts the content of `release-key` into the secret `RELEASE_SIGNING_KEY` of the environment "release", and deletes both files. The old public key stays on the account, because older tags are signed with it.

### The notes

The notes are for users. They look like this:

```markdown
v1.2.3: What matters most, in a few words

## What is new

- **A few bold words.** What changed, and what users have of it.

## How to upgrade

Only if this version needs more than the usual commands. Otherwise leave this part out.
```

How to upgrade and install, with the app and with Homebrew, and the link to all changes are added by themselves.

The lettering in the pictures is Inter and JetBrains Mono, both under the SIL Open Font License, turned into outlines.
