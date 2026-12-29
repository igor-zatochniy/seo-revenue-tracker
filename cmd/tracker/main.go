// Tracker shows how much money every page brings from Google and which fix
// from SEO Auditor comes first.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	_ "time/tzdata" // Windows has no time zones that Go can read

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/app"
)

// version is set by the build.
var version = "dev"

const usage = `Usage: tracker [command] [--no-browser]

Commands:
  serve    open the program in the browser (the default)
  demo     the same with made-up data; needs no Google account
  sync     load new days for all sites and exit
  version  print the version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	_, _ = fmt.Fprintln(os.Stderr, "\nError:", err)
	if runtime.GOOS == "windows" && len(os.Args) < 3 && os.Getenv("CI") == "" {
		// After a double click, the window would close before anybody reads it.
		_, _ = fmt.Fprint(os.Stderr, "\nPress Enter to close.")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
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
	if err := flags.Parse(args); err != nil {
		return err
	}
	switch command {
	case "serve", "demo":
		return app.Serve(ctx, app.Options{Demo: command == "demo", Browser: !*quiet, Out: os.Stdout})
	case "sync":
		return app.Sync(ctx, os.Stdout)
	case "version":
		_, err := fmt.Println(version)
		return err
	}
	flags.Usage()
	return fmt.Errorf("unknown command %q", command)
}
