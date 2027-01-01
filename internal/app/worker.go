package app

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/auditor"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/web"
)

// Google finishes a day once in 24 hours, so there is no need to ask more often.
const every = 6 * time.Hour

// worker loads sites one after another in the background.
type worker struct {
	store     *store.Store
	collector *collect.Collector
	settings  web.Settings

	mu      sync.Mutex
	active  int32
	waiting map[int32]bool
	queue   chan int32
}

func newWorker(s *store.Store, c *collect.Collector, settings web.Settings) *worker {
	return &worker{store: s, collector: c, settings: settings, waiting: map[int32]bool{}, queue: make(chan int32, 1000)}
}

// Start puts a site in the queue. A site that waits already is not put twice.
func (w *worker) Start(site int32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.waiting[site] {
		return
	}
	select {
	case w.queue <- site:
		w.waiting[site] = true
	default: // nobody has a thousand sites
	}
}

// Progress says how far a site is. A site in the queue has an empty progress.
func (w *worker) Progress(site int32) (collect.Progress, bool) {
	if p, busy := w.collector.Progress(site); busy {
		return p, true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return collect.Progress{}, w.waiting[site] || site != 0 && site == w.active
}

// Once the load starts, a settings change can queue one more run with the
// new settings. Finishing the current load must leave that request in place.
func (w *worker) setActive(site int32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = site
	delete(w.waiting, site)
}

// run loads all sites now and then every few hours, until the program closes.
func (w *worker) run(ctx context.Context) {
	timer := time.NewTicker(every)
	defer timer.Stop()
	w.all(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			w.all(ctx)
		case site := <-w.queue:
			w.setActive(site)
			w.load(ctx, site)
			w.setActive(0)
		}
	}
}

func (w *worker) all(ctx context.Context) {
	sites, err := w.store.Sites(ctx)
	if err != nil {
		slog.Error("Sites", "error", err)
	}
	for _, site := range sites {
		w.Start(site.ID)
	}
}

// load reports problems to the log. The interface takes them from the journal
// of loads.
func (w *worker) load(ctx context.Context, id int32) {
	if err := w.collector.Site(ctx, id); err != nil {
		slog.Warn("Load", "error", err)
	}
	site, err := w.store.Site(ctx, id)
	if err != nil {
		return
	}
	if _, err := w.ReadAudit(ctx, site, false); err != nil && !errors.Is(err, auditor.ErrOff) && !errors.Is(err, auditor.ErrNoAudit) {
		slog.Warn("SEO Auditor", "site", site.Name, "error", err)
	}
}

// ReadAudit takes the latest audit of a site. Before that, it gives SEO Auditor
// the clicks of the last year, and after that the value of pages, unless the
// person has turned this off.
func (w *worker) ReadAudit(ctx context.Context, site store.Site, again bool) (bool, error) {
	client, _, err := web.FindAuditor(w.settings)
	if err != nil || client == nil {
		return false, err
	}
	var clicks []auditor.Clicks
	if !w.settings.Settings().KeepClicks {
		span, err := w.store.Span(ctx, site)
		if err != nil {
			return false, err
		}
		if span.LastSearch != nil {
			totals, err := w.store.PageTotals(ctx, site, store.Period{From: span.LastSearch.AddDate(0, 0, -364), To: *span.LastSearch})
			if err != nil {
				return false, err
			}
			for _, t := range totals {
				if t.Clicks > 0 {
					clicks = append(clicks, auditor.Clicks{URL: t.URL, Clicks: t.Clicks, Impressions: t.Impressions})
				}
			}
		}
	}
	loaded, err := auditor.Load(ctx, w.store, client, site, clicks, again)
	if err != nil || w.settings.Settings().KeepClicks {
		return loaded, err
	}
	// The audit is here already, so a failure below must not hide it.
	if err := w.giveValues(ctx, client, site); err != nil && !errors.Is(err, auditor.ErrOld) {
		slog.Warn("Value of pages for SEO Auditor", "site", site.Name, "error", err)
	}
	return loaded, nil
}

// giveValues tells SEO Auditor what every page is worth. New days change the
// value even when the audit is the same.
func (w *worker) giveValues(ctx context.Context, client *auditor.Client, site store.Site) error {
	r, err := report.Build(ctx, w.store, site)
	if err != nil || r.Audit == nil || r.Value.Month <= 0 {
		return err
	}
	return client.SendValues(ctx, r.Audit.AuditID, values(r))
}

func values(r *report.Report) auditor.Values {
	unit := 1.0
	v := auditor.Values{Total: r.Value.Month}
	if r.Value.ByMoney {
		v.Currency, unit = r.Site.Currency, 100 // from cents
		v.Total /= unit
	}
	for _, page := range r.Pages {
		if page.Month > 0 {
			v.Pages = append(v.Pages, auditor.PageValue{URL: page.URL, Value: page.Month / unit})
		}
	}
	return v
}
