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
```

`gofmt` must print nothing. The tests use stand-ins for Bear, Cloudflare and the background jobs. They need no account, and they do not touch an installed bear-bridge.

### See the commands without an account

This runs the real dialogs in your terminal, with the same stand-ins:

```sh
go test -c -o /tmp/demo ./internal/setup
BEAR_DEMO=setup /tmp/demo -test.run TestDemo
```

Other values are `doctor`, `problems`, `token` and `restart`. The API token is `made-up-api-token`.

### Test with the real Bear

```sh
BEAR_LIVE=1 go test -count=1 -v -run TestLive ./internal/bridge
```

This uses Bear on your Mac. It sees only notes tagged `#bridge-test`, makes a few of them and puts them in the trash.

## Where things are

| Folder | What is in it |
| --- | --- |
| `cmd/bear-bridge` | the command line |
| `internal/setup` | setup, doctor, token and restart |
| `internal/ui` | how the commands look in a terminal and in a pipe |
| `internal/cloudflare` | everything that setup creates at Cloudflare |
| `internal/access` | checks who sends a request |
| `internal/bridge` | decides what an agent may do, and the undo tools |
| `internal/bear` | talks to Bear |
| `internal/history` | the saved versions |
| `deploy` | the background jobs |

## Pull requests

- Keep a pull request to one change, and add a test for it.
- Agents may only use tools and arguments that are listed in `internal/bridge/rules.go`. If you add one, say in the pull request how its effect can be undone.
- Text for users is plain and short. Say what to do.
- Output must also work without colour and in a pipe. Use `internal/ui` instead of printing yourself.

The lettering in the pictures is Inter and JetBrains Mono, both under the SIL Open Font License, turned into outlines.
