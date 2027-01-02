// Package report puts the numbers of a site together: what every page is worth,
// which fix comes first, and whether the sums agree with their sources.
package report

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

const (
	fourWeeks = 28
	// Sections with fewer pages would only make the list long. Shops with all
	// products at the top level have thousands of them.
	smallSection = 3
)

// Page is a page with everything that is known about it.
type Page struct {
	store.PageTotal
	value.Worth
	Group  string // the section in lists
	Issues []string
	Drop   *ClickDrop // nil while clicks are as usual
}

// Section is a group of pages.
type Section struct {
	Name         string
	Pages        int
	Clicks       int64
	Orders       int64
	Cents        int64
	Month        float64
	Share        float64 // of the value of the site
	OrdersNow    int64   // in the last four weeks
	OrdersBefore int64   // in the four weeks before
	Fell         bool    // more than chance explains
}

// Fix is a problem from SEO Auditor with the money behind it.
type Fix struct {
	store.Issue
	*value.Fix
	WithData int // affected pages that Google sends people to
}

// aside are the problems that Google does not rank pages by. A place in the
// order by money would promise something that fixing them cannot give.
var aside = map[string]bool{"security_headers": true}

// Report is everything that the screens show about a site.
type Report struct {
	Site     store.Site
	Span     store.Span
	Period   store.Period // of the value: up to a year
	Value    value.Result
	Pages    []*Page // with clicks, the most valuable first
	NoClicks []*Page // with money and without clicks
	byID     map[int32]*Page

	Sections []Section

	// Money from Google in the period, and where it is.
	Total        store.Sums
	WithClicks   store.Sums
	WithoutClick store.Sums
	Unlinked     store.Sums

	// The last four weeks against the four before and the same weeks a year ago.
	NowPeriod store.Period
	Now       store.Sums
	Before    store.Sums
	YearAgo   *store.Sums
	Fell      bool

	// Clicks of the last four weeks against the usual ones.
	ClicksPeriod   store.Period
	ClicksCompared bool         // there is enough data for that
	Drops          []*ClickDrop // valuable pages, the most expensive drop first
	SiteDrop       *value.ClickDrop

	Audit  *store.Audit
	Fixes  []*Fix // by money
	Aside  []*Fix // worth fixing, but not for the sake of money
	Review []*Fix // SEO Auditor asks to check whether it is meant to be so
}

// Build reads the database and does all the arithmetic.
func Build(ctx context.Context, s *store.Store, site store.Site) (*Report, error) {
	r := &Report{Site: site, byID: map[int32]*Page{}}
	var err error
	if r.Span, err = s.Span(ctx, site); err != nil {
		return nil, err
	}
	r.Period = r.Span.ValuePeriod(site)
	if r.Period.Empty() {
		return r, r.audit(ctx, s)
	}
	totals, err := s.PageTotals(ctx, site, r.Period)
	if err != nil {
		return nil, err
	}
	var counted []value.Total
	for _, t := range totals {
		r.byID[t.ID] = &Page{PageTotal: t}
		if t.Clicks == 0 {
			// Google did not send anybody here, so there is no price of a click.
			add(&r.WithoutClick, t)
			if t.Orders != 0 || t.Cents != 0 {
				r.NoClicks = append(r.NoClicks, r.byID[t.ID])
			}
			continue
		}
		add(&r.WithClicks, t)
		counted = append(counted, value.Total{Page: t.ID, Section: t.Section, Clicks: t.Clicks, Recent: t.Recent, Orders: t.Orders, Cents: t.Cents})
	}
	r.Value = value.Pages(counted, r.Period.Days())
	for _, w := range r.Value.Pages {
		page := r.byID[w.Page]
		page.Worth = w
		r.Pages = append(r.Pages, page)
	}
	slices.SortStableFunc(r.NoClicks, func(a, b *Page) int { return cmp.Compare(b.PageTotal.Cents, a.PageTotal.Cents) })
	if site.Money == store.MoneyGA4 {
		if err := r.compare(ctx, s); err != nil {
			return nil, err
		}
	}
	r.sections()
	if site.Money == store.MoneyGA4 {
		if err := r.falls(ctx, s); err != nil {
			return nil, err
		}
	}
	if err := r.audit(ctx, s); err != nil {
		return nil, err
	}
	return r, r.clicks(ctx, s)
}

func add(sum *store.Sums, t store.PageTotal) {
	sum.Clicks += t.Clicks
	sum.Sessions += t.Sessions
	sum.Orders += t.Orders
	sum.Cents += t.Cents
}

// Page finds a page by its number, or gives nil.
func (r *Report) Page(id int32) *Page { return r.byID[id] }

// Lost is the money that is in the total of GA4 and nowhere else. GA4 hides
// small numbers and merges rare pages, so a little of it is normal.
func (r *Report) Lost() store.Sums {
	return store.Sums{
		Sessions: r.Total.Sessions - r.WithClicks.Sessions - r.WithoutClick.Sessions - r.Unlinked.Sessions,
		Orders:   r.Total.Orders - r.WithClicks.Orders - r.WithoutClick.Orders - r.Unlinked.Orders,
		Cents:    r.Total.Cents - r.WithClicks.Cents - r.WithoutClick.Cents - r.Unlinked.Cents,
	}
}

func (r *Report) compare(ctx context.Context, s *store.Store) (err error) {
	id := r.Site.ID
	if r.Total, err = s.Sums(ctx, id, r.Period); err != nil {
		return err
	}
	if r.Unlinked, err = s.Unlinked(ctx, id, r.Period); err != nil {
		return err
	}
	r.NowPeriod = store.Period{From: r.Period.To.AddDate(0, 0, 1-fourWeeks), To: r.Period.To}
	if r.Now, err = s.Sums(ctx, id, r.NowPeriod); err != nil {
		return err
	}
	if r.Before, err = s.Sums(ctx, id, r.NowPeriod.Before()); err != nil {
		return err
	}
	// Four full weeks are needed on both sides, or the comparison is unfair.
	r.Fell = r.Now.Days == fourWeeks && r.Before.Days == fourWeeks && value.Drop(r.Before.Orders, r.Now.Orders)
	if ago, err := s.Sums(ctx, id, r.NowPeriod.YearAgo()); err != nil {
		return err
	} else if ago.Days == fourWeeks && ago.AllOrders > 0 {
		r.YearAgo = &ago
	}
	return nil
}

// sections groups pages by the first folder. Small groups join their parent.
func (r *Report) sections() {
	size := map[string]int{}
	for _, p := range r.Pages {
		size[p.PageTotal.Section]++
	}
	home := func(section string) string {
		for section != "/" && section != "" && size[section] < smallSection {
			section = pages.Parent(section)
		}
		return cmp.Or(section, "/")
	}
	groups := map[string]*Section{}
	for _, p := range r.Pages {
		p.Group = home(p.PageTotal.Section)
		g := groups[p.Group]
		if g == nil {
			g = &Section{Name: p.Group}
			groups[p.Group] = g
		}
		g.Pages++
		g.Clicks += p.PageTotal.Clicks
		g.Orders += p.PageTotal.Orders
		g.Cents += p.PageTotal.Cents
		g.Month += p.Month
	}
	for _, p := range r.NoClicks {
		p.Group = home(p.PageTotal.Section)
	}
	for _, g := range groups {
		if r.Value.Month > 0 {
			g.Share = g.Month / r.Value.Month
		}
		r.Sections = append(r.Sections, *g)
	}
	slices.SortFunc(r.Sections, func(a, b Section) int {
		return cmp.Or(cmp.Compare(b.Month, a.Month), strings.Compare(a.Name, b.Name))
	})
}

// falls finds sections that sell less than before, and not by chance.
func (r *Report) falls(ctx context.Context, s *store.Store) error {
	now, err := s.SectionOrders(ctx, r.Site.ID, r.NowPeriod)
	if err != nil {
		return err
	}
	before, err := s.SectionOrders(ctx, r.Site.ID, r.NowPeriod.Before())
	if err != nil {
		return err
	}
	group := map[string]string{}
	for _, p := range r.Pages {
		group[p.PageTotal.Section] = p.Group
	}
	place := map[string]int{}
	for i := range r.Sections {
		place[r.Sections[i].Name] = i
	}
	for section, orders := range now {
		if i, there := place[group[section]]; there {
			r.Sections[i].OrdersNow += orders
		}
	}
	for section, orders := range before {
		if i, there := place[group[section]]; there {
			r.Sections[i].OrdersBefore += orders
		}
	}
	full := r.Now.Days == fourWeeks && r.Before.Days == fourWeeks
	for i := range r.Sections {
		r.Sections[i].Fell = full && value.Drop(r.Sections[i].OrdersBefore, r.Sections[i].OrdersNow)
	}
	return nil
}

func (r *Report) audit(ctx context.Context, s *store.Store) error {
	audit, issues, err := s.Audit(ctx, r.Site.ID)
	if err != nil || audit == nil {
		return err
	}
	r.Audit = audit
	var ranked []*value.Fix
	for _, issue := range issues {
		f := &Fix{Issue: issue, Fix: &value.Fix{Weight: float64(issue.Weight), Points: float64(issue.Points), WholeSite: issue.WholeSite, Affected: issue.Affected}}
		for _, id := range issue.Affected {
			page := r.byID[id]
			if page == nil {
				continue
			}
			if !issue.WholeSite {
				page.Issues = append(page.Issues, issue.Code)
			}
			if page.PageTotal.Clicks > 0 {
				f.WithData++
			}
		}
		if issue.Review {
			r.Review = append(r.Review, f)
			value.Rank([]*value.Fix{f.Fix}, r.Value)
			continue
		}
		r.Fixes = append(r.Fixes, f)
		ranked = append(ranked, f.Fix)
	}
	value.Rank(ranked, r.Value)
	slices.SortFunc(r.Fixes, func(a, b *Fix) int { return cmp.Compare(a.PlaceByMoney, b.PlaceByMoney) })
	// The others close the gap. By the share of pages everything keeps its
	// place, because that is the order of SEO Auditor itself.
	byMoney := make([]*Fix, 0, len(r.Fixes))
	for _, f := range r.Fixes {
		if aside[f.Kind] {
			f.PlaceByMoney = 0
			r.Aside = append(r.Aside, f)
			continue
		}
		byMoney = append(byMoney, f)
		f.PlaceByMoney = len(byMoney)
	}
	r.Fixes = byMoney
	slices.SortStableFunc(r.Review, func(a, b *Fix) int { return cmp.Compare(b.Month, a.Month) })
	return nil
}

// Affected lists the pages of a fix, the most valuable first.
func (r *Report) Affected(f *Fix) []*Page {
	var list []*Page
	for _, id := range f.Issue.Affected {
		if page := r.byID[id]; page != nil {
			list = append(list, page)
		}
	}
	slices.SortFunc(list, func(a, b *Page) int {
		return cmp.Or(cmp.Compare(b.Month, a.Month), cmp.Compare(b.PageTotal.Clicks, a.PageTotal.Clicks), cmp.Compare(a.ID, b.ID))
	})
	return list
}

// Own is what a fix adds to the fixes before it. A page often has several
// problems, and its money belongs only to the first of them.
type Own struct {
	Month float64 // of the pages that no earlier fix touches
	Named int     // pages with visitors that an earlier fix touches, too
}

// Owns counts every page once, so that the sums of a list can be added up. The
// order stays as it is. Problems of the whole site have no money of their own.
func (r *Report) Owns(fixes []*Fix) []Own {
	owns := make([]Own, len(fixes))
	named := map[int32]bool{}
	for i, f := range fixes {
		if f.Issue.WholeSite {
			continue
		}
		mine := map[int32]bool{}
		for _, page := range r.Affected(f) {
			switch {
			case mine[page.ID] || page.PageTotal.Clicks == 0:
			case named[page.ID]:
				owns[i].Named++
			default:
				owns[i].Month += page.Month
			}
			mine[page.ID] = true
		}
		for id := range mine {
			named[id] = true
		}
	}
	return owns
}

// Half says how many pages bring half of the value.
func (r *Report) Half() int {
	sum := 0.0
	for i, p := range r.Pages {
		if sum += p.Month; sum >= r.Value.Month/2 {
			return i + 1
		}
	}
	return len(r.Pages)
}

// BrandShare is the part of clicks that came with the name of the company. The
// second result is false if Google did not tell.
func (r *Report) BrandShare() (float64, bool) {
	var brand, known int64
	for _, p := range r.Pages {
		if p.Brand != nil {
			brand += *p.Brand
			known += p.Known
		}
	}
	if known == 0 {
		return 0, false
	}
	return float64(brand) / float64(known), true
}

// Groups are two closed groups of leads next to each other.
type Groups struct {
	Window      int
	Before, Now store.Period
	Rows        []GroupPair
	Total       GroupPair // with the page unknown
	Linked      GroupPair // only known pages
	Fell        bool
}

// GroupPair is one landing page in both groups.
type GroupPair struct {
	Page        int32
	Path        string
	Before, Now store.GroupRow
}

// LastGroups finds the latest four weeks whose leads all had time to pay, and
// the four weeks before them. The second result is the day when the next group
// closes if there are no two closed groups yet.
func LastGroups(ctx context.Context, s *store.Store, site store.Site, window int, last *time.Time) (*Groups, *time.Time, error) {
	span, err := s.Span(ctx, site)
	if err != nil || span.FirstLead == nil {
		return nil, nil, err
	}
	if site.PaymentsUntil == nil {
		return nil, nil, nil
	}
	closed := site.LastClosedDay(window)
	to := closed
	if last != nil && last.Before(closed) {
		to = *last
	}
	g := &Groups{Window: window, Now: store.Period{From: to.AddDate(0, 0, 1-fourWeeks), To: to}}
	g.Before = g.Now.Before()
	if g.Before.From.Before(*span.FirstLead) {
		ready := site.PaymentsNeeded(span.FirstLead.AddDate(0, 0, 2*fourWeeks-1), window)
		return nil, &ready, nil
	}
	before, err := s.Group(ctx, site, g.Before, window)
	if err != nil {
		return nil, nil, err
	}
	now, err := s.Group(ctx, site, g.Now, window)
	if err != nil {
		return nil, nil, err
	}
	place := map[int32]int{}
	at := func(row store.GroupRow) *GroupPair {
		i, there := place[row.Page]
		if !there {
			i = len(g.Rows)
			place[row.Page] = i
			g.Rows = append(g.Rows, GroupPair{Page: row.Page, Path: row.Path})
		}
		return &g.Rows[i]
	}
	for _, row := range now {
		at(row).Now = row
		sum(&g.Total.Now, row)
		if row.Page != 0 {
			sum(&g.Linked.Now, row)
		}
	}
	for _, row := range before {
		at(row).Before = row
		sum(&g.Total.Before, row)
		if row.Page != 0 {
			sum(&g.Linked.Before, row)
		}
	}
	g.Fell = value.Drop(g.Total.Before.Sales, g.Total.Now.Sales)
	slices.SortStableFunc(g.Rows, func(a, b GroupPair) int {
		return cmp.Or(cmp.Compare(b.Now.Cents+b.Before.Cents, a.Now.Cents+a.Before.Cents), cmp.Compare(b.Now.Leads, a.Now.Leads), cmp.Compare(b.Now.Clicks, a.Now.Clicks))
	})
	return g, nil, nil
}

func sum(total *store.GroupRow, row store.GroupRow) {
	total.Clicks += row.Clicks
	total.Sessions += row.Sessions
	total.Leads += row.Leads
	total.Qualified += row.Qualified
	total.Payers += row.Payers
	total.Sales += row.Sales
	total.Cents += row.Cents
}
