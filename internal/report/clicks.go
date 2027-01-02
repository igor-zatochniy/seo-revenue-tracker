package report

import (
	"context"
	"math"
	"slices"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

// ClickDrop is a valuable page that lost clicks from Google.
type ClickDrop struct {
	value.ClickDrop
	*Page
	Now   store.ClickPeriod
	Usual store.ClickPeriod // the earlier four weeks that it is compared with
	// Where to look first: a problem from the audit that closes the page, or what
	// the numbers of Google say.
	Fix *Fix
	Why Why
}

// Came is the part of the expected clicks that came.
func (d *ClickDrop) Came() float64 { return 1 - d.Share() }

// Missing is how many clicks did not come.
func (d *ClickDrop) Missing() float64 { return max(0, d.Expected-float64(d.Now.Clicks)) }

// Why is what happened to a page in Google.
type Why string

// The reasons follow from impressions, positions, and clicks alone.
const (
	Gone    Why = "gone"    // Google hardly shows the page
	Lower   Why = "lower"   // the position is worse
	Rarer   Why = "rarer"   // fewer impressions at about the same position
	Ignored Why = "ignored" // people see it and click less
)

// closing are the problems that take a page out of Google, the plainest first.
var closing = []string{"http_4xx", "http_5xx", "request_failed", "noindex", "robots_blocked", "googlebot_blocked", "canonical_wrong", "javascript_indexing", "canonical_broken", "canonical_other", "canonical_conflict", "soft_404", "traffic_loss"}

// clicks finds valuable pages that get fewer clicks than usual. Orders of one
// page are too few to notice that something broke, and clicks are not. It goes
// after the audit, which often knows the reason.
func (r *Report) clicks(ctx context.Context, s *store.Store) error {
	if r.Span.LastSearch == nil {
		return nil
	}
	last := *r.Span.LastSearch
	rows, days, err := s.ClickPeriods(ctx, r.Site.ID, last, value.Periods, value.LeastClicks)
	if err != nil {
		return err
	}
	var site [value.Periods]int64
	var full [value.Periods]bool
	for i, n := range days {
		full[i] = n == fourWeeks
	}
	var pages []value.History
	found := map[int32]*[value.Periods]store.ClickPeriod{}
	for _, row := range rows {
		if row.Page == 0 {
			site[row.Period] = row.Clicks
			continue
		}
		page := r.byID[row.Page]
		if page == nil || page.PerClick <= 0 {
			continue // the page has no value yet
		}
		if found[row.Page] == nil {
			found[row.Page] = &[value.Periods]store.ClickPeriod{}
			pages = append(pages, value.History{Page: row.Page, PerClick: page.PerClick})
		}
		found[row.Page][row.Period] = row
		pages[len(pages)-1].Clicks[row.Period] = row.Clicks
	}
	drops, whole := value.ClickDrops(pages, site, full, r.Value.Month)
	r.ClicksPeriod = store.Period{From: last.AddDate(0, 0, 1-fourWeeks), To: last}
	r.ClicksCompared = full[0] && full[1]
	r.SiteDrop = whole
	for _, d := range drops {
		drop := &ClickDrop{ClickDrop: d, Page: r.byID[d.Page], Now: found[d.Page][0], Usual: found[d.Page][d.Usual]}
		drop.Why = why(drop.Usual, drop.Now)
		drop.Fix = r.closes(drop.Page)
		drop.Page.Drop = drop
		r.Drops = append(r.Drops, drop)
	}
	return nil
}

// closes finds the problem that keeps the page out of Google.
func (r *Report) closes(page *Page) *Fix {
	for _, kind := range closing {
		for _, fix := range slices.Concat(r.Fixes, r.Review) {
			if fix.Kind == kind && slices.Contains(page.Issues, fix.Code) {
				return fix
			}
		}
	}
	return nil
}

func why(before, now store.ClickPeriod) Why {
	if now.Impressions*10 < before.Impressions || now.Position == nil || before.Position == nil {
		return Gone
	}
	if *now.Position-*before.Position >= max(1, 0.15**before.Position) {
		return Lower
	}
	shown := math.Log(float64(now.Impressions) / float64(before.Impressions))
	clicked := math.Log(max(float64(now.Clicks), 0.5)/max(float64(before.Clicks), 0.5)) - shown
	if shown < clicked {
		return Rarer
	}
	return Ignored
}
