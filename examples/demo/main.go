//go:build darwin

// Command demo exercises the library in one process: Run owns the loop, a
// main and a Dock menu, a badge, opened URLs (cold start included),
// and quitting with cleanup.
//
//	CGO_ENABLED=0 go run ./examples/demo
//
// Opened URLs need a bundle with a URL scheme; see examples/demo/README.md.
// Every event is also appended to $MACAPP_DEMO_LOG if set, which is how the
// bundle test reads what happened.
package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"time"

	"github.com/timzifer/go-macapp/app"
	"github.com/timzifer/go-macapp/bundle"
	"github.com/timzifer/go-macapp/mainthread"
	"github.com/timzifer/go-macapp/menu"
	"github.com/timzifer/go-macapp/process"
	"github.com/timzifer/go-macapp/workspace"
)

func init() { runtime.LockOSThread() } // Run needs the main thread

func logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	log.Print(line)
	if path := os.Getenv("MACAPP_DEMO_LOG"); path != "" {
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = fmt.Fprintln(f, line)
			_ = f.Close()
		}
	}
}

func main() {
	// A second instance hands its URLs to the first and quits, so a
	// myapp:// link is not swallowed.
	if other, err := process.OtherInstance(); err == nil && other != nil {
		var urls []*url.URL
		for _, a := range os.Args[1:] {
			if u, err := url.Parse(a); err == nil && u.Scheme != "" {
				urls = append(urls, u)
			}
		}
		logf("second instance: forwarding %v to pid %d", urls, other.PID())
		_ = other.Open(urls)
		_ = other.Activate()
		return
	}

	if _, err := app.Install(app.Options{Policy: app.PolicyRegular}); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err := mainthread.Run(ctx, func(ctx context.Context) error {
		logf("running: mode=%v owner=%q bundled=%v id=%q", mainthread.Mode(), mainthread.Owner(), bundle.IsBundled(), bundle.Identifier())

		// Registered after Run started on purpose: what arrived during
		// launch is buffered and delivered now.
		if err := app.OnOpen(func(urls []*url.URL) {
			for _, u := range urls {
				logf("open %s", u)
			}
		}); err != nil {
			return err
		}
		_ = app.OnReopen(func(visible bool) { logf("reopen (visible windows: %v)", visible) })

		endNap := process.PreventAppNap("demo")
		defer endNap()

		clicks := 0
		items := app.DefaultMenu("Macapp Demo")
		items = append(items, menu.Item{Label: "Demo", Submenu: []menu.Item{
			{Label: "Count", Key: "k", OnClick: func() {
				clicks++
				_ = app.Dock().SetBadge(fmt.Sprint(clicks))
				logf("count %d", clicks)
			}},
			{Label: "Reveal executable", OnClick: func() { _ = workspace.Reveal(bundle.ExecutablePath()) }},
			{Label: "Hide Dock icon for 3s", OnClick: func() {
				_ = app.ShowInDock(false)
				time.AfterFunc(3*time.Second, func() { _ = app.ShowInDock(true) })
			}},
		}})
		if err := app.SetMainMenu(items...); err != nil {
			return err
		}
		if err := app.SetDockMenu(menu.Item{Label: "Count", OnClick: func() { logf("dock menu click") }}); err != nil {
			logf("dock menu: %v", err)
		}
		_ = app.Activate()

		<-ctx.Done()
		logf("ctx done: %v", context.Cause(ctx))
		time.Sleep(200 * time.Millisecond) // cleanup that takes a while
		logf("cleanup finished")
		return nil
	})
	logf("Run returned: %v", err)
}
