// Tracker shows how much money every page brings from Google and which fix
// from SEO Auditor comes first.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // Windows has no time zones that Go can read

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/app"
)

// The build sets these.
var (
	version = "dev"
	look    = "browser" // or "window", for the Windows app
)

const usage = `Usage: tracker [command] [--no-browser]

Commands:
  serve    open the program (the default)
  demo     the same with made-up data; needs no Google account
  sync     load new days for all sites and exit
  quit     close the program and the demo (the Windows app)
  version  print the version

With --no-browser, serve and demo only print the address.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	if !shown(err) {
		_, _ = fmt.Fprintln(os.Stderr, "\nError:", err)
	}
	os.Exit(1)
}

func run(ctx context.Context, args []string) error {
	command := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("tracker", flag.ContinueOnError)
	flags.Usage = func() { _, _ = fmt.Fprint(os.Stderr, usage) }
	quiet := flags.Bool("no-browser", false, "do not open the browser")
	err := flags.Parse(args)
	if look == "window" {
		if err == nil && !*quiet && (command == "serve" || command == "demo") {
			return openWindow(command == "demo")
		}
		useTerminal()
	}
	if err != nil {
		return err
	}
	switch command {
	case "serve", "demo":
		return app.Serve(ctx, command == "demo", !*quiet, os.Stdout)
	case "sync":
		return app.Sync(ctx, os.Stdout)
	case "quit":
		return closeWindows()
	case "version":
		_, err := fmt.Println(version)
		return err
	}
	flags.Usage()
	return fmt.Errorf("unknown command %q", command)
}
