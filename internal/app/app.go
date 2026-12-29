// Package app puts the parts of the program together.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

// Options say what to run.
type Options struct {
	Demo    bool
	Browser bool      // open the browser
	Out     io.Writer // where to talk to the person
}

// open prepares the data folder and the database. The function that comes back
// closes both.
func open(ctx context.Context, isDemo bool, out io.Writer) (*local.Home, *store.Store, func(), error) {
	dir, err := local.Dir()
	if err != nil {
		return nil, nil, nil, err
	}
	schema := store.MainSchema
	if isDemo { // the demo has a folder of its own and never sees the real data
		dir, schema = filepath.Join(dir, "demo"), store.DemoSchema
	}
	home, err := local.Open(dir)
	if err != nil {
		return home, nil, nil, err
	}
	address, stop := os.Getenv("DATABASE_URL"), func() {}
	if address == "" {
		database, err := home.Database(ctx)
		if err != nil {
			home.Close()
			return nil, nil, nil, fmt.Errorf("%w. Install it, or start one with \"docker compose up -d\" and set DATABASE_URL, see README", err)
		}
		_, _ = fmt.Fprintln(out, "Starting the database...")
		if address, err = database.Start(ctx); err != nil {
			home.Close()
			return nil, nil, nil, err
		}
		stop = func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := database.Stop(ctx); err != nil {
				slog.Error("Stop the database", "error", err)
			}
		}
	}
	s, err := store.Open(ctx, address, schema)
	if err != nil {
		stop()
		home.Close()
		return nil, nil, nil, err
	}
	return home, s, func() {
		s.Close()
		stop()
		home.Close()
	}, nil
}

// Serve runs the interface until the context ends.
func Serve(ctx context.Context, options Options) error {
	home, s, done, err := open(ctx, options.Demo, options.Out)
	if errors.Is(err, local.ErrRunning) && home.Settings().Port != 0 {
		address := fmt.Sprintf("http://127.0.0.1:%d", home.Settings().Port)
		_, _ = fmt.Fprintln(options.Out, "The program is running already:", address)
		if options.Browser {
			return local.Browse(address)
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer done()

	config := web.Config{Store: s, Demo: options.Demo}
	background := func() {}
	if options.Demo {
		_, _ = fmt.Fprintln(options.Out, "Making the demo data...")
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

	listener, err := home.Listen()
	if err != nil {
		return err
	}
	server := &http.Server{Handler: web.New(config), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	address := "http://" + listener.Addr().String()
	_, _ = fmt.Fprintf(options.Out, "\nSEO Revenue Tracker: %s\nKeep this window open. To stop the program, close it or press Ctrl+C.\n\n", address)
	if options.Browser {
		if err := local.Browse(address); err != nil {
			slog.Warn("Open the browser yourself", "address", address, "error", err)
		}
	}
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
	home, s, done, err := open(ctx, false, out)
	if errors.Is(err, local.ErrRunning) {
		return errors.New("the program is open and loads new days by itself")
	}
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
