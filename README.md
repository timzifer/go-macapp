# go-macapp

<p align="center">
  <img src="docs/images/gopher.png" alt="go-macapp gopher" width="200">
</p>

[![CI](https://github.com/timzifer/go-macapp/actions/workflows/ci.yml/badge.svg)](https://github.com/timzifer/go-macapp/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/timzifer/go-macapp.svg)](https://pkg.go.dev/github.com/timzifer/go-macapp)
[![Release](https://img.shields.io/github/v/release/timzifer/go-macapp?sort=semver)](https://github.com/timzifer/go-macapp/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/timzifer/go-macapp)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Your Go program as macOS sees it, without cgo.** go-macapp manages `NSApp`, the
main thread, the main run loop and the services that belong to the program as a
whole: its bundle, menus, notifications, start at login. It is **not** a set of
AppKit bindings: windows, dialogs, the clipboard and the like stay with
whatever toolkit hosts them (for full bindings see
[macdriver](https://github.com/progrium/macdriver)).

It exists because a process has one `NSApp`, one main thread and one main
run loop, and several libraries want them at the same time: a tray icon
([systray](https://github.com/timzifer/systray)), session events
([argos](https://github.com/timzifer/argos)), an embedded browser ([gomium](https://github.com/timzifer/gomium)). go-macapp is the one place that
creates `NSApp` and decides who drives the loop, so they no longer have to
agree by convention.

- macOS only: every library package is `//go:build darwin` (the tools in
  `cmd/` run anywhere).
- `CGO_ENABLED=0`: everything goes through [purego](https://github.com/ebitengine/purego).
- No `init()` that locks threads or touches AppKit.

> **Status: pre-release.** The API may change until v1.

## One loop

```go
func init() { runtime.LockOSThread() } // Run needs the main thread

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
    defer stop()
    err := mainthread.Run(ctx, func(ctx context.Context) error {
        // Your program. Tray, browser, observers ...
        <-ctx.Done() // Ctrl-C, or Cmd-Q / Quit in the Dock / logout
        return cleanup()
    })
    ...
}
```

Exactly one party drives the main run loop, and the loop leaves `None` only
once:

| State | Who drives it | How it starts |
|---|---|---|
| `Owned` | `mainthread.Run`: `[NSApp run]` | `Run(ctx, fn)` |
| `Hosted` | a host toolkit's `[NSApp run]` (Fyne, Wails, a Cocoa app) | observed, not claimed |
| `External` | the host's own loop, calling `mainthread.Drain` | `ExternalPump()` |

A second `Run` or `ExternalPump` fails with `ErrLoopOwned` naming the owner,
also when the first claim came from another copy of the library (a `/v2`, a
fork): the claim is recorded on `NSApp` itself, not only in Go. Work reaches
the main thread the same way in every state, through the main dispatch queue:
`Do`, `DoTimeout`, `Async`, `After`.

**Quitting.** Cmd-Q, Quit in the Dock and the quit Apple Event at logout end
`Run`'s context with cause `mainthread.ErrTerminated`; the quit waits
(`NSTerminateLater`) until `fn` has returned, then AppKit ends the process
(status 0, or 1 if `fn` returned an error). Clean up inside `fn`.
To ask first ("Save changes?") and perhaps stay, set `app.OnQuit`.

## One NSApp

```go
// Before anything creates NSApp (gomium, for CEF):
app.Require(app.Protocol("CefAppProtocol", ...))
app.Install(app.Options{Policy: app.PolicyAccessory})
```

`app.Install` is the only call to `sharedApplication` in the process. It
creates `NSApp` from a subclass registered at run time that adopts what
consumers required (the subclass keeps the "inside `sendEvent:`" flag
`CefAppProtocol` asks about), and sets the library's application delegate.
If a host created `NSApp` already, it is checked, never replaced; if the
host has its own delegate, features that need the delegate report
`ErrForeignDelegate` and opened URLs fall back to Apple Event handlers.

## Packages

| Package | What |
|---|---|
| [`mainthread`](mainthread) | `Run`, `ExternalPump`/`Drain`, `Mode`, `Do`/`DoTimeout`/`Async`/`After`, `IsMainThread` |
| [`app`](app) | `Install`, `Current`, `Require`, `OnSendEvent`, `FinishLaunching`, `Activate`, activation policy and `ShowInDock`, main menu (`SetMainMenu`, `InstallDefaultMenu`), `SetDockMenu`, `OnOpen` (with cold-start buffer), `OnReopen`, `OnQuit`, `Dock()` badge, icon and attention |
| [`menu`](menu) | a tree of `menu.Item` values → `NSMenu`; `Update` in place (also while open), `OnWillOpen`/`OnDidClose`; clicks run off the main thread |
| [`image`](image) | PNG or `image.Image` → `NSImage`, template flag, size in points |
| [`bundle`](bundle) | `IsBundled`, identifier, resource and framework paths, Info.plist values |
| [`process`](process) | `PreventAppNap`, `OtherInstance` (activate it, hand it URLs) |
| [`login`](login) | start at login, and launch agents, login items and daemons inside the bundle (`SMAppService`, macOS 13+) |
| [`notify`](notify) | user notifications (`UNUserNotificationCenter`): `Authorize`, `Send`/`Remove`/`Delivered`, categories with actions and text input, threads, interruption levels (time sensitive), responses, the user's `Settings` (banner or alert, time sensitive, previews, summary); needs a bundle |
| [`focus`](focus) | whether a Focus is on (`INFocusStatusCenter`, macOS 12+): `Authorize`, `Current`; needs a bundle with `NSFocusStatusUsageDescription` and the Communication Notifications entitlement, so a provisioning profile |
| [`workspace`](workspace) | open URLs and files, reveal in Finder |
| [`cmd/bundle`](cmd/bundle) | wraps a binary into a minimal `.app` for development, signed ad hoc or with an identity, entitlements and a provisioning profile: icon, LaunchAgents for `login.Agent`, extra Info.plist strings (`-plist`, for usage descriptions) |

Click and change callbacks (`menu`, `app.OnOpen`, `app.OnReopen`, ...) run
on a goroutine of the library's, one at a time, never on the main thread.

## A bundle for development

Notifications ([`notify`](notify)), login items and the icon in Touch ID prompts
only work for a process that runs from an `.app` with a bundle identifier.
[`cmd/bundle`](cmd/bundle) wraps a binary into a minimal one, signs it ad hoc
and registers it with LaunchServices. It runs on any host (no Xcode tools);
off macOS it skips signing and registration.

```sh
go build -o build/mytray ./cmd/mytray
go run github.com/timzifer/go-macapp/cmd/bundle@latest -id dev.example.tray \
    -o ~/Applications/MyTray.app -icon assets/icon-1024.png build/mytray
~/Applications/MyTray.app/Contents/MacOS/mytray   # stdout stays in the terminal
```

- `-icon` takes an `.icns` file, or a square PNG of at least 512x512
  (1024x1024 for the largest Retina size) that bundle converts itself.
- `-agent PLIST` copies a LaunchAgent into `Contents/Library/LaunchAgents` for
  [`login.Agent`](login) and checks that its `BundleProgram` names an
  executable passed after the main one.
- `-sign IDENTITY` signs with a keychain identity (`Apple Development: …`,
  `Developer ID Application: …`) instead of ad hoc, nested executables
  included; `-sign=false` does not sign. With an identity the hardened
  runtime is on (`-hardened=false` turns it off).
- `-entitlements FILE` signs the main executable with these entitlements.
  Those under `com.apple.developer.` (time-sensitive notifications, iCloud, …)
  need `-profile FILE`, a provisioning profile that bundle embeds as
  `Contents/embedded.provisionprofile`. Without one macOS kills the program
  at launch, so bundle refuses; it also checks that the profile is for the
  bundle identifier, grants the entitlements and has not expired.
- The bundle is an agent (`LSUIElement`): no Dock icon. Keep it out of `/tmp`,
  where macOS may refuse to register it.

```sh
go run github.com/timzifer/go-macapp/cmd/bundle@latest -id dev.example.notify \
    -o ~/Applications/NotifyDemo.app -sign "Apple Development: Jo Example (ABCDE12345)" \
    -entitlements notify.entitlements -profile NotifyDemo.provisionprofile build/notify-demo
```

It is a development aid, not a packaging tool: no notarization, no disk
images or installers.

## Trying it

```sh
go test ./...                              # needs a Mac with a logged-in session
CGO_ENABLED=0 go run ./examples/demo       # Dock app with menus, badge, quit handling
./examples/demo/mkbundle.sh && open "macappdemo://hello"   # cold start by URL
```

Design notes and measurements: [docs/design.md](docs/design.md).

## Coming from appkit

This was `github.com/timzifer/appkit` until v0.12, and continues here with fewer packages:

| In appkit | Now |
|---|---|
| `mainthread`, `app`, `menu`, `image`, `bundle`, `process`, `login`, `notify`, `focus`, `workspace`, `cmd/bundle` | the same names in `github.com/timzifer/go-macapp` |
| `secureenclave`, `keychain`, `peer`, `codesign` | [go-mactrust](https://github.com/timzifer/go-mactrust) |
| `objc`, `cmd/objcgen` | [go-objc](https://github.com/timzifer/go-objc) |
| `screen`, `appearance` | gone; stay with appkit v0.12 if you need them, or open an issue |

The text of errors begins with `macapp` instead of `appkit`. Both modules can be in one program: they
see each other's claim on the main loop. Numbers such as `appkit#12` in the history belong to the old
repository.

## Related modules

Small modules for desktop programs in Go. Each can be used on its own, builds without cgo and is under MIT.

| Module | What |
|---|---|
| [systray](https://github.com/timzifer/systray) | A system tray icon with a menu, for macOS and Windows |
| [keryx](https://github.com/timzifer/keryx) | Desktop notifications |
| [argos](https://github.com/timzifer/argos) | Sleep, wake, display, lock and screen saver events on macOS, Windows and Linux |
| [go-mactrust](https://github.com/timzifer/go-mactrust) | Secure Enclave, keychain, socket peers and code signatures on macOS |
| [go-objc](https://github.com/timzifer/go-objc) | The Objective-C runtime: checked binding tables, classes made in Go |

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security issues privately, as
described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
