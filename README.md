# tcpforwarder

tcpforwarder is a macOS desktop app for managing local TCP forwarding rules.
It is inspired by PortProxyGUI, but it does not edit Windows `netsh` or macOS
`pf` system rules. Instead, it runs user-space Go TCP listeners that can be
started, stopped, saved, imported, and exported from a Wails UI.

## Features

- Add, edit, delete, search, and group forwarding rules.
- Start or stop each rule from the UI.
- Persist rules and recent activity to `~/Library/Application Support/tcpforwarder/config.json`.
- Import and export rules as JSON.
- Launch the packaged app automatically at macOS login and start enabled rules in the background.
- Control the running app from the macOS menu bar, including showing the window, starting or stopping all rules, and quitting.
- Build a self-signed macOS `.app` bundle.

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

While tcpforwarder is running, the `⇄` item in the macOS menu bar shows the
running/error counts. Closing the main window keeps forwarding active. Use
**Quit tcpforwarder** from the menu bar when you want to stop the application.

## Release

Pushing a semantic-version tag builds an Intel/Apple Silicon universal app and
attaches both the ZIP archive and its SHA-256 checksum to a GitHub Release:

```bash
git tag v1.0.0
git push origin v1.0.0
```

The release archive is named `tcpforwarder-1.0.0-macos-universal.zip`. The app is
ad-hoc signed by Wails; Apple Developer ID signing and notarization are not part
of this workflow.

Ports below 1024 usually require elevated privileges on macOS. If a rule cannot
bind its listen address, the rule status changes to `error` and the activity log
shows the OS error.
