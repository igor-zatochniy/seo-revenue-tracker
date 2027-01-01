// Package collect brings data from Google into the database. It loads what is
// missing, so the computer can be off for days, and a load that was cut short
// goes on from where it stopped.
package collect

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

const (
	// Google goes on correcting the last days, so they are read again every time.
	againDays = 5
	// Search Console answers one day at a time, and three questions at once do
	// not come near its limits.
	searchWorkers = 3
	// GA4 answers for many days at once.
	reportDays = 28
	// A shop where every product is /product?id=5 has most clicks on such pages.
	queryShare = 0.3
	// A GA4 property with this share of visits to other sites needs a filter.
	foreignShare = 0.05
)

// WrongHost is a problem of its own: GA4 answers, but about another site.
const WrongHost = "host"

// Progress says how far a load is.
type Progress struct {
	Source string
	Done   int
	Total  int
}

// Collector loads data for all sites. Two loads never run at once.
type Collector struct {
	store  *store.Store
	google *google.Account
	now    func() time.Time

	busy     sync.Mutex
	mu       sync.Mutex
	progress map[int32]Progress
}

// New makes a collector.
func New(s *store.Store, account *google.Account) *Collector {
	return &Collector{store: s, google: account, now: time.Now, progress: map[int32]Progress{}}
}

// Progress of the site, if it is being loaded now.
func (c *Collector) Progress(site int32) (Progress, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, there := c.progress[site]
	return p, there
}

func (c *Collector) report(site int32, p Progress) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.progress[site] = p
}

// All loads every site. A problem with one of them does not stop the others.
func (c *Collector) All(ctx context.Context) error {
	sites, err := c.store.Sites(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, site := range sites {
		if err := c.Site(ctx, site.ID); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", site.Name, err))
		}
	}
	return errors.Join(problems...)
}

// Site loads one site: first Search Console, because it knows the addresses,
// and then GA4.
func (c *Collector) Site(ctx context.Context, id int32) error {
	c.busy.Lock()
	defer c.busy.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.progress, id)
		c.mu.Unlock()
	}()
	site, err := c.store.Site(ctx, id)
	if err != nil {
		return err
	}
	var problems []error
	if site.SearchConsole != "" {
		problems = append(problems, c.run(ctx, &site, store.SearchConsole, c.search))
	}
	if site.Analytics != "" {
		problems = append(problems, c.run(ctx, &site, store.Analytics, c.analytics))
	}
	return errors.Join(problems...)
}

// run keeps a journal of loads, so that the interface can say what is wrong.
func (c *Collector) run(ctx context.Context, site *store.Site, source string, load func(context.Context, *store.Site, *store.Run) error) error {
	c.report(site.ID, Progress{Source: source})
	id, err := c.store.StartRun(ctx, site.ID, source)
	if err != nil {
		return err
	}
	run := store.Run{ID: id}
	started := c.now()
	if err = load(ctx, site, &run); err != nil {
		run.Problem, run.Details = google.KindOf(err), err.Error()
		if errors.Is(err, store.ErrAnalyticsChanged) {
			run.Problem = "ga4_changed"
		}
		var wrong *wrongHost
		if errors.As(err, &wrong) {
			run.Problem, run.Details = WrongHost, strings.Join(wrong.hosts, ", ")
		}
	}
	// The journal is written even if the program is closing.
	if saved := c.store.FinishRun(context.WithoutCancel(ctx), run); saved != nil {
		return errors.Join(err, saved)
	}
	slog.Info("Loaded", "site", site.Name, "source", source, "rows", run.Rows, "seconds", int(c.now().Sub(started).Seconds()), "problem", run.Problem)
	return err
}

func (c *Collector) search(ctx context.Context, site *store.Site, run *store.Run) error {
	today := store.Day(c.now())
	totals, err := c.google.SearchDays(ctx, site.SearchConsole, today.AddDate(0, -google.SearchHistory, 0), today)
	if err != nil {
		return err
	}
	byDay := map[time.Time]store.SearchTotal{}
	var first, last time.Time
	for _, row := range totals {
		day, err := time.Parse(time.DateOnly, row.Keys[0])
		if err != nil {
			return &google.Error{Kind: google.Answer, Message: "date " + row.Keys[0]}
		}
		byDay[day] = store.SearchTotal{Clicks: row.Clicks, Impressions: row.Impressions}
		if first.IsZero() || day.Before(first) {
			first = day
		}
		if day.After(last) {
			last = day
		}
	}
	if len(byDay) == 0 {
		return nil // a new site that nobody has seen in Google yet
	}
	split, err := c.google.SplitsBrand(ctx, site.SearchConsole, last.AddDate(0, 0, -27), last)
	if err != nil {
		return err
	}
	loaded, err := c.store.LoadedDays(ctx, site.ID, store.SearchConsole)
	if err != nil {
		return err
	}
	if len(loaded) == 0 {
		if err := c.findOrigin(ctx, site, last); err != nil {
			return err
		}
	}
	// Mark a backfill complete only after every old day has been replaced.
	// A first load can resume from loaded days. Losing the split must be
	// recorded before writing any days without brand data.
	backfill := split && !site.BrandSplit && len(loaded) > 0
	if split != site.BrandSplit && !backfill {
		if err := c.store.SetBrandSplit(ctx, site.ID, split); err != nil {
			return err
		}
	}
	site.BrandSplit = split
	var missing []time.Time // the newest first: they are needed most
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		if !loaded[day] || last.Sub(day) < againDays*24*time.Hour || backfill && !day.Before(google.BrandSince) {
			missing = append(missing, day)
		}
	}
	index, err := c.store.Index(ctx, site.ID)
	if err != nil {
		return err
	}
	c.report(site.ID, Progress{store.SearchConsole, 0, len(missing)})

	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	days := make(chan time.Time)
	var (
		workers sync.WaitGroup
		mu      sync.Mutex // for index, run, and done
		done    int
	)
	for range searchWorkers {
		workers.Go(func() {
			for day := range days {
				var rows []google.SearchRow
				var brand map[string]int32
				var err error
				if byDay[day].Impressions > 0 { // without impressions, there is nothing to ask about
					rows, brand, err = c.searchDay(ctx, *site, day)
				}
				if err == nil {
					mu.Lock()
					var saved []store.SearchRow
					if saved, err = merge(ctx, index, rows, brand); err == nil {
						err = c.store.SaveSearchDay(ctx, site.ID, day, byDay[day], saved)
					}
					if err == nil {
						run.Rows += int32(len(saved))
						done++
						c.report(site.ID, Progress{store.SearchConsole, done, len(missing)})
					}
					mu.Unlock()
				}
				if err != nil {
					stop(fmt.Errorf("%s: %w", day.Format(time.DateOnly), err))
					return
				}
			}
		})
	}
	for _, day := range missing {
		select {
		case days <- day:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(days)
	workers.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if backfill {
		if err := c.store.SetBrandSplit(ctx, site.ID, true); err != nil {
			return err
		}
	}
	run.First, run.Last = &first, &last
	return nil
}

func (c *Collector) searchDay(ctx context.Context, site store.Site, day time.Time) (rows []google.SearchRow, brand map[string]int32, err error) {
	if rows, err = c.google.SearchPages(ctx, site.SearchConsole, day); err != nil {
		return nil, nil, err
	}
	if site.BrandSplit && len(rows) > 0 && !day.Before(google.BrandSince) {
		brand, err = c.google.BrandClicks(ctx, site.SearchConsole, day)
	}
	return rows, brand, err
}

// merge adds up different spellings of one page: with www, with a slash at the
// end, or with parameters that only say where the visitor came from.
func merge(ctx context.Context, index *store.Index, rows []google.SearchRow, brand map[string]int32) ([]store.SearchRow, error) {
	addresses := make([]pages.Address, 0, len(rows))
	kept := make([]google.SearchRow, 0, len(rows))
	for _, row := range rows {
		if a, ok := pages.Parse(row.Keys[0]); ok { // an address of an Android app is not a page
			addresses, kept = append(addresses, a), append(kept, row)
		}
	}
	if err := index.Add(ctx, addresses); err != nil {
		return nil, err
	}
	var merged []store.SearchRow
	at := map[int32]int{}
	for i, row := range kept {
		next := store.SearchRow{Page: index.ID(addresses[i].Key), Clicks: row.Clicks, Impressions: row.Impressions, Position: row.Position}
		if clicks, known := brand[row.Keys[0]]; known {
			// Google hides rare searches, so the part can never exceed the whole.
			clicks = min(clicks, row.Clicks)
			next.Brand = &clicks
		}
		place, there := at[next.Page]
		if !there {
			at[next.Page] = len(merged)
			merged = append(merged, next)
			continue
		}
		sum := &merged[place]
		if all := sum.Impressions + next.Impressions; all > 0 {
			sum.Position = (sum.Position*float32(sum.Impressions) + next.Position*float32(next.Impressions)) / float32(all)
		}
		sum.Clicks += next.Clicks
		sum.Impressions += next.Impressions
		if next.Brand != nil {
			if sum.Brand == nil {
				sum.Brand = new(int32)
			}
			*sum.Brand += *next.Brand
		}
	}
	return merged, nil
}

// findOrigin finds the host with the most clicks. A property for a whole domain
// does not say whether the site lives with www or without.
func (c *Collector) findOrigin(ctx context.Context, site *store.Site, day time.Time) error {
	rows, err := c.google.SearchPages(ctx, site.SearchConsole, day)
	if err != nil {
		return err
	}
	clicks := map[string]int64{}
	for _, row := range rows {
		if u, err := url.Parse(row.Keys[0]); err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") {
			clicks[u.Scheme+"://"+u.Host] += int64(row.Clicks)*1000 + int64(row.Impressions)
		}
	}
	best := site.Origin
	for origin, n := range clicks {
		if n > clicks[best] || n == clicks[best] && origin < best && clicks[best] > 0 {
			best = origin
		}
	}
	if best == site.Origin {
		return nil
	}
	site.Origin = best
	return c.store.SetOrigin(ctx, site.ID, best)
}

type wrongHost struct{ hosts []string }

func (w *wrongHost) Error() string {
	return "the GA4 property measures other sites: " + strings.Join(w.hosts, ", ")
}

func (c *Collector) analytics(ctx context.Context, site *store.Site, run *store.Run) error {
	zone, err := time.LoadLocation(site.TimeZone)
	if err != nil {
		zone = time.UTC
	}
	last := store.Day(c.now().In(zone)).AddDate(0, 0, -1)
	first := last.AddDate(0, -google.SearchHistory, 0)
	loaded, err := c.store.LoadedDays(ctx, site.ID, store.Analytics)
	if err != nil {
		return err
	}
	if len(loaded) == 0 {
		if err := c.lookAround(ctx, site, last); err != nil {
			return err
		}
	}
	var spans []store.Period // the newest first
	for day := last; !day.Before(first); day = day.AddDate(0, 0, -1) {
		if loaded[day] && last.Sub(day) >= againDays*24*time.Hour {
			continue
		}
		if n := len(spans); n > 0 && spans[n-1].From.Equal(day.AddDate(0, 0, 1)) && spans[n-1].Days() < reportDays {
			spans[n-1].From = day
		} else {
			spans = append(spans, store.Period{From: day, To: day})
		}
	}
	index, err := c.store.Index(ctx, site.ID)
	if err != nil {
		return err
	}
	landings, err := c.store.Landings(ctx, site.ID)
	if err != nil {
		return err
	}
	question := google.Landing{Property: site.Analytics, Currency: site.Currency, Site: site.AnalyticsHost, Query: site.QueryPages}
	for done, span := range spans {
		c.report(site.ID, Progress{store.Analytics, done, len(spans)})
		visits, notes, err := c.google.LandingDays(ctx, question, span.From, span.To)
		if err != nil {
			return err
		}
		fromGoogle, err := c.google.DayTotals(ctx, question, true, span.From, span.To)
		if err != nil {
			return err
		}
		all, err := c.google.DayTotals(ctx, question, false, span.From, span.To)
		if err != nil {
			return err
		}
		rows, err := place(ctx, index, landings, site.Origin, visits)
		if err != nil {
			return err
		}
		if err := c.store.SaveLandingDays(ctx, *site, span.From, span.To, totals(fromGoogle, all), rows); err != nil {
			return err
		}
		run.Rows += int32(len(rows))
		for _, note := range notes {
			if !slices.Contains(run.Notes, note) {
				run.Notes = append(run.Notes, note)
			}
		}
	}
	run.First, run.Last = &first, &last
	return nil
}

// lookAround runs before the first load from GA4. It finds out whether pages
// differ by parameters, and whether the property measures other sites, too.
func (c *Collector) lookAround(ctx context.Context, site *store.Site, last time.Time) error {
	before := *site
	share, err := c.store.QueryShare(ctx, site.ID)
	if err != nil {
		return err
	}
	site.QueryPages = share >= queryShare
	hosts, err := c.google.Hosts(ctx, site.Analytics, last.AddDate(0, 0, -89), last)
	if err != nil {
		return err
	}
	home, _ := pages.Parse(site.Origin)
	host := cmp.Or(google.PropertyHost(site.SearchConsole), home.Host)
	var own, foreign int64
	var others []string
	for _, visit := range hosts {
		if pages.SameSite(visit.Host, host) {
			own += int64(visit.Sessions)
		} else {
			foreign += int64(visit.Sessions)
			others = append(others, visit.Host)
		}
	}
	if own == 0 && foreign > 0 {
		return &wrongHost{others[:min(3, len(others))]}
	}
	site.AnalyticsHost = ""
	if float64(foreign) >= foreignShare*float64(own+foreign) && foreign > 0 {
		site.AnalyticsHost = host
	}
	if *site == before {
		return nil
	}
	return c.store.SetAnalyticsFilters(ctx, before, site.AnalyticsHost, site.QueryPages)
}

// place finds the page for every landing path of GA4.
func place(ctx context.Context, index *store.Index, landings map[string]int32, origin string, visits []google.Visits) ([]store.LandingRow, error) {
	found := make([]pages.Address, len(visits))
	var fresh []pages.Address
	for i, v := range visits {
		path := v.Path
		if path == "" {
			path = "/" // GA4 drops the last slash, and nothing is left of the home page
		}
		a, ok := pages.Join(origin, path)
		if !ok {
			continue // (not set) or (other)
		}
		found[i] = a
		if landings[strings.TrimPrefix(a.Key, a.Host)] == 0 {
			fresh = append(fresh, a)
		}
	}
	if err := index.Add(ctx, fresh); err != nil {
		return nil, err
	}
	for _, a := range fresh {
		landings[strings.TrimPrefix(a.Key, a.Host)] = index.ID(a.Key)
	}
	type line struct {
		day  time.Time
		page int32
	}
	sums := map[line]*store.LandingRow{}
	var order []line
	for i, v := range visits {
		at := line{v.Day, 0}
		if a := found[i]; a.Key != "" {
			at.page = landings[strings.TrimPrefix(a.Key, a.Host)]
		}
		if sums[at] == nil {
			sums[at] = &store.LandingRow{Day: v.Day, Page: at.page}
			order = append(order, at)
		}
		sums[at].Sessions += v.Sessions
		sums[at].Orders += v.Orders
		sums[at].Cents += v.Cents
	}
	rows := make([]store.LandingRow, len(order))
	for i, at := range order {
		rows[i] = *sums[at]
	}
	return rows, nil
}

func totals(fromGoogle, all []google.Visits) []store.LandingTotal {
	byDay := map[time.Time]*store.LandingTotal{}
	at := func(day time.Time) *store.LandingTotal {
		if byDay[day] == nil {
			byDay[day] = &store.LandingTotal{Day: day}
		}
		return byDay[day]
	}
	for _, v := range fromGoogle {
		t := at(v.Day)
		t.Sessions, t.Orders, t.Cents = v.Sessions, v.Orders, v.Cents
	}
	for _, v := range all {
		t := at(v.Day)
		t.AllSessions, t.AllOrders, t.AllCents = v.Sessions, v.Orders, v.Cents
	}
	list := make([]store.LandingTotal, 0, len(byDay))
	for _, t := range byDay {
		list = append(list, *t)
	}
	return list
}
