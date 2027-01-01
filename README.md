<p align="center">
  <img src="docs/banner.jpg" alt="A rider with a lantern galloping through the night to spread the news" width="720">
</p>

<h1 align="center">affichaw</h1>

<p align="center"><b>"Affichaw?"</b> Stop refreshing PROGRES every hour.<br>
affichaw watches your <b>PROGRES (WebEtu)</b> account and notifies you the moment a teacher publishes a grade.</p>

---

## What it watches

| Event | Notification |
|---|---|
| Exam grade published (regular session) | `Graph Theory - Exam: 16/20` |
| Make-up (rattrapage) grade | `Analysis - Make-up exam: 11/20` |
| Continuous assessment (TD/TP) | `Networks - Continuous assessment: 14/20` |
| Semester average | `Semestre 5 - Average: 12.48/20` |
| Annual result / jury decision | `Annual report - Result: 12.48 Admis(e)` |
| A grade changed (after an appeal) | `...: 13/20 (was 11)` |

Subject names come from PROGRES as they are, usually in French.

On the first run affichaw records what is already published, so you only get alerts for **new** grades.

## Notifications

| Channel | Setup | Works when the laptop is off? |
|---|---|---|
| **Desktop** (macOS, Linux, Windows) | nothing | no |
| **ntfy** (recommended for your phone) | install the free [ntfy app](https://ntfy.sh), then scan the QR code affichaw prints, or tap "+" and enter the topic it gives you (e.g. `affichaw-k7m2-x9qp-4tdw`). No account. | yes, if affichaw runs on a server |
| **Telegram** | create a bot with [@BotFather](https://t.me/BotFather), paste its token | yes, if affichaw runs on a server |

The ntfy topic is a random name. Anyone who knows it can read it, so keep it to yourself, or turn off *show grades* during setup to only receive the subject name. `affichaw status` shows it again if you need it on a new phone.

On Xiaomi, Oppo, Realme or Samsung phones, turn off battery optimization for ntfy, otherwise notifications can arrive late.

## Install

### Download (no Go needed)

Copy the lines for your system into a terminal. They download the latest release and put the `affichaw` program in the current folder.

**macOS (Apple Silicon: M1, M2, M3...)**

```bash
curl -fsSL https://github.com/ademboukabes/affichaw/releases/latest/download/affichaw_darwin_arm64.tar.gz | tar xz affichaw
xattr -d com.apple.quarantine affichaw 2>/dev/null
sudo mv affichaw /usr/local/bin/
affichaw
```

**macOS (Intel)**: same, with `affichaw_darwin_amd64.tar.gz`.

The `xattr` line is needed once: the binary is not signed, so macOS would otherwise block it.

**Linux (x86-64)**

```bash
curl -fsSL https://github.com/ademboukabes/affichaw/releases/latest/download/affichaw_linux_amd64.tar.gz | tar xz affichaw
sudo mv affichaw /usr/local/bin/
affichaw
```

For ARM64 (Raspberry Pi...), use `affichaw_linux_arm64.tar.gz`.

**Windows**

Download [affichaw_windows_amd64.zip](https://github.com/ademboukabes/affichaw/releases/latest/download/affichaw_windows_amd64.zip), extract it, then run `affichaw.exe` from a terminal (PowerShell or Windows Terminal). If SmartScreen warns you, click *More info*, then *Run anyway*: the binary is not signed.

Each [release](https://github.com/ademboukabes/affichaw/releases/latest) also has a `checksums.txt` file to verify your download.

### With Go

```bash
go install github.com/ademboukabes/affichaw/cmd/affichaw@latest
```

## Usage

One command:

```bash
affichaw
```

The first time, it asks for your **student ID (matricule)** and **password**, checks them against PROGRES, sets up notifications, then starts watching. After that, `affichaw` starts watching right away.

| Command | What it does |
|---|---|
| `affichaw` | set up on first run, then watch |
| `affichaw install` | run in the background at every login (launchd on macOS, systemd on Linux) |
| `affichaw uninstall` | remove the background service |
| `affichaw status` | show whether affichaw is running, its last and next check, and the last new grades |
| `affichaw once` | check once and exit (for cron) |
| `affichaw test` | send a test notification |
| `affichaw setup` | redo the setup |
| `affichaw reset` | delete everything: config, history, stored password |

Example of `affichaw status`:

```
  Service        running (launchd, PID 4242)
  Student ID     202312345678
  Last check     14:32 (3 min ago), OK
  Next check     around 14:47 (in 12 min)
  Check every    ~15 min
  Notifications  desktop + ntfy
  Grades seen    12
  Last new       Graph Theory - Exam (yesterday 18:05)
```

### Sleep, shutdown and lost connection

- **Nothing is missed**: the last snapshot is saved on disk, so grades published while affichaw was stopped are notified at the next check.
- **Sleep**: affichaw checks as soon as the computer wakes up.
- **No internet**: it waits for the connection and checks as soon as it is back. If PROGRES itself is down, it retries less and less often (up to once an hour).
- **Shutdown**: with `affichaw install` it starts again at login. Otherwise, run `affichaw` again.
- **Wrong password** (changed on PROGRES): affichaw notifies you and stops for good instead of retrying, so your account does not get locked. Fix it with `affichaw setup`.

### Running on a server / Raspberry Pi

To get alerts on your phone while your laptop is off, run affichaw on any always-on machine. Run `affichaw setup` once in a terminal there, then:

```bash
AFFICHAW_PASSWORD='...' affichaw run
```

`AFFICHAW_PASSWORD` is only needed where there is no OS keychain.

## Testing without real grades

`demo/server` is a fake PROGRES where you publish grades yourself. It accepts any student ID and password. Use a separate config folder so your real setup is not touched:

```bash
go run ./demo/server &                              # fake PROGRES on 127.0.0.1:8765
export AFFICHAW_API_URL=http://127.0.0.1:8765 HOME=$(mktemp -d)
affichaw                                            # any ID/password, set up notifications, Ctrl+C
affichaw once                                       # baseline: nothing published yet
curl -X POST http://127.0.0.1:8765/publish          # a teacher publishes a grade
affichaw once                                       # you get the notification
```

`curl http://127.0.0.1:8765/` lists the fake grades, `curl -X POST http://127.0.0.1:8765/reset` starts over.

## Privacy & security

- Your password is stored in the **OS keychain** (macOS Keychain, Windows Credential Manager, Linux Secret Service), never in a plain file. It is sent only to PROGRES (`progres.mesrs.dz` / `api-webetu.mesrs.dz`).
- Config and history live in `~/.config/affichaw/`, readable by you only (mode `0600`).
- affichaw checks every 15 minutes by default (minimum 5) with random jitter, and backs off when PROGRES is down. Please don't lower it: the server is shared by every student in Algeria.

## Limitations

- **2FA**: if you enabled two-factor authentication in the PROGRES app, affichaw cannot log in yet and will tell you so.
- The PROGRES API is unofficial and undocumented (see [progress-cli's API notes](https://github.com/ademboukabes/progress-cli/blob/main/docs/API.md)). It can change without notice.
- Only use it with your own account.

## License

MIT
