# RescueTime Linux Activity Tracker

A native Linux activity tracker for [RescueTime](https://www.rescuetime.com) that monitors active window usage and submits time tracking data via the RescueTime API. Supports GNOME on Wayland (via a small GNOME Shell extension), Hyprland, and X11 with auto-detection.

> **Status:** Phases 1-6 complete. Dual-mode API active. Tests and packaging pending (Phases 7-8).

## Features

- **Multi-Desktop Support** — GNOME Wayland (Focused Window D-Bus extension), Hyprland (`hyprctl`) and X11, e.g. XFCE (`xdotool` + `xprop`) with auto-detection
- **Idle & Lock Detection (GNOME)** — Pauses tracking when the screen is locked or there's no input for 3 minutes, and doesn't count the idle time
- **Privacy Options** — Send app names only (no window titles) and/or ignore listed apps
- **Dry Run** — Print exactly what would be submitted without sending anything
- **Smart Session Tracking** — Automatically tracks time spent in each application
- **Intelligent Merging** — Merges brief window switches to the same app (< 30 seconds)
- **Session Filtering** — Ignores very short sessions (< 10 seconds) to reduce noise
- **Dual-Mode API Submission** — Native client API first, automatic legacy fallback
- **Parallel Bounded Concurrency** — Submits activities via 3 concurrent goroutines
- **Durable Queue** — Unsent sessions are saved to disk every minute and retried until sent, so restarts, crashes and network outages don't lose data
- **JSON Configuration** — XDG-compliant config file with CLI flag overrides
- **Structured Logging** — `log/slog`-based logging with configurable levels and file output
- **Window Title Cleaning** — Regex pipeline strips notification counts and browser suffixes
- **Live Statistics** — Optional periodic display of top-5 apps by duration
- **Graceful Shutdown** — Submits final data on exit (SIGINT/SIGTERM)
- **Retry Logic** — Exponential backoff for failed API submissions (3 attempts: 1s, 2s, 4s)
- **XDG-Compliant Paths** — Respects `XDG_CONFIG_HOME` and `XDG_DATA_HOME`
- **Automatic Submission** — Sends activity data to RescueTime every 15 minutes (configurable)

## Requirements

- **OS:** Linux with Wayland or X11
- **Desktop:** GNOME 45+ with the [Focused Window D-Bus](https://extensions.gnome.org/extension/5592/) extension, Hyprland (`hyprctl`), or X11/XWayland (`xdotool` and `xprop`) — auto-detected
- **Build:** Go 1.25+
- **RescueTime Account:** Free or paid account with API access

## Installation

### Build from Source

```bash
# Clone the repository
git clone https://github.com/robwilde/rescuetime-linux.git
cd rescuetime-linux

# Build the binary
go build -o active-window .

# Create environment file
cp .env.example .env
# Edit .env and add your RescueTime API key
```

### Environment Setup

Create a `.env` file in the project directory (or copy from `.env.example`):

```bash
# Required: Legacy offline time API key
# Get from: https://www.rescuetime.com/anapi/manage
RESCUE_TIME_API_KEY=your_api_key_here

# Optional: Native client API credentials
# Obtained via the /activate endpoint (see reverse engineering report)
RESCUE_TIME_ACCOUNT_KEY=your_account_key_here
RESCUE_TIME_DATA_KEY=your_data_key_here
```

**Getting your API key:**
1. Log in to [RescueTime](https://www.rescuetime.com)
2. Navigate to Settings → API & Integrations
3. Generate or copy your API key

When native credentials (`RESCUE_TIME_ACCOUNT_KEY` / `RESCUE_TIME_DATA_KEY`) are present, the application uses the native client API with automatic fallback to the legacy API on failure.

## Configuration

The application loads configuration from a JSON file at `~/.config/rescuetime-linux/config.json` (respects `XDG_CONFIG_HOME`).

**Precedence:** defaults < config file < CLI flags < env vars (secrets only)

```json
{
  "polling_interval": "200ms",
  "submission_interval": "15m",
  "merge_threshold": "30s",
  "min_duration": "10s",
  "log_level": "info",
  "log_file": "",
  "env_file_path": ".env",
  "persistence_path": "",
  "legacy_api_endpoint": "https://www.rescuetime.com/anapi/offline_time_post",
  "native_api_endpoint": "https://api.rescuetime.com/api/resource/user_client_events"
}
```

| Option | Default | Description |
|--------|---------|-------------|
| `polling_interval` | `200ms` | How often to poll for window changes |
| `submission_interval` | `15m` | How often to submit activity data to RescueTime |
| `merge_threshold` | `30s` | Merge sessions of the same app if gap is within this |
| `min_duration` | `10s` | Ignore sessions shorter than this |
| `log_level` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `log_file` | `""` | Path to log file (empty = stdout only) |
| `env_file_path` | `.env` | Path to environment file with API credentials |
| `persistence_path` | `""` | Path for session persistence (empty = XDG default) |
| `legacy_api_endpoint` | `https://www.rescuetime.com/anapi/offline_time_post` | Legacy API endpoint |
| `native_api_endpoint` | `https://api.rescuetime.com/api/resource/user_client_events` | Native API endpoint |

## Usage

### Basic Commands

```bash
# Single window query (shows current active window)
./active-window

# Monitor window changes (display only, no tracking)
./active-window -monitor

# Track time and display summary on exit (Ctrl+C)
./active-window -track

# Track and submit to RescueTime API (production mode)
./active-window -track -submit

# Custom polling interval (default: 200ms)
./active-window -monitor -interval 500ms

# Custom submission interval (default: 15m)
./active-window -track -submit -submission-interval 5m
```

### Advanced Commands

```bash
# Debug logging
./active-window -track -log-level debug

# Log to file
./active-window -track -log-file /tmp/rescuetime.log

# Live stats every 10 seconds
./active-window -track -stats -stats-interval 10s

# Custom config file
./active-window -track -config /path/to/config.json

# Full feature test
./active-window -track -submit -stats -stats-interval 10s -log-level debug -submission-interval 2m
```

### CLI Flags Reference

| Flag | Default | Description |
|------|---------|-------------|
| `-monitor` | `false` | Continuously monitor for window changes |
| `-track` | `false` | Monitor and track time spent in applications |
| `-submit` | `false` | Submit activity data to RescueTime API |
| `-config` | `""` | Config file path (default: `~/.config/rescuetime-linux/config.json`) |
| `-interval` | `""` | Polling interval override (e.g., `100ms`, `1s`) |
| `-submission-interval` | `""` | Submission interval override (e.g., `15m`, `1h`) |
| `-stats` | `false` | Show periodic activity statistics |
| `-stats-interval` | `60s` | Interval for live stats display (e.g., `10s`, `60s`) |
| `-log-level` | `""` | Log level override: `debug`, `info`, `warn`, `error` |
| `-log-file` | `""` | Log file path override |
| `-dry-run` | `false` | Track and print the sessions that would be submitted (at each submission interval and on exit); sends and saves nothing |
| `-quiet` | `false` | Don't print each window change (for services; changes are logged at debug level) |
| `-backend` | `auto` | Window backend: `auto`, `gnome`, `hyprland`, `xdotool` |

### Running as a Service

A systemd user unit is provided in [`contrib/rescuetime-linux.service`](contrib/rescuetime-linux.service):

```bash
go build -o ~/.local/bin/rescuetime-linux .
mkdir -p ~/.config/rescuetime-linux
cp .env ~/.config/rescuetime-linux/.env    # credentials + optional RESCUE_TIME_* settings
chmod 600 ~/.config/rescuetime-linux/.env
install -Dm644 contrib/rescuetime-linux.service ~/.config/systemd/user/rescuetime-linux.service
systemctl --user daemon-reload
systemctl --user enable --now rescuetime-linux.service
journalctl --user -u rescuetime-linux -f   # logs
```

The unit runs `-track -submit -quiet`, starts with the graphical session (`PartOf`/`After=graphical-session.target`), restarts on failure, and has 75 s on logout to make a final submission. Only one instance can use the queue at a time, so stop the service (`systemctl --user stop rescuetime-linux`) before running `-track` by hand; `-dry-run` can run alongside it.

## XFCE and other X11 desktops

```bash
sudo apt install xdotool              # xprop is usually installed already (x11-utils)
install -Dm644 contrib/rescuetime-linux-autostart.desktop ~/.config/autostart/rescuetime-linux.desktop
```

XFCE doesn't start `graphical-session.target`, so the systemd unit above never starts by itself there. The autostart entry restarts the service at every XFCE login.

- **Window:** `xdotool getactivewindow` and `getwindowname`, class from `xprop WM_CLASS`, polled every 5 s (an app switch is seen up to 5 s late). The XFCE desktop and panel count as no activity.
- **Idle:** milliseconds since the last input, from the X server's MIT-SCREEN-SAVER extension (light-locker's own `GetSessionIdleTime` always returns 0).
- **Lock:** `GetActive` on `org.gnome.ScreenSaver`, which light-locker and xfce4-screensaver also provide.
- **Limitation:** after leaving XFCE the service keeps running with the X11 backend until the next XFCE login restarts it; if you switch to the GNOME session, run `systemctl --user restart rescuetime-linux` once.

## GNOME (Wayland)

GNOME on Wayland doesn't let ordinary programs see which window has focus, so the GNOME backend asks GNOME Shell through the **Focused Window D-Bus** extension ([extensions.gnome.org/extension/5592](https://extensions.gnome.org/extension/5592/), uuid `focused-window-dbus@flexagoon.com`). Tested on Ubuntu 26.04 with GNOME Shell 50.1 and extension version 12.

### Setup

1. Install the extension, from the website or with the zip:
   ```bash
   gnome-extensions install --force focused-window-dbus@flexagoon.com.shell-extension.zip
   ```
   then **log out and back in** (Wayland only loads new extensions at login) and enable it:
   ```bash
   gnome-extensions enable focused-window-dbus@flexagoon.com
   gnome-extensions list --enabled | grep focused-window
   ```
2. Check it answers:
   ```bash
   gdbus call --session --dest org.gnome.Shell \
     --object-path /org/gnome/shell/extensions/FocusedWindow \
     --method org.gnome.shell.extensions.FocusedWindow.Get
   ```
3. Build, then try it: `./active-window` prints the focused window; `./active-window -dry-run -submission-interval 1m` shows what would be sent.
4. Install the systemd unit (see [Running as a Service](#running-as-a-service)).

The backend is chosen automatically when `XDG_CURRENT_DESKTOP` contains `GNOME`; force it with `-backend gnome` or `RESCUE_TIME_BACKEND=gnome`.

### How it works

- **Focused window:** `org.gnome.shell.extensions.FocusedWindow.Get` on `org.gnome.Shell` returns JSON (`title`, `wm_class`, `wm_class_instance`, `pid`, …), or `{}` when nothing has focus. The extension's `FocusChanged` signal wakes the tracker immediately on app switches; it also polls every **5 s** (instead of 200 ms) to catch title changes and idle. CPU use is negligible.
- **App names:** the window class is mapped to a stable, executable-style name: `Google-chrome` → `google-chrome`, `Code` → `code`, `org.gnome.Nautilus` → `nautilus`, `org.gnome.Ptyxis` → `ptyxis`, snap `firefox_firefox` → `firefox`, Chrome apps/PWAs → `google-chrome` (see `appname.go`).
- **No focus:** desktop, empty overview and the desktop-icons window count as no activity.
- **Away:** `org.gnome.Mutter.IdleMonitor.GetIdletime` (no keyboard/mouse input for the idle threshold, default 180 s) or `org.gnome.ScreenSaver.GetActive` (screen locked) ends the current session **at the time of the last input**, so the idle minutes aren't counted. Tracking resumes on the next input.
- **Resilience:** if the extension isn't loaded yet, is disabled, or breaks after a GNOME update, one clear error is logged, nothing is counted while the window is unknown, polling backs off up to 1 minute, and tracking resumes by itself when it works again (a recovery line is logged). The process doesn't exit, so systemd doesn't crash-loop.

### Settings

Set in the environment or in `.env` (`./.env`, else `~/.config/rescuetime-linux/.env`). Real environment variables win over `.env`.

| Variable | Default | Meaning |
|----------|---------|---------|
| `RESCUE_TIME_API_KEY` | | Legacy Offline Time API key |
| `RESCUE_TIME_ACCOUNT_KEY`, `RESCUE_TIME_DATA_KEY` | | Native client API keys (optional) |
| `RESCUE_TIME_IDLE_THRESHOLD` | `180` | Seconds (or a duration like `5m`) without input before you're counted as away; `0` disables idle and lock detection |
| `RESCUE_TIME_EXCLUDE_TITLES` | `false` | `true` sends app names only, no window titles |
| `RESCUE_TIME_IGNORE_APPS` | | Comma-separated app names (as shown in the output, e.g. `slack,signal`) or window classes not to track at all |
| `RESCUE_TIME_BACKEND` | `auto` | `auto`, `gnome`, `hyprland`, `xdotool` |

The same settings can go in `config.json` as `idle_threshold`, `exclude_titles`, `ignore_apps` and `backend`.

### How it shows up in RescueTime

Verified on a Premium account in December 2026:

- **The native client API does not work** with keys from `-activate`. It returns 401 with the account key alone, and 422 `Invalid ClientEvent` with Bearer auth. The tracker tries it once per run, logs one warning, then uses the Offline Time API until restart. To skip it entirely, leave `RESCUE_TIME_ACCOUNT_KEY`/`RESCUE_TIME_DATA_KEY` out of `.env`.
- **Offline Time works.** Each entry appears in reports as **`<App> (offline)`** (e.g. `Ptyxis (offline)`), category *Uncategorized* until you categorise it in RescueTime. It shows as offline time, not as normal app activity from a device.
- **Offline time only fills gaps.** RescueTime counts in 5-minute blocks. Where another device (e.g. a laptop with the RescueTime app) already logged time in a block, only the remaining seconds of the block are credited to this PC, and anything beyond that is dropped silently. You're never double-counted, but while you use two computers at once the other one wins.
- Because of that, entries are sent at their **real start and end times** (`start_time`/`end_time`, to the second). Back-to-back sessions of one app become one entry, and entries are capped at RescueTime's 4-hour limit. A short (under a minute) trailing session is held until the next batch so it can be joined with its continuation.
- The Offline Time API answers `201` with `"Offline Time posted for …"`. With `-log-level info` each entry is logged with RescueTime's reply.

### Known limitations

- **Depends on a third-party extension.** If GNOME updates past the extension's supported versions, the tracker logs `Focused Window D-Bus GNOME extension is not available` and records nothing until the extension is updated. Check with `journalctl --user -u rescuetime-linux`.
- **Idle = no keyboard/mouse input.** Watching a video or reading without touching anything for 3+ minutes counts as away; raise `RESCUE_TIME_IDLE_THRESHOLD` if that matters.
- **Input sharing (Deskflow, Synergy, Barrier).** When this PC is the server and the cursor is on another computer, GNOME still sees keyboard/mouse input here, so time keeps being credited to the last focused window on this PC.
- **Window titles** are what apps report. For browsers that's the page title; website time is better left to the RescueTime browser extension. Use `RESCUE_TIME_IGNORE_APPS=google-chrome` if the browser shouldn't be counted twice.
- **Titles of sandboxed or XWayland apps** may be generic, and some apps (Electron) report a lowercase class; the name mapping covers the common cases only.

## Architecture

### Source Files

| File | Purpose |
|------|---------|
| `active-window.go` | Window helpers, summary output, `main` |
| `monitor.go` | `Monitor`: poll loop, idle/lock handling, privacy filter, on-disk queue, background submission |
| `window.go` | `WindowBackend`/`IdleDetector` interfaces, Hyprland and xdotool backends, backend selection |
| `gnome.go` | GNOME backend (Focused Window D-Bus extension) and idle/lock detector (Mutter, ScreenSaver) |
| `appname.go` | Window class → app name mapping |
| `tracker.go` | `ActivitySession`, `ActivitySummary`, `ActivityTracker` and all tracking methods |
| `api.go` | API types, activation, `Submitter` (native with legacy fallback, bounded concurrency) and dry-run submitter |
| `config.go` | `Config` struct, `Duration` JSON wrapper, XDG-aware config loading |
| `logging.go` | Structured logging setup with `log/slog` |
| `persistence.go` | `PersistenceStore` for saving/loading unsubmitted sessions |
| `titleclean.go` | Rule-based window title cleaning (notification counts, browser names) |

### Core Components

**1. Window Monitoring** (`window.go`, `active-window.go`)
- Auto-detects compositor: Hyprland (`hyprctl`) or X11/XWayland (`xdotool`)
- Returns structured `ActiveWindow` information (class, title)
- Configurable polling interval (default: 200ms)

**2. Activity Tracking** (`tracker.go`)
- Thread-safe session management with `sync.RWMutex`
- Automatic session start/end on window focus changes
- Session merging for brief interruptions (< 30s configurable)
- Filters out sessions shorter than minimum duration (< 10s configurable)

**3. Window Title Cleaning** (`titleclean.go`)
- Regex pipeline strips notification counts like `(3)` or `(1,064)`
- Removes trailing browser names (Firefox, Chrome, Brave, etc.)
- Normalizes whitespace and truncates to 255 characters (API limit)

**4. API Submission** (`api.go`)
- Dual-mode: native client API first, legacy fallback
- Bounded concurrency with 3 goroutines via semaphore channel
- Exponential backoff retry (3 attempts: 1s, 2s, 4s)
- 10-second HTTP timeout per request
- Distinguishes retryable (5xx) vs non-retryable (4xx) errors
- Filters activities under 1 minute before submission

**5. Session Persistence** (`persistence.go`)
- Atomic file writes (write `.tmp`, then rename)
- XDG-compliant path: `~/.local/share/rescuetime-linux/sessions.json`
- Automatic recovery on startup; cleared after successful submission

**6. Configuration** (`config.go`)
- JSON config file with `Duration` wrapper for human-readable time strings
- XDG-compliant config directory
- CLI flag overrides via `ApplyCLIFlags()`

**7. Structured Logging** (`logging.go`)
- `log/slog` with configurable levels (`debug`, `info`, `warn`, `error`)
- Multi-writer: stdout + optional log file
- Replaces all `fmt.Printf` for internal logging

### Key Data Structures

```go
// Single continuous session with an application
type ActivitySession struct {
    StartTime   time.Time     `json:"start_time"`
    EndTime     time.Time     `json:"end_time"`
    AppClass    string        `json:"app_class"`
    WindowTitle string        `json:"window_title"`
    Duration    time.Duration `json:"duration"`
    Active      bool          `json:"active"`     // true if session is currently ongoing
}

// Aggregated time across multiple sessions
type ActivitySummary struct {
    AppClass        string        `json:"app_class"`
    ActivityDetails string        `json:"activity_details"`
    TotalDuration   time.Duration `json:"total_duration"`
    SessionCount    int           `json:"session_count"`
    FirstSeen       time.Time     `json:"first_seen"`
    LastSeen        time.Time     `json:"last_seen"`
}

// RescueTime API payload (legacy offline time API)
type RescueTimePayload struct {
    StartTime       string `json:"start_time"`        // "YYYY-MM-DD HH:MM:SS"
    Duration        int    `json:"duration"`           // minutes
    ActivityName    string `json:"activity_name"`      // app class
    ActivityDetails string `json:"activity_details"`   // window title
}

// Native RescueTime user_client_events API format
type UserClientEventPayload struct {
    UserClientEvent UserClientEvent `json:"user_client_event"`
}

type UserClientEvent struct {
    EventDescription string `json:"event_description"` // application class
    StartTime        string `json:"start_time"`        // RFC 3339
    EndTime          string `json:"end_time"`          // RFC 3339
    WindowTitle      string `json:"window_title"`
    Application      string `json:"application"`
}

// Batch submission outcome
type SubmissionResult struct {
    Succeeded      int
    Failed         int
    NativeSuccess  int
    LegacyFallback int
    Errors         []error
}
```

## API Integration

### Dual-Mode Submission

The application uses a **native-first with legacy-fallback** strategy:

1. **Check credentials** — If `RESCUE_TIME_ACCOUNT_KEY` or `RESCUE_TIME_DATA_KEY` is set, attempt the native API
2. **Native API** — `POST https://api.rescuetime.com/api/resource/user_client_events` with RFC 3339 timestamps
3. **Fallback** — If native API fails, automatically retry with the legacy API
4. **Legacy-only** — If no native credentials, use the legacy API directly

Sessions under the minimum duration (10 s) are never recorded. Native submissions use bounded concurrency (3 goroutines); every request retries with exponential backoff (3 attempts), and failed sessions stay queued on disk for the next run.

### Legacy API

- **Endpoint:** `https://www.rescuetime.com/anapi/offline_time_post`
- **Auth:** Query parameter `?key=API_KEY`
- **Method:** POST JSON
- **Timestamps:** `start_time` and `end_time` as `YYYY-MM-DD HH:MM:SS`, local time (the account's time zone)
- **Result:** `201` with `{"message":"Offline Time posted for …"}`; shown in reports as `<App> (offline)`, and only where no other device logged time (see "How it shows up in RescueTime")

### Native Client API

- **Endpoint:** `https://api.rescuetime.com/api/resource/user_client_events`
- **Auth:** Query parameter `?key=ACCOUNT_KEY` (with Bearer token fallback on 401)
- **Method:** POST JSON
- **Timestamps:** RFC 3339 format (`2025-10-02T14:00:00Z`)
- **Duration:** Derived from start/end time

Documentation: `RescueTime-Complete-Authentication-Reverse-Engineering-Report.md`

## Development Status

### Completed (Phases 1-6)
- ✅ Multi-compositor window detection (Hyprland via `hyprctl`, X11 via `xdotool`)
- ✅ Real-time window focus monitoring
- ✅ Activity session tracking with start/end times
- ✅ Session merging for brief interruptions
- ✅ Activity summarization and aggregation
- ✅ Graceful shutdown with summary display
- ✅ RescueTime API integration (legacy offline time POST)
- ✅ Automatic 15-minute submission timer
- ✅ API error handling with exponential backoff
- ✅ Environment-based configuration (.env file)
- ✅ Complete reverse engineering of native client API
- ✅ Session persistence across restarts (atomic file writes)
- ✅ JSON configuration file with XDG support
- ✅ Structured logging via `log/slog` (multi-writer, configurable levels)
- ✅ Window title cleaning (regex pipeline)
- ✅ Live activity statistics display (`-stats`)
- ✅ Dual-mode API submission (native-first + legacy fallback)
- ✅ Parallel bounded concurrency (3 goroutines)

### Pending (Phases 7-8)
- ⏸️ Unit and integration tests
- ⏸️ Performance profiling
- ⏸️ Distribution packaging (AUR, Flatpak, etc.)

Detailed implementation plan: `context/todo/implementation-plan.md`

## Testing

### Manual Testing

```bash
# Short tracking session to verify window detection
./active-window -track
# Switch between windows for ~30 seconds, then Ctrl+C to see summary

# Test API submission with short interval (2 minutes)
./active-window -track -submit -submission-interval 2m
# Use windows for 2+ minutes, verify API submission succeeds
```

### Crash Recovery Test

```bash
# Start tracking in the background
./active-window -track &
# Use windows for 30 seconds, then force-kill
sleep 30 && kill -9 $!

# Restart with submission — should recover saved sessions
./active-window -track -submit -submission-interval 30s
# Look for "loaded saved sessions" in the log output
```

### Debug and Stats Test

```bash
# Debug logging to see all internal activity
./active-window -track -log-level debug

# Live stats with 10-second refresh
./active-window -track -stats -stats-interval 10s
```

### API Testing

HTTP requests for testing authentication and endpoints are in `rescuetime-auth.http` (use with REST client or curl).

## Platform Notes

- **Auto-detection:** GNOME (`XDG_CURRENT_DESKTOP` contains `GNOME`) first, then Hyprland, then `xdotool` (X11)
- **Display required:** Hyprland/xdotool need `WAYLAND_DISPLAY` or `DISPLAY`; GNOME needs the D-Bus session bus
- **Not portable:** Linux-only; macOS and Windows not supported

## Contributing

Contributions are welcome! Areas of interest:
- Support for other Wayland compositors (Sway, etc.)
- Unit and integration tests
- Performance profiling and optimization
- Distribution packaging (AUR, Flatpak, etc.)

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## Related Documentation

- [Complete Authentication Reverse Engineering Report](RescueTime-Complete-Authentication-Reverse-Engineering-Report.md)
- [RescueTime API Documentation](context/rescuetime/api-docs.md)
- [Implementation Plan](context/todo/implementation-plan.md)
- [Environment Variable Template](.env.example)
- [HTTP Request Examples](rescuetime-auth.http)

## Acknowledgments

- RescueTime for providing time tracking services
- Hyprland compositor for clean JSON output via `hyprctl`
- xdotool for X11 window detection
