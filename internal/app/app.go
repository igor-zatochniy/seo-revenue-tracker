// Package app puts the parts of the program together.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/demo"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/web"
)

// Host is the place where the program runs: a terminal or a window.
type Host struct {
	Say    func(step string)            // what happens before the pages can open
	Listen func() (net.Listener, error) // the port for the pages, when they can
	Ready  func(address string)
}

// Claim opens the data folder. The demo has a folder of its own and never sees
// the real data.
func Claim(isDemo bool) (*local.Home, error) {
	dir, err := Dir(isDemo)
	if err != nil {
		return nil, err
	}
	return local.Open(dir)
}

// Dir is the data folder.
func Dir(isDemo bool) (string, error) {
	dir, err := local.Dir()
	if err == nil && isDemo {
		dir = filepath.Join(dir, "demo")
	}
	return dir, err
}

// open starts the database. The function that comes back stops it.
func open(ctx context.Context, home *local.Home, isDemo bool, say func(string)) (*store.Store, func(), error) {
	schema := store.MainSchema
	if isDemo {
		schema = store.DemoSchema
	}
	address, stop := os.Getenv("DATABASE_URL"), func() {}
	if address == "" {
		database, err := home.Database(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("%w. Install it, or start one with \"docker compose up -d\" and set DATABASE_URL, see README", err)
		}
		if database.IsNew() {
			say(web.StepFirst)
		} else {
			say(web.StepDatabase)
		}
		stop = func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := database.Stop(ctx); err != nil {
				slog.Error("Stop the database", "error", err)
			}
		}
		if address, err = database.Start(ctx); err != nil {
			stop() // it may be half way
			return nil, nil, err
		}
	}
	s, err := store.Open(ctx, address, schema)
	if err != nil {
		stop()
		return nil, nil, err
	}
	return s, func() {
		s.Close()
		stop()
	}, nil
}

// Serve runs the interface in a terminal until the context ends.
func Serve(ctx context.Context, isDemo, browser bool, out io.Writer) error {
	home, err := Claim(isDemo)
	if errors.Is(err, local.ErrRunning) && home.Settings().Port != 0 {
		address := fmt.Sprintf("http://127.0.0.1:%d", home.Settings().Port)
		_, _ = fmt.Fprintln(out, "The program is running already:", address)
		if browser {
			return local.Browse(address)
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer home.Close()
	return Run(ctx, home, isDemo, Host{
		Say:    func(step string) { _, _ = fmt.Fprintln(out, web.StepText(step)) },
		Listen: home.Listen,
		Ready: func(address string) {
			_, _ = fmt.Fprintf(out, "\nSEO Revenue Tracker: %s\nKeep this window open. To stop the program, close it or press Ctrl+C.\n\n", address)
			if browser {
				if err := local.Browse(address); err != nil {
					slog.Warn("Open the browser yourself", "address", address, "error", err)
				}
			}
		},
	})
}

// Run prepares the data and shows the pages until the context ends. Then it
// stops everything that it started.
func Run(ctx context.Context, home *local.Home, isDemo bool, host Host) error {
	s, done, err := open(ctx, home, isDemo, host.Say)
	if err != nil {
		return err
	}
	defer done()

	config := web.Config{Store: s, Demo: isDemo}
	background := func() {}
	if isDemo {
		host.Say(web.StepDemo)
		if err := s.Reset(ctx); err != nil {
			return err
		}
		if err := demo.Fill(ctx, s, time.Now()); err != nil {
			return err
		}
	} else {
		account, err := google.Open(home.Path("google.json"), google.Public)
		if err != nil {
			return err
		}
		w := newWorker(s, collect.New(s, account), home)
		config.Google, config.Loader, config.Settings = account, w, home
		working, stop := context.WithCancel(ctx)
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			w.run(working)
		}()
		background = func() { // the database must not close in the middle of a day
			stop()
			<-finished
		}
	}
	defer func() { background() }()

	listener, err := host.Listen()
	if err != nil {
		return err
	}
	server := &http.Server{Handler: web.New(config), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	host.Ready("http://" + listener.Addr().String())
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	closing, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := server.Shutdown(closing); err != nil {
		return server.Close()
	}
	return nil
}

// Sync loads new days for all sites once. It is for a scheduler.
func Sync(ctx context.Context, out io.Writer) error {
	home, err := Claim(false)
	if errors.Is(err, local.ErrRunning) {
		return errors.New("the program is open and loads new days by itself")
	}
	if err != nil {
		return err
	}
	defer home.Close()
	s, done, err := open(ctx, home, false, func(step string) { _, _ = fmt.Fprintln(out, web.StepText(step)) })
	if err != nil {
		return err
	}
	defer done()
	account, err := google.Open(home.Path("google.json"), google.Public)
	if err != nil {
		return err
	}
	collector := collect.New(s, account)
	problems := collector.All(ctx)
	w := newWorker(s, collector, home)
	sites, err := s.Sites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if _, err := w.ReadAudit(ctx, site, false); err != nil {
			slog.Warn("SEO Auditor", "site", site.Name, "error", err)
		}
	}
	return problems
}
