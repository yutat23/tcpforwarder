# tcpforwarder

tcpforwarder is a macOS desktop app for managing local TCP forwarding rules.
It is inspired by PortProxyGUI, but it does not edit Windows `netsh` or macOS
`pf` system rules. Instead, it runs user-space Go TCP listeners that can be
started, stopped, saved, imported, and exported from a Wails UI.

## Features

- Add, edit, duplicate, delete, search, and group forwarding rules.
- Use ⌘N for a new rule, ⌘S to save, and ⌘F to search.
- Start or stop each rule, or all rules in a group, from the rule list.
- Persist rules and recent activity to `~/Library/Application Support/tcpforwarder/config.json`.
- See the number of established connections for each rule.
- Filter recent activity by rule or errors. Recent errors are kept even when many connections are logged.
- Import and export rules as JSON. Importing replaces all current rules after confirmation.
- Launch the packaged app automatically at macOS login and start enabled rules in the background.
- Control the running app from the macOS menu bar, including showing the window, starting or stopping all rules, and quitting.
- Build a self-signed macOS `.app` bundle.

## Download

Download the latest macOS Universal release from
[GitHub Releases](https://github.com/yutat23/tcpforwarder/releases/latest).
The same app runs on both Apple Silicon and Intel Macs.

Unzip the archive and move `tcpforwarder.app` to the **Applications** folder.
The app is ad-hoc signed but is not signed with an Apple Developer ID or
notarized by Apple.

## Development

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@latest
npm install --prefix frontend
wails dev
```

## Build

```bash
wails build
```

The macOS app bundle is generated at:

```text
build/bin/tcpforwarder.app
```

The **Launch at login** setting is available from the packaged `.app`. It creates
`~/Library/LaunchAgents/com.yutat23.tcpforwarder.plist`. Login launches stay
hidden; opening tcpforwarder again shows the existing window instead of starting
a second forwarding process.

While tcpforwarder is running, the pixel pipe icon in the macOS menu bar shows the
running/error counts. Closing the main window keeps forwarding active. Use
**Quit tcpforwarder** from the menu bar when you want to stop the application.

Maintainer release instructions are documented in
[docs/RELEASING.md](docs/RELEASING.md).

Rules listen on `127.0.0.1` by default, so only this Mac can connect. With another
listen host, such as `0.0.0.0`, other devices on your network may be able to
connect; the editor shows a warning for these rules.

Ports below 1024 usually require elevated privileges on macOS. If a rule cannot
bind its listen address, the rule status changes to `error` and the activity log
shows the OS error. Enabled rules in this state are retried every 10 seconds, so
they start once the port or listen address becomes available.
