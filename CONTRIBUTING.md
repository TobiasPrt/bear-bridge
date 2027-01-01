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

The stand-in also brings a Bear with made-up notes:

```sh
go run ./scripts/standin
```

It prints the variables. Set them in another window and run the commands there. `--new-account` makes an account without anything in it, `--no-tunnel` a network that blocks the private line, and `--slow 5` an address that needs a moment. Run `bear-bridge remove` before you end the stand-in.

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
5. Merge. GitHub runs the tests, then creates the tag and the release. This takes a few minutes. Until then, Homebrew cannot install the new version.

Never create a tag or a release by hand. If the job fails, run it again: it does only what is missing.

The job signs the tag with an SSH key, so that GitHub shows it as "Verified". Each run on `main` tries the key, also when there is nothing to release. To replace it, the owner makes a new key with `ssh-keygen -t ed25519 -N "" -f release-key`, adds `release-key.pub` to the GitHub account as a "Signing Key", puts the content of `release-key` into the secret `RELEASE_SIGNING_KEY` of the environment "release", and deletes both files. The old public key stays on the account, because older tags are signed with it.

The notes are for users. They look like this:

```markdown
v1.2.3: What matters most, in a few words

## What is new

- **A few bold words.** What changed, and what users have of it.

## How to upgrade

Only if this version needs more than the usual commands. Otherwise leave this part out.
```

The commands to upgrade and install, and the link to all changes, are added by themselves.

The lettering in the pictures is Inter and JetBrains Mono, both under the SIL Open Font License, turned into outlines.
