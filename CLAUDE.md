# Working on bear-bridge

Read [CONTRIBUTING.md](CONTRIBUTING.md) first: how to build and test, where things are, and the rules for pull requests. These are the ones that are easy to miss.

## Every change

- Run `gofmt -l .`, `go vet ./...` and `go test -race ./...`.
- What users notice goes into README.md, and into CHANGELOG.md under `## [Unreleased]`, in the same pull request. Add that heading at the top if it is missing.
- `docs_test.go` compares the README and SECURITY.md with the code. When it fails, change the text, not the test.
- The tests cannot see everything. If you change what `setup` asks or shows, look at the steps in the README and at the picture `docs/assets/setup.svg`.
- Text for users is plain and short.
- No note text, tokens, real addresses or email addresses in the repository. Examples use `bear.example.com`.
- A bear-bridge installed on the Mac you work on may be in real use. Do not run `setup`, `restart` or `token` to try something: the tests have stand-ins.

## Release a version

Only when you are asked to. In one pull request:

1. Write the new version in `Formula/bear-bridge.rb`.
2. In CHANGELOG.md, rename "Unreleased" to the version and today's date, and add its link at the end.
3. Write `docs/releases/vX.Y.Z.md`. CONTRIBUTING.md shows the format under "Releasing".

After the merge, GitHub signs the Mac app and creates the tag and the release with it. Never create, move or delete a tag or a release by hand.
