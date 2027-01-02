# Run bear-bridge from another program

Add `--json` to a command, such as `bear-bridge setup --json`. It does the same steps as in the terminal, but talks in JSON: one object per line, in UTF-8. The command writes events to its standard output and reads answers from its standard input.

`bear_pro` and `icloud` are in Bear's own settings, which macOS protects. Only with `bear-bridge check --bear-settings --json`, and the same for `setup` and `doctor`, they are read. Explain to the person first what macOS will ask. Without the option, macOS asks nothing. The Mac app never uses it.

`bear_lock` needs no option. While Bear's app lock is on, Bear refuses everything, so the lock is off (`done`) when the notes can be read. It is `failed` when Bear says that the lock is on, and `unknown` when Bear cannot be read for another reason. Only then the option looks for the lock in Bear's settings too.

It works with `check`, `setup`, `doctor`, `doctor --cloudflare`, `token add`, `token remove <name>`, `token list`, `restart`, `remove`, `jobs`, `take-over` and `keep-bear`. The Mac app uses nothing else.

The texts are for people and can change. Use `id`, `state`, `kind` and `code` in a program. Ignore events and fields that you do not know: new ones may be added. What is here changes only together with the number in `protocol`.

## Events

Every event has the field `event`.

| Event | Fields | Meaning |
| --- | --- | --- |
| `start` | `command`, `version`, `protocol` (1) | The first event. `setup` adds `again`: there is a setup already. `check` adds `installed`, `remove` adds `host`. |
| `step` | `id`, `number`, `of`, `text` | A new step begins. Only in `setup`: `mac`, `cloudflare`, `choices`, `install`, `test`. |
| `check` | `id`, `state`, `text` | The state of one thing. The same `id` comes again when the state changes. |
| `open` | `id`, `url` | Open this page in the browser. The command does not do it. |
| `question` | `id`, `kind`, `text`, `preset` | The command waits for an answer. |
| `checked` | `id`, `value`, `ok`, `error`, `unsure` | The reply to a `check` message. `unsure` means that the value can be used, but nobody could confirm it: do not call it available. |
| `end` | `ok`, `result` or `error` | The last event. When `ok` is false, the exit status is 1. |

States of a check: `running`, `done`, `warning` (works, but look at it), `failed`, and `unknown` (bear-bridge cannot find out, so ask the person). A failed one can have `error` and `fix`, which says what to do, and `do`, the command that repairs it: `setup` or `restart`. An `unknown` one has `reason`: `not_asked` (bear-bridge has not looked), `refused` (macOS did not let it look) or `missing` (there is no answer), and `fix`, which says where the person can look.

```json
{"event":"check","id":"line","state":"running","text":"Private line to this Mac"}
{"event":"check","id":"line","state":"done","text":"Private line to this Mac: set up"}
```

## Answers

Answer a question with its `id`:

```json
{"id":"email","answer":"owner@example.com"}
```

An empty answer means the `preset`. If the answer is not right, the same question comes again with `error`.

| Message | Meaning |
| --- | --- |
| `{"id":"…","answer":"…"}` | The answer: a text, a number, or true and false for `yes` and `no`. |
| `{"id":"…","check":"…"}` | Only look whether this would be right, for example while somebody types. The reply is `checked`, and the question stays open. |
| `{"id":"…","again":true}` | Look again at what the question offers, for example after the person added a domain. The question then comes again. Only when it has `"again":true`. |
| `{"id":"…","back":true}` | Back to the question before. Only when the question has `"back":true`. |
| `{"cancel":true}` | Stop the command at this question. During `sign_in`, it stops waiting for the browser and asks again how to connect. |

Kinds of questions:

| Kind | Answer |
| --- | --- |
| `text` | A text |
| `secret` | A text that must not be shown or saved |
| `choice` | The `value` of one of the `options`. Each has `value` and `text`. |
| `continue` | Nothing. Send the `id` when the person is ready: `{"id":"…"}` |
| `address` | The whole address, such as `bear.yourname.workers.dev`. `subdomain` is the account's name for free addresses; when it is empty, the person picks it, and it becomes part of the address. `domains` are the person's own domains. While `subdomain` is empty, `suggestion` is a made-up name that was free, for the field of a new one. When a name turned out to be taken while it was created, `taken` is that name, `error` says so, and `suggestion` is another one. |

## Questions of setup

They come in this order. Those marked with * come only when they are needed.

| Id | Kind | What it is about |
| --- | --- | --- |
| `bear_installed`* | `continue` | Bear is missing |
| `bear_readable`* | `continue` | Bear's app lock is on, or Bear is too old. The check `bear_lock` says more. |
| `bear_settings`* | `continue` | Bear Pro or sync is off. The first time it also comes when bear-bridge does not know. The checks before it say which. The person can go on without a change. |
| `sign_in` | `choice` | `browser` or `token`. After `browser`, an `open` event with the page follows. |
| `api_token`* | `secret` | After `token`. `permissions` lists what it needs. |
| `account`* | `choice` | There are several Cloudflare accounts |
| `zero_trust`* | `continue` | Zero Trust is not switched on. An `open` event with the page comes before it. |
| `address` | `address` | The address |
| `take_over`* | `choice` | The address belongs to an earlier bear-bridge: `yes` or `no` |
| `email` | `text` | Who may sign in |
| `session_days` | `text` | Days until the next sign-in, from 1 to 365 |
| `conflict`* | `continue` | Something else took the address meanwhile |

`token add` asks for the name with `bot`, unless it is in the command. `remove` asks `remove`: `nothing`, `keep_history` or `everything`. `setup`, `token add`, `token remove`, `remove` and `doctor --cloudflare` ask `sign_in`.

## Checks

| Command | Ids |
| --- | --- |
| `check` | `bear_installed`, `bear_readable`, `bear_lock`, `bear_pro`, `icloud`, `awake`, `cloudflared` |
| `setup` | `bear_installed`, `bear_readable`, `bear_lock`, `bear_pro`, `icloud`, `awake`, `cloudflared`, `sign_in`, `account`, `zero_trust`, `address`, `line`, `login`, `guide`, `start`, `door`, `local`, `line_test`, `public`, `way`; sometimes `ports`, `history`, `policy`, `bot`, `login_design`, `old_way` |
| `doctor` | `settings`, `secrets`, `history`, `old_history`, `job_bear`, `job_server`, `job_tunnel`, `local`, `awake`, `bear_installed`, `bear_running`, `bear_lock`, `bear_pro`, `icloud`, `bear_readable`, `bear_new`, `guide`, `line`, `keys`, `login`, `update`, `bot` |
| `doctor --cloudflare` | also `sign_in`, `cf_pin`, `cf_login`, `cf_owner`, `cf_bot`, `cf_line`, `cf_noindex`, `cf_door`, `cf_address` |
| `token add`, `token remove` | `sign_in`, `account`, `token`, `bridge` |
| `restart` | `job_bear`, `job_server`, `job_tunnel` |
| `take-over` | `jobs` |
| `remove` | `sign_in`, `account`, `jobs`, `cloudflare`, `files`, `history` |

## Results

| Command | `result` |
| --- | --- |
| `setup` | `address`, and `works`: false means that it is installed but does not answer yet |
| `doctor` | `address`, and `update`: true means that running `setup` again brings something new |
| `jobs` | `installed`, `address`, `version`, `by`: who installed what runs now (`app`, `homebrew` or `other`), and `same`: it is the version of this program |
| `take-over` | `version` |
| `token add` | `name`, `address`, `client_id`, `client_secret`, `expires`. The secret comes only this once: show it, and do not save it. |
| `token list` | `address` and `bots`, each with `name`, `expires` and `ends_soon` |
| `token remove` | `name` |
| `remove` | `history`: the folder with the saved versions, when it is still there |

Codes of an error: `stopped`, `problems` (see the failed checks), `not_installed`, `not_allowed` (Cloudflare refused it), `sign_in_port`, `moved_back` (an address from before version 1.0 could not be moved and works as before), and `error` for everything else.

## Stop a command

Close its standard input, and it stops at the next question. To stop it at once, send it SIGTERM. It then gives back its access to Cloudflare and ends with status 130, without an `end` event. `setup` and `remove` can always be run again and go on where they stopped.
