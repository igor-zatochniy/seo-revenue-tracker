package web

import (
	"cmp"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

// numbers is a view with the report of the site.
type numbers struct {
	view
	*report.Report
	Site    store.Site // both of them have it
	Busy    bool
	Runs    map[string]store.Run
	Trouble []string
}

func (s *server) numbers(r *http.Request, v view, screen string) (numbers, error) {
	v.Screen = screen
	n := numbers{view: v, Site: v.Site}
	var err error
	if n.Report, err = s.report(r.Context(), v.Site); err != nil {
		return n, err
	}
	if n.Runs, err = s.Store.LastRuns(r.Context(), v.Site.ID); err != nil {
		return n, err
	}
	if s.Loader != nil {
		_, n.Busy = s.Loader.Progress(v.Site.ID)
	}
	for _, source := range []string{store.SearchConsole, store.Analytics} {
		if run, there := n.Runs[source]; there && run.Problem != "" && !(source == store.Analytics && v.Site.Analytics == "") {
			text := v.T("source "+source) + ": "
			if run.Problem == collect.WrongHost {
				text += v.T("problem host", run.Details)
			} else {
				text += v.T("problem " + run.Problem)
			}
			n.Trouble = append(n.Trouble, text)
		}
	}
	return n, nil
}

// Worth writes a value: money, or clicks while there are no orders.
func (n numbers) Worth(month float64) string {
	if n.Value.ByMoney {
		return n.Money(month)
	}
	return n.N(month, "click")
}

// ValueHead names the column with values.
func (n numbers) ValueHead() string {
	if n.Value.ByMoney {
		return n.T("value month")
	}
	return n.T("clicks month")
}

// CRM says whether the money of the site comes from its CRM.
func (n numbers) CRM() bool { return n.Site.Money == store.MoneyCRM }

// Fresh says up to which day the data is.
func (n numbers) Fresh() string {
	switch {
	case n.Span.LastSearch == nil:
		return ""
	case n.Span.LastAnalytics == nil || n.CRM():
		return n.T("fresh clicks", n.Day(*n.Span.LastSearch))
	}
	return n.T("fresh", n.Day(*n.Span.LastSearch), n.Day(*n.Span.LastAnalytics))
}

// Dates of the period that values are counted from.
func (n numbers) Dates() string { return n.Between(n.Period) }

type tile struct{ Label, Value, Note string }

type summaryPage struct {
	numbers
	Hero, HeroLabel string
	Gauge           *gauge
	Verdict         string
	Alarm           bool
	Worst           string // the section that fell the most
	Tiles           []tile
	Chart           *Chart
	First           []*report.Fix
	Overlap         bool // a page is in several of them
	Groups          *report.Groups
	Later           string
	// Client leaves out the advice to the person at the program.
	Client bool
}

// verdict chooses the words: a client reads only what happened.
func (p *summaryPage) verdict(key string, args ...any) string {
	if p.Client {
		key = "paper " + key
	}
	return p.T(key, args...)
}

func (s *server) summary(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "summary")
	if err != nil {
		return err
	}
	p := summaryPage{numbers: n}
	if n.Period.Empty() && !n.CRM() {
		s.show(w, r, http.StatusOK, "summary", p)
		return nil
	}
	if n.CRM() {
		err = s.companySummary(r, &p)
	} else {
		s.shopSummary(&p)
	}
	if err != nil {
		return err
	}
	if p.Chart, err = s.monthly(r, n); err != nil {
		return err
	}
	for _, fix := range n.Fixes[:min(5, len(n.Fixes))] {
		if fix.MoneyPoints > 0 {
			p.First = append(p.First, fix)
		}
	}
	p.Overlap = slices.ContainsFunc(n.Owns(p.First), func(own report.Own) bool { return own.Named > 0 })
	s.show(w, r, http.StatusOK, "summary", p)
	return nil
}

func (s *server) shopSummary(p *summaryPage) {
	now, before := p.Now, p.Before
	period := p.Between(p.NowPeriod)
	earlier := func(text string) string { return p.T("before", text) }
	p.Alarm = p.Fell
	if !p.Value.ByMoney {
		p.Gauge = p.gauge(before.Clicks, now.Clicks, func(n int64) string { return p.Num(n) }, 1, false, p.T("gauge weeks"))
		p.Hero, p.HeroLabel = p.Num(now.Clicks), p.T("hero clicks", period)
		p.Verdict = p.T("verdict more", p.N(before.Clicks, "click"))
	} else {
		p.Gauge = p.gauge(before.Cents, now.Cents, func(n int64) string { return p.Money(n) }, 100, p.Fell, p.T("gauge weeks"))
		p.Hero, p.HeroLabel = p.Money(now.Cents), p.T("hero money", period)
		was := p.Money(before.Cents)
		switch {
		case p.Fell:
			p.Verdict = p.verdict("verdict fell", was, p.Num(before.Orders), p.Num(now.Orders))
		case now.Orders < before.Orders && value.NoticeableFrom(before.Orders) < 0:
			p.Verdict = p.T("verdict few orders", was)
		case now.Orders < before.Orders:
			p.Verdict = p.T("verdict less", was, p.Num(now.Orders), p.Num(before.Orders), p.Num(value.NoticeableFrom(before.Orders)))
		default:
			p.Verdict = p.T("verdict more", was)
		}
		orders := tile{p.T("tile orders"), p.Num(now.Orders), earlier(p.Num(before.Orders))}
		if p.YearAgo != nil {
			orders.Note += ", " + p.T("year ago", p.Num(p.YearAgo.Orders))
		}
		p.Tiles = append(p.Tiles, orders)
	}
	// A section can fall while the others hide it in the sum.
	lost := int64(0)
	for _, section := range p.Sections {
		if fell := section.OrdersBefore - section.OrdersNow; section.Fell && fell > lost {
			lost = fell
			p.Worst = p.verdict("verdict section", p.SectionName(section.Name), p.Num(section.OrdersBefore), p.Num(section.OrdersNow))
		}
	}
	clicks := tile{p.T("tile clicks"), p.Num(now.Clicks), earlier(p.Num(before.Clicks))}
	if share, known := p.BrandShare(); known {
		clicks.Note += ", " + p.T("brand part", p.Pct(share))
	}
	p.Tiles = append(p.Tiles, clicks)
	if p.Value.ByMoney && now.Clicks > 0 {
		price := tile{p.T("tile click price"), p.Price(float64(now.Cents) / float64(now.Clicks)), ""}
		if before.Clicks > 0 {
			price.Note = earlier(p.Price(float64(before.Cents) / float64(before.Clicks)))
		}
		p.Tiles = append(p.Tiles, price)
		if now.AllCents > 0 {
			p.Tiles = append(p.Tiles, tile{p.T("tile share"), p.Pct(float64(now.Cents) / float64(now.AllCents)), p.T("tile share note")})
		}
	}
}

func (s *server) companySummary(r *http.Request, p *summaryPage) error {
	site := p.Site
	groups, ready, err := report.LastGroups(r.Context(), s.Store, site, site.WindowDays, nil)
	if err != nil {
		return err
	}
	if p.Groups = groups; groups == nil {
		p.Later = p.groupsWait(ready)
		return nil
	}
	now, before := groups.Total.Now, groups.Total.Before
	p.Hero, p.HeroLabel = p.Money(now.Cents), p.T("hero leads", p.Between(groups.Now), p.N(groups.Window, "day"))
	p.Verdict, p.Alarm = p.dealsVerdict(before.Sales, now.Sales), groups.Fell
	if groups.Fell {
		p.Verdict = p.verdict("verdict deals fell", p.Num(before.Sales), p.Num(now.Sales))
	}
	p.Gauge = p.gauge(before.Cents, now.Cents, func(n int64) string { return p.Money(n) }, 100, groups.Fell, p.T("gauge group"))
	earlier := func(text string) string { return p.T("before", text) }
	p.Tiles = []tile{
		{p.T("tile deals"), p.Num(now.Sales), earlier(p.Num(before.Sales))},
		{p.T("tile leads"), p.Num(now.Leads), earlier(p.Num(before.Leads))},
		{p.T("tile clicks"), p.Num(now.Clicks), earlier(p.Num(before.Clicks))},
	}
	return nil
}

// groupsWait explains why there is nothing to compare yet.
func (n numbers) groupsWait(ready *time.Time) string {
	site := n.Site
	switch {
	case ready != nil:
		return n.T("groups later", n.Day(*ready), n.N(site.WindowDays, "day"))
	case n.Span.FirstLead != nil && site.PaymentsUntil == nil:
		return n.T("groups no until")
	}
	return n.T("groups no leads")
}

// dealsVerdict says how much a change of a few deals means.
func (n numbers) dealsVerdict(before, now int64) string {
	switch limit := value.NoticeableFrom(before); {
	case value.Drop(before, now):
		return n.T("verdict deals fell", n.Num(before), n.Num(now))
	case limit < 0:
		return n.T("verdict few", n.N(before, "deal"))
	default:
		return n.T("verdict deals", n.N(before, "deal"), n.Num(limit))
	}
}

// monthly draws revenue, or clicks if there is no revenue to draw.
func (s *server) monthly(r *http.Request, n numbers) (*Chart, error) {
	if n.Span.LastSearch == nil {
		return nil, nil
	}
	to := *n.Span.LastSearch
	from := time.Date(to.Year(), to.Month()-12, 1, 0, 0, 0, 0, time.UTC)
	months, err := s.Store.Months(r.Context(), n.Site.ID, from, to)
	if err != nil {
		return nil, err
	}
	byMoney := n.Value.ByMoney && !n.CRM()
	// Before the site began, there is nothing to draw.
	months = months[max(0, slices.IndexFunc(months, func(m store.Month) bool { return m.Clicks > 0 || m.Orders > 0 })):]
	var columns []Column
	for _, m := range months {
		c := Column{Name: n.Month(m.Start), Label: monthNames[n.Lang][m.Start.Month()-1]}
		c.Year = yearUnder(m.Start, len(columns) == 0)
		days := m.Start.AddDate(0, 1, -1).Day()
		c.Part = m.SearchDays < days
		if byMoney {
			c.Part = m.AnalyticsDays < days
			c.Value, c.Text = float64(m.Cents), n.Money(m.Cents)
			c.Lines = []string{n.N(m.Orders, "order"), n.N(m.Clicks, "click")}
		} else {
			c.Value, c.Text = float64(m.Clicks), n.Num(m.Clicks)
		}
		columns = append(columns, c)
	}
	if byMoney {
		return draw("months", n.T("chart money"), n.T("revenue"), []string{n.T("orders"), n.T("clicks")}, columns), nil
	}
	return draw("months", n.T("chart clicks"), n.T("clicks"), nil, columns), nil
}

// yearUnder writes the year under January and under the first month, unless
// January comes right after it.
func yearUnder(month time.Time, first bool) string {
	if month.Month() == time.January || first && month.Month() != time.December {
		return strconv.Itoa(month.Year())
	}
	return ""
}

const perScreen = 50

type column struct {
	Key, Name string
	Sorted    bool
	Link      string
}

type pagesPage struct {
	numbers
	Rows         []*report.Page
	Columns      []column
	Query        string
	In           string
	From, To, Of int
	Back, Next   string
	Top          string // addresses to copy
	HasBrand     bool
}

func (s *server) pages(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "pages")
	if err != nil {
		return err
	}
	q := r.URL.Query()
	p := pagesPage{numbers: n, Query: strings.TrimSpace(q.Get("q")), In: q.Get("in")}
	_, p.HasBrand = n.BrandShare()
	rows := slices.Concat(n.Pages, n.NoClicks)
	needle := strings.ToLower(p.Query)
	rows = slices.DeleteFunc(rows, func(page *report.Page) bool {
		return needle != "" && !strings.Contains(strings.ToLower(page.Path), needle) || p.In != "" && page.Group != p.In
	})
	orders := map[string]func(*report.Page) float64{
		"value":   func(p *report.Page) float64 { return p.Month },
		"clicks":  func(p *report.Page) float64 { return float64(p.PageTotal.Clicks) },
		"leads":   func(p *report.Page) float64 { return float64(p.Leads) },
		"orders":  func(p *report.Page) float64 { return float64(p.PageTotal.Orders) },
		"revenue": func(p *report.Page) float64 { return float64(p.PageTotal.Cents) },
		"price":   func(p *report.Page) float64 { return p.PerClick },
		"brand":   brandShare,
		"issues":  func(p *report.Page) float64 { return float64(len(p.Issues)) },
	}
	sort := q.Get("sort")
	if orders[sort] == nil {
		sort = "value"
	}
	slices.SortStableFunc(rows, func(a, b *report.Page) int { return cmp.Compare(orders[sort](b), orders[sort](a)) })
	link := func(sort string, from int) string {
		u := url.Values{}
		for key, text := range map[string]string{"q": p.Query, "in": p.In} {
			if text != "" {
				u.Set(key, text)
			}
		}
		if sort != "value" {
			u.Set("sort", sort)
		}
		if from > 0 {
			u.Set("from", strconv.Itoa(from))
		}
		if len(u) == 0 {
			return at(v.Site, "pages")
		}
		return at(v.Site, "pages") + "?" + u.Encode()
	}
	add := func(key, name string) { p.Columns = append(p.Columns, column{key, name, key == sort, link(key, 0)}) }
	add("value", n.ValueHead())
	add("clicks", n.T("clicks"))
	if n.CRM() {
		add("leads", n.T("leads short"))
		add("orders", n.T("deals"))
	} else {
		add("orders", n.T("orders"))
	}
	add("revenue", n.T("revenue"))
	add("price", n.T("per click"))
	if p.HasBrand {
		add("brand", n.T("brand"))
	}
	add("issues", n.T("problems"))

	from, _ := strconv.Atoi(q.Get("from"))
	from = min(max(from, 0), max(0, len(rows)-1)) / perScreen * perScreen
	to := min(from+perScreen, len(rows))
	p.Rows, p.From, p.To, p.Of = rows[from:to], from+1, to, len(rows)
	if from > 0 {
		p.Back = link(sort, from-perScreen)
		if from == perScreen {
			p.Back = link(sort, 0)
		}
	}
	if to < len(rows) {
		p.Next = link(sort, to)
	}
	var top []string
	for _, page := range n.Pages[:min(50, len(n.Pages))] {
		top = append(top, page.URL)
	}
	p.Top = strings.Join(top, "\n")
	s.show(w, r, http.StatusOK, "pages", p)
	return nil
}

func brandShare(p *report.Page) float64 {
	if p.Brand == nil || p.Known == 0 {
		return -1
	}
	return float64(*p.Brand) / float64(p.Known)
}

// BrandOf is the share of clicks with the name of the company, or a dash.
func (p pagesPage) BrandOf(page *report.Page) string {
	if share := brandShare(page); share >= 0 {
		return p.Pct(share)
	}
	return "—"
}

type pageProblem struct{ Kind, Title, Code string }

type pagePage struct {
	numbers
	Page     store.Page
	Total    *report.Page
	Clicks   *Chart
	Earned   *Chart
	Position *curve
	Months   []store.PageMonth
	Problems []pageProblem
}

func (s *server) page(w http.ResponseWriter, r *http.Request, v view) error {
	id, err := strconv.ParseInt(r.PathValue("page"), 10, 32)
	if err != nil {
		return store.ErrNotFound
	}
	page, err := s.Store.Page(r.Context(), v.Site.ID, int32(id))
	if err != nil {
		return err
	}
	n, err := s.numbers(r, v, "pages")
	if err != nil {
		return err
	}
	p := pagePage{numbers: n, Page: page, Total: n.Report.Page(page.ID)}
	if last := n.Span.LastSearch; last != nil {
		from := time.Date(last.Year(), last.Month()-12, 1, 0, 0, 0, 0, time.UTC)
		if p.Months, err = s.Store.PageMonths(r.Context(), v.Site.ID, page.ID, from, *last); err != nil {
			return err
		}
		p.Months = p.Months[max(0, slices.IndexFunc(p.Months, func(m store.PageMonth) bool { return m.Impressions > 0 || m.Orders > 0 })):]
	}
	var clicks, earned []Column
	for i, m := range p.Months {
		c := Column{Name: n.Month(m.Start), Label: monthNames[n.Lang][m.Start.Month()-1]}
		c.Year = yearUnder(m.Start, i == 0)
		c.Part = i == len(p.Months)-1 && n.Span.LastSearch.AddDate(0, 0, 1).Day() != 1
		c.Value, c.Text = float64(m.Clicks), n.N(m.Clicks, "click")
		clicks = append(clicks, c)
		c.Value, c.Text, c.Lines = float64(m.Cents), n.Money(m.Cents), []string{n.N(m.Orders, "order")}
		earned = append(earned, c)
	}
	p.Clicks = draw("clicks", n.T("page clicks"), n.T("clicks"), nil, clicks)
	if !n.CRM() {
		p.Earned = draw("money", n.T("page money"), n.T("revenue"), []string{n.T("orders")}, earned)
	}
	p.Position = n.curve(p.Months, p.Total != nil && p.Total.Drop != nil && p.Total.Drop.Why == report.Lower)
	if n.Audit != nil {
		codes, err := s.Store.PageIssues(r.Context(), v.Site.ID, page.ID)
		if err != nil {
			return err
		}
		for _, fix := range slices.Concat(n.Fixes, n.Review) {
			if slices.Contains(codes, fix.Code) && !fix.Issue.WholeSite {
				p.Problems = append(p.Problems, pageProblem{fix.Kind, fix.Title, fix.Code})
			}
		}
	}
	s.show(w, r, http.StatusOK, "page", p)
	return nil
}

// HowClick puts the numbers of the page into the formula of its value.
func (p pagePage) HowClick() string {
	t := p.Total
	return p.T("how click text", p.Money(t.PageTotal.Cents), p.N(t.PageTotal.Clicks, "from clicks"), p.Money(t.SectionOrder), p.N(t.SectionClicks, "click"))
}

// HowMonth says which month was taken as an ordinary one.
func (p pagePage) HowMonth() string {
	t := p.Total
	average := float64(t.PageTotal.Clicks) / float64(max(1, p.Period.Days())) * value.DaysInMonth
	if float64(t.PageTotal.Recent) >= average && p.Period.Days() >= value.DaysInMonth {
		return p.T("how month recent", p.N(average, "click"))
	}
	return p.T("how month usual", p.N(t.PageTotal.Recent, "click"))
}

type fixesPage struct {
	numbers
	ByPages bool
	List    []fixLine
	Aside   []fixLine
	Doubts  []fixLine
	Auditor string
}

type fixLine struct {
	*report.Fix
	Place, Other int
	Top          []*report.Page
	More         int
	Silent       int // pages without visitors from Google
}

const topPages = 8

func (s *server) fixes(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "fixes")
	if err != nil {
		return err
	}
	p := fixesPage{numbers: n, ByPages: r.URL.Query().Get("by") == "pages"}
	line := func(f *report.Fix) fixLine {
		l := n.line(f, topPages)
		if p.ByPages {
			l.Place, l.Other = l.Other, l.Place
		}
		return l
	}
	for _, fix := range n.Fixes {
		p.List = append(p.List, line(fix))
	}
	for _, fix := range n.Aside {
		if p.ByPages {
			p.List = append(p.List, line(fix))
		} else {
			p.Aside = append(p.Aside, line(fix))
		}
	}
	if p.ByPages {
		slices.SortStableFunc(p.List, func(a, b fixLine) int { return cmp.Compare(a.Place, b.Place) })
	}
	for _, fix := range n.Review {
		if l := line(fix); l.WithData > 0 {
			p.Doubts = append(p.Doubts, l)
		}
	}
	if n.Audit != nil && !s.Demo {
		if c, _, _ := s.auditorClient(); c != nil {
			p.Auditor = c.Address() + "/audits/" + n.Audit.AuditID
		}
	}
	s.show(w, r, http.StatusOK, "fixes", p)
	return nil
}

// line finds the most valuable pages of a fix.
func (n numbers) line(f *report.Fix, pages int) fixLine {
	l := fixLine{Fix: f, Place: f.PlaceByMoney, Other: f.PlaceByPages}
	if !f.Issue.WholeSite {
		visited := slices.DeleteFunc(n.Affected(f), func(page *report.Page) bool { return page.PageTotal.Clicks == 0 })
		l.Top = visited[:min(pages, len(visited))]
		l.More = len(visited) - len(l.Top)
		l.Silent = max(0, int(f.Issue.Pages)-len(visited))
	}
	return l
}

// Of is the number of pages that a fix touches, with the unnamed ones.
func (f fixLine) Of() int { return max(int(f.Issue.Pages), f.WithData) }

type part struct {
	Name, Why string
	Class     string
	Orders    int64
	Cents     int64
	Share     float64
	X, Width  string
}

type shopLine struct {
	store.Month
	Shop store.ShopMonth
	Has  bool
}

// Sees is the part of the shop's orders that GA4 knows about.
func (l shopLine) Sees() float64 {
	if l.Shop.Orders == 0 {
		return 0
	}
	return float64(l.AllOrders) / float64(l.Shop.Orders)
}

type registerLine struct {
	store.RegisterMonth
	First bool
	Rows  int
	Sum   int64 // of the month, only in its first line
}

type checkPage struct {
	numbers
	Parts      []part
	Shop       []shopLine
	Notes      []string
	Fine       bool
	Journal    []store.Run
	Register   []registerLine
	Currencies []string
	Leads      []store.LeadChannel
}

func (s *server) check(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "check")
	if err != nil {
		return err
	}
	p := checkPage{numbers: n}
	for _, source := range []string{store.SearchConsole, store.Analytics, store.Auditor, store.Leads, store.Deals, store.Payments} {
		if run, there := n.Runs[source]; there {
			p.Journal = append(p.Journal, run)
		}
	}
	if n.CRM() {
		err = s.checkCompany(r, &p)
	} else {
		err = s.checkShop(r, &p)
	}
	if err != nil {
		return err
	}
	s.show(w, r, http.StatusOK, "check", p)
	return nil
}

func (s *server) checkShop(r *http.Request, p *checkPage) error {
	site := p.Site
	if p.Total.Cents > 0 {
		lost := p.Lost()
		p.Parts = []part{
			{Name: p.T("check with"), Class: "with", Orders: p.WithClicks.Orders, Cents: p.WithClicks.Cents},
			{Name: p.T("check without"), Why: p.T("check without why"), Class: "without", Orders: p.WithoutClick.Orders, Cents: p.WithoutClick.Cents},
			{Name: p.T("check unlinked"), Class: "unlinked", Orders: p.Unlinked.Orders, Cents: p.Unlinked.Cents},
		}
		// Rounding of each row to cents can leave a few of them.
		if lost.Orders != 0 || lost.Cents*200 > p.Total.Cents || lost.Cents*200 < -p.Total.Cents {
			p.Parts = append(p.Parts, part{Name: p.T("check lost"), Why: p.T("check lost why"), Class: "lost", Orders: lost.Orders, Cents: lost.Cents})
		}
		x := 0.0
		for i := range p.Parts {
			part := &p.Parts[i]
			part.Share = float64(part.Cents) / float64(p.Total.Cents)
			part.X, part.Width = share(100*x), share(100*max(0, part.Share))
			x += max(0, part.Share)
		}
	}
	if last := p.Span.LastAnalytics; last != nil && site.Analytics != "" {
		from := time.Date(last.Year(), last.Month()-12, 1, 0, 0, 0, 0, time.UTC)
		months, err := s.Store.Months(r.Context(), site.ID, from, *last)
		if err != nil {
			return err
		}
		typed, err := s.Store.ShopMonths(r.Context(), site.ID)
		if err != nil {
			return err
		}
		for _, month := range slices.Backward(months) {
			if month.AnalyticsDays < month.Start.AddDate(0, 1, -1).Day() {
				continue // the shop's report for a part of a month would not match
			}
			line := shopLine{Month: month}
			for _, t := range typed {
				if t.Month.Equal(month.Start) {
					line.Shop, line.Has = t, true
				}
			}
			p.Shop = append(p.Shop, line)
		}
	}
	run := p.Runs[store.Analytics]
	for _, note := range run.Notes {
		p.Notes = append(p.Notes, p.T("note "+note))
	}
	p.Fine = len(run.Notes) == 0 && run.Problem == "" && run.ID != 0
	if site.QueryPages {
		p.Notes = append(p.Notes, p.T("note query"))
	}
	if site.AnalyticsHost != "" {
		p.Notes = append(p.Notes, p.T("note host", site.AnalyticsHost))
	}
	if _, known := p.BrandShare(); !known && len(p.Pages) > 0 {
		p.Notes = append(p.Notes, p.T("note brand"))
	}
	return nil
}

func (s *server) checkCompany(r *http.Request, p *checkPage) error {
	site := p.Site
	lines, err := s.Store.Register(r.Context(), site)
	if err != nil {
		return err
	}
	for i, line := range lines {
		next := registerLine{RegisterMonth: line}
		if i == 0 || !lines[i-1].Start.Equal(line.Start) || lines[i-1].Currency != line.Currency {
			next.First = true
			for _, other := range lines[i:] {
				if other.Start.Equal(line.Start) && other.Currency == line.Currency {
					next.Rows++
					next.Sum += other.Net()
				}
			}
		}
		p.Register = append(p.Register, next)
	}
	if p.Currencies, err = s.Store.OtherCurrencies(r.Context(), site); err != nil {
		return err
	}
	if !p.Period.Empty() {
		p.Leads, err = s.Store.LeadChannels(r.Context(), site, p.Period)
	}
	return err
}

func (s *server) saveShop(w http.ResponseWriter, r *http.Request, v view) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	var months []store.ShopMonth
	var clear []time.Time
	for name := range r.PostForm {
		text, found := strings.CutPrefix(name, "orders-")
		if !found {
			continue
		}
		month, err := time.Parse("2006-01", text)
		if err != nil {
			continue
		}
		count := strings.TrimSpace(r.PostFormValue(name))
		amount := strings.TrimSpace(r.PostFormValue("revenue-" + text))
		if count == "" && amount == "" {
			clear = append(clear, month)
			continue
		}
		orders, countOK := readNumber(count)
		revenue, amountOK := readNumber(amount)
		badCount := count != "" && (!countOK || orders < 0 || orders > 1e9 || math.Trunc(orders) != orders)
		badAmount := amount != "" && (!amountOK || math.Abs(revenue) > 1e13)
		if badCount || badAmount {
			back(w, r, at(v.Site, "check"), "failed", "shop numbers")
			return nil
		}
		months = append(months, store.ShopMonth{Month: month, Orders: int32(orders), Cents: int64(math.Round(revenue * 100))})
	}
	if err := s.Store.SaveShopMonths(r.Context(), v.Site.ID, months, clear); err != nil {
		return err
	}
	back(w, r, at(v.Site, "check"), "done", "saved")
	return nil
}

// Commas and dots can mark thousands or decimals, but not both in one number.
var shopNumber = regexp.MustCompile(`^[+-]?(?:` +
	`[0-9]+|[0-9]*[.,][0-9]{1,2}|` +
	`[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]{1,2})?|` +
	`[0-9]{1,3}(?:\.[0-9]{3})+(?:,[0-9]{1,2})?)$`)

// readNumber understands 12,345.60 and 12 345,60.
func readNumber(text string) (float64, bool) {
	text = strings.NewReplacer("−", "-", " ", "", nbsp, "", "\u202f", "").Replace(strings.TrimSpace(text))
	const signs = "$€£₴"
	text = strings.Trim(text, signs)
	if rest, ok := strings.CutPrefix(text, "-"); ok {
		text = "-" + strings.TrimLeft(rest, signs)
	}
	if !shopNumber.MatchString(text) {
		return 0, false
	}
	point := strings.LastIndexAny(text, ".,")
	if point >= 0 && len(text)-point-1 != 3 { // three digits after it are thousands
		text = strings.NewReplacer(".", "", ",", "").Replace(text[:point]) + "." + text[point+1:]
	} else {
		text = strings.NewReplacer(".", "", ",", "").Replace(text)
	}
	value, err := strconv.ParseFloat(text, 64)
	return value, err == nil
}
