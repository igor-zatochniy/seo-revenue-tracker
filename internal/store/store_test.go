package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
)

func date(text string) time.Time {
	day, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return day
}

func addSite(t *testing.T, s *store.Store, change func(*store.Site)) store.Site {
	t.Helper()
	site := store.Site{Name: "demo.example", Origin: "https://demo.example", SearchConsole: "sc-domain:demo.example", Analytics: "properties/1", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60}
	if change != nil {
		change(&site)
	}
	id, err := s.AddSite(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	site.ID = id
	saved, err := s.Site(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func pageIDs(t *testing.T, s *store.Store, site int32, urls ...string) []int32 {
	t.Helper()
	index, err := s.Index(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	var addresses []pages.Address
	for _, url := range urls {
		a, ok := pages.Parse(url)
		if !ok {
			t.Fatalf("%s is not a page", url)
		}
		addresses = append(addresses, a)
	}
	if err := index.Add(t.Context(), addresses); err != nil {
		t.Fatal(err)
	}
	ids := make([]int32, len(urls))
	for i, a := range addresses {
		if ids[i] = index.ID(a.Key); ids[i] == 0 {
			t.Fatalf("%s has no number", urls[i])
		}
	}
	return ids
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadingAgainDoesNotChangeTheSums(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	long := "https://demo.example/" + strings.Repeat("довгий-шлях/", 400)
	ids := pageIDs(t, s, site.ID, "https://demo.example/shoes/", "https://demo.example/shoes/red/", long)
	if again := pageIDs(t, s, site.ID, "https://www.demo.example/shoes", "https://demo.example/shoes/red/#top", long); again[0] != ids[0] || again[1] != ids[1] || again[2] != ids[2] {
		t.Fatalf("%v and %v", ids, again)
	}
	brand := int32(3)
	first, second := date("2026-11-01"), date("2026-11-02")
	for range 3 {
		check(t, s.SaveSearchDay(ctx, site.ID, first, store.SearchTotal{Clicks: 16, Impressions: 200}, []store.SearchRow{{Page: ids[0], Clicks: 10, Impressions: 100, Position: 3, Brand: &brand}, {Page: ids[1], Clicks: 5, Impressions: 90, Position: 9}}))
		check(t, s.SaveSearchDay(ctx, site.ID, second, store.SearchTotal{Clicks: 7, Impressions: 70}, []store.SearchRow{{Page: ids[0], Clicks: 7, Impressions: 70, Position: 4}}))
		check(t, s.SaveLandingDays(ctx, site, first, second, []store.LandingTotal{{Day: first, Sessions: 14, Orders: 3, Cents: 9000, AllSessions: 40, AllOrders: 8, AllCents: 20000}},
			[]store.LandingRow{{Day: first, Page: ids[0], Sessions: 9, Orders: 1, Cents: 5000}, {Day: first, Page: ids[2], Sessions: 1, Orders: 1, Cents: 3000}, {Day: first, Sessions: 4, Orders: 1, Cents: 1000}}))
	}
	p := store.Period{From: first, To: second}
	sums, err := s.Sums(ctx, site.ID, p)
	check(t, err)
	if want := (store.Sums{Clicks: 23, Impressions: 270, Sessions: 14, Orders: 3, Cents: 9000, AllSessions: 40, AllOrders: 8, AllCents: 20000, Days: 2}); sums != want {
		t.Errorf("%+v", sums)
	}
	totals, err := s.PageTotals(ctx, site, p)
	check(t, err)
	unlinked, err := s.Unlinked(ctx, site.ID, p)
	check(t, err)
	money := unlinked.Cents
	for _, page := range totals {
		money += page.Cents
	}
	if money != sums.Cents {
		t.Errorf("pages and the rest give %d, and the total is %d", money, sums.Cents)
	}
	if len(totals) != 3 || totals[0].Clicks != 17 || *totals[0].Brand != 3 || totals[0].Known != 10 || totals[1].Brand != nil || totals[2].Clicks != 0 || totals[2].Cents != 3000 {
		t.Errorf("%+v", totals)
	}
	loaded, err := s.LoadedDays(ctx, site.ID, store.Analytics)
	check(t, err)
	if !loaded[first] || !loaded[second] || len(loaded) != 2 {
		t.Errorf("a day without visits counts as loaded, too: %v", loaded)
	}
	months, err := s.Months(ctx, site.ID, first, second)
	check(t, err)
	if len(months) != 1 || months[0].Orders != 3 || months[0].Days != 2 {
		t.Errorf("%+v", months)
	}
	history, err := s.PageMonths(ctx, site.ID, ids[0], date("2026-10-15"), second)
	check(t, err)
	if len(history) != 2 || history[0].Clicks != 0 || history[1].Clicks != 17 || history[1].Cents != 5000 || history[1].Position == nil || *history[1].Position < 3.4 || *history[1].Position > 3.5 {
		t.Errorf("%+v", history)
	}
}

func TestFailedDayLeavesTheOldOne(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	ids := pageIDs(t, s, site.ID, "https://demo.example/")
	day := date("2026-11-01")
	check(t, s.SaveSearchDay(ctx, site.ID, day, store.SearchTotal{Clicks: 5, Impressions: 10}, []store.SearchRow{{Page: ids[0], Clicks: 5, Impressions: 10}}))
	if err := s.SaveSearchDay(ctx, site.ID, day, store.SearchTotal{Clicks: 9, Impressions: 10}, []store.SearchRow{{Page: ids[0], Clicks: 9}, {Page: ids[0], Clicks: 9}}); err == nil {
		t.Fatal("the same page twice in one day was accepted")
	}
	sums, err := s.Sums(ctx, site.ID, store.Period{From: day, To: day})
	check(t, err)
	totals, err := s.PageTotals(ctx, site, store.Period{From: day, To: day})
	check(t, err)
	if sums.Clicks != 5 || totals[0].Clicks != 5 {
		t.Errorf("%+v %+v", sums, totals)
	}
}

func TestMonthWithGapsInGA4(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	first, last := date("2026-11-01"), date("2026-11-30")
	check(t, s.SaveLandingDays(ctx, site, first, last.AddDate(0, 0, -1), nil, nil))
	check(t, s.SaveSearchDay(ctx, site.ID, last, store.SearchTotal{Clicks: 1}, nil))
	months, err := s.Months(ctx, site.ID, first, last)
	check(t, err)
	if len(months) != 1 || months[0].AnalyticsDays != 29 || months[0].SearchDays != 1 {
		t.Errorf("a day of clicks cannot fill a gap in GA4: %+v", months)
	}
}

func TestGA4PathFindsTheRightHost(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	ids := pageIDs(t, s, site.ID, "https://demo.example/about", "https://blog.demo.example/about/", "https://blog.demo.example/post", "https://demo.example/")
	day := date("2026-11-01")
	check(t, s.SaveSearchDay(ctx, site.ID, day, store.SearchTotal{}, []store.SearchRow{{Page: ids[0], Clicks: 1}, {Page: ids[1], Clicks: 9}}))
	landings, err := s.Landings(ctx, site.ID)
	check(t, err)
	if landings["/about"] != ids[1] || landings["/post"] != ids[2] || landings[""] != ids[3] {
		t.Errorf("%v, pages %v", landings, ids)
	}
}

func TestValuePeriod(t *testing.T) {
	at := func(text string) *time.Time { day := date(text); return &day }
	shop := store.Site{Money: store.MoneyGA4, WindowDays: 60}
	b2b := store.Site{Money: store.MoneyCRM, WindowDays: 60, PaymentsUntil: at("2026-11-30")}
	for name, c := range map[string]struct {
		site       store.Site
		span       store.Span
		from, to   string
		daysInside int
	}{
		"a year at most":             {shop, store.Span{FirstSearch: at("2025-08-01"), LastSearch: at("2026-12-25"), LastAnalytics: at("2026-12-27"), FirstOrder: at("2025-08-01")}, "2025-12-26", "2026-12-25", 365},
		"since the first purchase":   {shop, store.Span{FirstSearch: at("2025-08-01"), LastSearch: at("2026-12-25"), LastAnalytics: at("2026-12-24"), FirstOrder: at("2026-10-01")}, "2026-10-01", "2026-12-24", 85},
		"clicks only":                {shop, store.Span{FirstSearch: at("2026-12-01"), LastSearch: at("2026-12-25")}, "2026-12-01", "2026-12-25", 25},
		"leads that had time to pay": {b2b, store.Span{FirstSearch: at("2025-08-01"), LastSearch: at("2026-12-25"), FirstLead: at("2026-08-03")}, "2026-08-03", "2026-10-01", 60},
		"nothing yet":                {shop, store.Span{}, "", "", 0},
		"no lead had time to pay":    {b2b, store.Span{FirstSearch: at("2025-08-01"), LastSearch: at("2026-12-25"), FirstLead: at("2026-11-20")}, "", "", 0},
	} {
		p := c.span.ValuePeriod(c.site)
		if p.Empty() != (c.from == "") || !p.Empty() && (!p.From.Equal(date(c.from)) || !p.To.Equal(date(c.to))) || !p.Empty() && p.Days() != c.daysInside {
			t.Errorf("%s: %v – %v, %d days", name, p.From, p.To, p.Days())
		}
	}
}

// load reads CSV text and puts it into the database.
func load(t *testing.T, s *store.Store, site store.Site, text string, commit, overwrite bool) store.Imported {
	t.Helper()
	zone, err := time.LoadLocation(site.TimeZone)
	check(t, err)
	file, err := crm.Read(strings.NewReader(text), zone)
	check(t, err)
	if len(file.Rejected) > 0 {
		t.Fatalf("%+v", file.Rejected)
	}
	done, err := s.Import(t.Context(), site, []*crm.File{file}, commit, overwrite)
	check(t, err)
	return done[0]
}

const (
	leadColumns    = "lead_key,created_at,source,medium,landing_url,form_path,qualified_at,updated_at\n"
	dealColumns    = "deal_key,lead_key,status,won_at,amount_minor,currency,updated_at\n"
	paymentColumns = "event_key,deal_key,kind,posted_at,amount_minor,currency\n"

	controlLead     = leadColumns + "L42,2026-09-01T10:00:00Z,google,organic,https://demo.example/erp/,/contact/,2026-09-03T12:00:00Z,2026-09-03T12:00:00Z\n"
	controlDeal     = dealColumns + "D9,L42,won,2026-09-10T09:00:00Z,150000,USD,2026-09-10T09:00:00Z\n"
	controlPayments = paymentColumns + "E1,D9,payment,2026-09-12T12:00:00Z,60000,USD\nE2,D9,payment,2026-09-21T12:00:00Z,90000,USD\nE3,D9,refund,2026-09-25T12:00:00Z,10000,USD\n"
)

func crmSite(site *store.Site) {
	until := date("2026-12-31")
	site.Money, site.PaymentsUntil, site.Analytics = store.MoneyCRM, &until, ""
}

var september = store.Period{From: date("2026-09-01"), To: date("2026-09-30")}

// The control example of the specification: a visit from Google to /erp/, two
// payments of $600 and $900, and a refund of $100.
func TestControlExampleGives1400(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, crmSite)

	// Files come in the worst order: payments before their deal and lead.
	waiting := load(t, s, site, controlPayments, true, false)
	if len(waiting.Places) != 1 || waiting.Places[0].Name != store.PlaceNoDeal || waiting.Places[0].Net() != 140000 {
		t.Errorf("%+v", waiting.Places)
	}
	load(t, s, site, controlDeal, true, false)
	preview := load(t, s, site, controlLead, false, false)
	if preview.New != 1 {
		t.Errorf("%+v", preview)
	}
	if rows, err := s.Group(ctx, site, september, 60); err != nil || len(rows) != 0 {
		t.Errorf("a preview left data behind: %+v, %v", rows, err)
	}
	load(t, s, site, controlLead, true, false)
	for range 2 {
		rows, err := s.Group(ctx, site, september, 60)
		check(t, err)
		if len(rows) != 1 || rows[0].Path != "/erp/" || rows[0].Leads != 1 || rows[0].Qualified != 1 || rows[0].Sales != 1 || rows[0].Payers != 1 || rows[0].Cents != 140000 {
			t.Fatalf("%+v", rows)
		}
		// The same files again change nothing.
		for _, text := range []string{controlLead, controlDeal, controlPayments} {
			if done := load(t, s, site, text, true, false); done.New != 0 || done.Changed != 0 || done.Older != 0 || len(done.Conflicts) != 0 || done.Same == 0 {
				t.Errorf("%+v", done)
			}
		}
	}
	// Clicks from Search Console never change the money.
	ids := pageIDs(t, s, site.ID, "https://demo.example/erp/", "https://demo.example/contact/")
	check(t, s.SaveSearchDay(ctx, site.ID, date("2026-09-01"), store.SearchTotal{Clicks: 100}, []store.SearchRow{{Page: ids[0], Clicks: 60}, {Page: ids[1], Clicks: 40}}))
	totals, err := s.PageTotals(ctx, site, september)
	check(t, err)
	if len(totals) != 2 || totals[0].Cents != 140000 || totals[0].Orders != 1 || totals[0].Leads != 1 || totals[1].Cents != 0 {
		t.Errorf("%+v", totals)
	}
	register, err := s.Register(ctx, site)
	check(t, err)
	if len(register) != 1 || register[0].Name != store.PlacePage || register[0].Paid != 150000 || register[0].Refunded != -10000 || register[0].Events != 3 {
		t.Errorf("%+v", register)
	}
}

// Three files at once, in any order, show the same picture as one by one.
func TestPreviewOfAllFilesTogether(t *testing.T) {
	s := storetest.Open(t)
	site := addSite(t, s, crmSite)
	var files []*crm.File
	for _, text := range []string{controlPayments, controlLead, controlDeal} {
		file, err := crm.Read(strings.NewReader(text), time.UTC)
		check(t, err)
		files = append(files, file)
	}
	done, err := s.Import(t.Context(), site, files, false, false)
	check(t, err)
	if places := done[0].Places; len(places) != 1 || places[0].Name != store.PlacePage || places[0].Net() != 140000 || done[1].New != 1 || done[2].New != 1 {
		t.Errorf("%+v", done)
	}
	if register, err := s.Register(t.Context(), site); err != nil || len(register) != 0 {
		t.Errorf("a preview left data behind: %+v, %v", register, err)
	}
}

func TestPaymentWithAnotherAmountNeedsADecision(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, crmSite)
	for _, text := range []string{controlLead, controlDeal, controlPayments} {
		load(t, s, site, text, true, false)
	}
	other := paymentColumns + "E1,D9,payment,2026-09-12T12:00:00Z,61000,USD\nE2,D9,payment,2026-09-21T12:00:00Z,90000,USD\n"
	kept := load(t, s, site, other, true, false)
	if len(kept.Conflicts) != 1 || kept.Conflicts[0].OldCents != 60000 || kept.Conflicts[0].NewCents != 61000 || kept.Same != 1 || kept.Changed != 0 {
		t.Errorf("%+v", kept)
	}
	money := func() int64 {
		rows, err := s.Group(ctx, site, september, 60)
		check(t, err)
		return rows[0].Cents
	}
	if got := money(); got != 140000 {
		t.Errorf("a disputed payment changed the sum to %d", got)
	}
	taken := load(t, s, site, other, true, true)
	if taken.Changed != 1 || money() != 141000 {
		t.Errorf("%+v, sum %d", taken, money())
	}
}

func TestNewerCRMVersionWithSameValues(t *testing.T) {
	s := storetest.Open(t)
	site := addSite(t, s, crmSite)
	for _, original := range []string{controlLead, controlDeal} {
		load(t, s, site, original, true, false)
		version := func(day string) string {
			return original[:strings.LastIndex(original, ",")+1] + day + "T12:00:00Z\n"
		}
		latest := version("2026-09-15")
		if done := load(t, s, site, latest, false, false); done.Changed != 1 {
			t.Errorf("preview hides the newer version: %+v", done)
		}
		if done := load(t, s, site, latest, true, false); done.Changed != 1 {
			t.Errorf("new timestamp not counted: %+v", done)
		}
		if done := load(t, s, site, latest, true, false); done.Same != 1 {
			t.Errorf("repeated import: %+v", done)
		}
		late := strings.NewReplacer("google", "bing", "150000", "90000").Replace(version("2026-09-12"))
		if done := load(t, s, site, late, true, false); done.Older != 1 {
			t.Errorf("accepted outdated values: %+v", done)
		}
	}
}

func TestOnlyANewerVersionChangesALead(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, crmSite)
	load(t, s, site, controlLead, true, false)
	older := leadColumns + "L42,2026-09-01T10:00:00Z,bing,organic,https://demo.example/crm/,,,2026-09-02T12:00:00Z\n"
	if done := load(t, s, site, older, true, false); done.Older != 1 || done.Changed != 0 {
		t.Errorf("%+v", done)
	}
	newer := strings.ReplaceAll(older, "2026-09-02T12", "2026-09-04T12")
	if done := load(t, s, site, newer, true, false); done.Changed != 1 {
		t.Errorf("%+v", done)
	}
	if rows, err := s.Group(ctx, site, september, 60); err != nil || len(rows) != 0 {
		t.Errorf("the lead is from Bing now: %+v, %v", rows, err)
	}
}

func TestOneLeadWithTwoDealsAndTheEdgesOfTheWindow(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, crmSite)
	load(t, s, site, leadColumns+`L1,2026-09-01T10:00:00Z,google,organic,/erp/,,,2026-09-01T10:00:00Z
L2,2026-09-02T10:00:00Z,google,organic,/crm/,,,2026-09-02T10:00:00Z
L3,2026-09-03T10:00:00Z,google,cpc,/erp/,,,2026-09-03T10:00:00Z
L4,2026-09-04T10:00:00Z,,,/erp/,,,2026-09-04T10:00:00Z
L5,2026-09-05T10:00:00Z,google,organic,,,,2026-09-05T10:00:00Z
L6,2026-09-06T10:00:00Z,google,organic,https://partner.example/erp/,,,2026-09-06T10:00:00Z
`, true, false)
	load(t, s, site, dealColumns+`A,L1,won,,,,2026-09-10T10:00:00Z
B,L1,won,,,,2026-09-10T10:00:00Z
C,L2,won,,,,2026-09-10T10:00:00Z
D,L2,won,,,,2026-09-10T10:00:00Z
E,L3,won,,,,2026-09-10T10:00:00Z
F,L4,won,,,,2026-09-10T10:00:00Z
G,L5,won,,,,2026-09-10T10:00:00Z
H,L6,won,,,,2026-09-10T10:00:00Z
`, true, false)
	load(t, s, site, paymentColumns+`P1,A,payment,2026-09-12T10:00:00Z,100,USD
P2,B,payment,2026-09-12T10:00:00Z,200,USD
P3,A,payment,2026-10-31T09:59:59Z,1000,USD
P4,A,payment,2026-10-31T10:00:00Z,5000,USD
P5,C,payment,2026-09-02T10:00:00Z,300,USD
P6,C,payment,2026-09-02T09:59:59Z,7000,USD
P7,D,payment,2026-09-12T10:00:00Z,400,EUR
P8,E,payment,2026-09-12T10:00:00Z,900,USD
P9,F,payment,2026-09-12T10:00:00Z,800,USD
P10,G,payment,2026-09-12T10:00:00Z,50,USD
P11,H,payment,2026-09-12T10:00:00Z,60,USD
`, true, false)
	rows, err := s.Group(ctx, site, september, 60)
	check(t, err)
	got := map[string]store.GroupRow{}
	for _, row := range rows {
		got[row.Path] = row
	}
	// The end of the window does not count, its start does.
	if erp := got["/erp/"]; erp.Leads != 1 || erp.Sales != 2 || erp.Payers != 1 || erp.Cents != 1300 {
		t.Errorf("/erp/: %+v", erp)
	}
	if row := got["/crm/"]; row.Sales != 1 || row.Cents != 300 {
		t.Errorf("/crm/: %+v", row)
	}
	if row := got[""]; row.Page != 0 || row.Leads != 2 || row.Cents != 110 {
		t.Errorf("without a page: %+v", row)
	}
	if others, err := s.OtherCurrencies(ctx, site); err != nil || len(others) != 1 || others[0] != "EUR" {
		t.Errorf("%v, %v", others, err)
	}
	channels, err := s.LeadChannels(ctx, site, september)
	check(t, err)
	if len(channels) != 3 || channels[0].Source != "google" || channels[0].Medium != "organic" || channels[0].Leads != 4 || channels[0].NoPage != 2 {
		t.Errorf("%+v", channels)
	}
}

func TestAuditTakesThePlaceOfThePreviousOne(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	ids := pageIDs(t, s, site.ID, "https://demo.example/shoes/red/")
	score := float32(94.5)
	issue := store.Issue{Code: "noindex", Kind: "noindex", Priority: "high", Title: "t", Weight: 50, Points: 0.1, Pages: 2,
		Addresses: []store.IssuePage{{Key: "demo.example/shoes/red", URL: "/shoes/red/", Details: "meta robots"}, {Key: "demo.example/new", URL: "/new/"}}}
	for range 2 {
		check(t, s.SaveAudit(ctx, site.ID, store.Audit{AuditID: "49411fbf-7ec1-4011-9bd9-10f18f5948e1", Audited: date("2026-12-27"), Score: &score, Pages: 100}, []store.Issue{issue}))
	}
	audit, issues, err := s.Audit(ctx, site.ID)
	check(t, err)
	if audit == nil || *audit.Score != score || len(issues) != 1 || len(issues[0].Affected) != 1 || issues[0].Affected[0] != ids[0] {
		t.Fatalf("%+v %+v", audit, issues)
	}
	addresses, err := s.IssuePages(ctx, site.ID, "noindex")
	check(t, err)
	if len(addresses) != 2 || addresses[0].Page != 0 || addresses[1].Page != ids[0] || addresses[1].Details != "meta robots" {
		t.Errorf("%+v", addresses)
	}
	codes, err := s.PageIssues(ctx, site.ID, ids[0])
	check(t, err)
	if len(codes) != 1 || codes[0] != "noindex" {
		t.Errorf("%v", codes)
	}
}

func TestSettingsKeepConcurrentImportAndDiscovery(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	day := date("2026-12-01")
	check(t, s.SetPaymentsUntil(ctx, site.ID, day))
	check(t, s.SetOrigin(ctx, site.ID, "https://www.demo.example"))
	check(t, s.SetBrandSplit(ctx, site.ID, true))
	check(t, s.SetAnalyticsFilters(ctx, site, "demo.example", true))
	site.WindowDays = 90
	check(t, s.SaveSite(ctx, site))
	got, err := s.Site(ctx, site.ID)
	check(t, err)
	if got.WindowDays != 90 || got.Origin != "https://www.demo.example" || !got.BrandSplit ||
		got.AnalyticsHost != "demo.example" || !got.QueryPages || got.PaymentsUntil == nil || !got.PaymentsUntil.Equal(day) {
		t.Errorf("lost concurrent changes: %+v", got)
	}
	site.Analytics = "properties/2"
	check(t, s.SaveSite(ctx, site))
	got, err = s.Site(ctx, site.ID)
	check(t, err)
	if got.AnalyticsHost != "" || got.QueryPages {
		t.Errorf("old property filters carried over: %+v", got)
	}
}

func TestAnotherPropertyForgetsTheOldMoney(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	day := date("2026-11-01")
	p := store.Period{From: day, To: day}
	save := func() {
		check(t, s.SaveSearchDay(ctx, site.ID, day, store.SearchTotal{Clicks: 5, Impressions: 10}, nil))
		check(t, s.SaveLandingDays(ctx, site, day, day, []store.LandingTotal{{Day: day, Orders: 1, Cents: 100}}, []store.LandingRow{{Day: day, Orders: 1, Cents: 100}}))
	}
	save()
	site.Name = "New name"
	check(t, s.SaveSite(ctx, site))
	if sums, err := s.Sums(ctx, site.ID, p); err != nil || sums.Cents != 100 {
		t.Errorf("a new name removed the money: %+v, %v", sums, err)
	}
	site.Analytics = "properties/2"
	check(t, s.SaveSite(ctx, site))
	if sums, err := s.Sums(ctx, site.ID, p); err != nil || sums.Cents != 0 || sums.Clicks != 5 {
		t.Errorf("%+v, %v", sums, err)
	}
	save()
	check(t, s.DeleteSite(ctx, site.ID))
	if _, err := s.Site(ctx, site.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("%v", err)
	}
	if err := s.DeleteSite(ctx, site.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("%v", err)
	}
}

func TestRunsFinishingOutOfOrder(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	first, err := s.StartRun(ctx, site.ID, store.SearchConsole)
	check(t, err)
	second, err := s.StartRun(ctx, site.ID, store.Auditor)
	check(t, err)
	check(t, s.FinishRun(ctx, store.Run{ID: second}))
	before, err := s.Version(ctx, site.ID)
	check(t, err)
	check(t, s.FinishRun(ctx, store.Run{ID: first}))
	after, err := s.Version(ctx, site.ID)
	check(t, err)
	if after == before {
		t.Error("the cached report would miss the completed Search Console load")
	}
}

func TestRuns(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	id, err := s.StartRun(ctx, site.ID, store.Analytics)
	check(t, err)
	if runs, err := s.LastRuns(ctx, site.ID); err != nil || len(runs) != 0 {
		t.Errorf("an unfinished load: %+v, %v", runs, err)
	}
	day := date("2026-11-01")
	check(t, s.FinishRun(ctx, store.Run{ID: id, First: &day, Last: &day, Rows: 5, Problem: "quota", Details: "429", Notes: []string{"sampled"}}))
	runs, err := s.LastRuns(ctx, site.ID)
	check(t, err)
	if run := runs[store.Analytics]; run.Problem != "quota" || run.Rows != 5 || len(run.Notes) != 1 || !run.Last.Equal(day) {
		t.Errorf("%+v", run)
	}
	if version, err := s.Version(ctx, site.ID); err != nil || version != id {
		t.Errorf("version %d, %v", version, err)
	}
	check(t, s.SaveShopMonths(ctx, site.ID, []store.ShopMonth{{Month: day, Orders: 5, Cents: 100}}, nil))
	check(t, s.SaveShopMonths(ctx, site.ID, []store.ShopMonth{{Month: day, Orders: 6, Cents: 200}}, nil))
	if err := s.SaveShopMonths(ctx, site.ID, []store.ShopMonth{{Month: day, Orders: -1}}, []time.Time{day}); err == nil {
		t.Error("negative orders should roll back the entire form")
	}
	if months, err := s.ShopMonths(ctx, site.ID); err != nil || len(months) != 1 || months[0].Orders != 6 {
		t.Errorf("%+v, %v", months, err)
	}
	check(t, s.SaveShopMonths(ctx, site.ID, nil, []time.Time{day}))
	if months, err := s.ShopMonths(ctx, site.ID); err != nil || len(months) != 0 {
		t.Errorf("%+v, %v", months, err)
	}
}

func TestClickPeriods(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := addSite(t, s, nil)
	id := pageIDs(t, s, site.ID, "https://demo.example/a/", "https://demo.example/b/")
	last := date("2026-12-26")
	for ago := range 60 { // two whole periods and four days of the third
		if ago == 30 {
			continue // a day that did not load
		}
		rows := []store.SearchRow{{Page: id[0], Clicks: 3, Impressions: 100, Position: 4}, {Page: id[1], Clicks: 1, Impressions: 10, Position: 8}}
		if ago == 0 {
			rows[0] = store.SearchRow{Page: id[0], Clicks: 3, Impressions: 300, Position: 12}
		}
		check(t, s.SaveSearchDay(ctx, site.ID, last.AddDate(0, 0, -ago), store.SearchTotal{Clicks: 4, Impressions: 110}, rows))
	}
	list, days, err := s.ClickPeriods(ctx, site.ID, last, 17, 50)
	check(t, err)
	if days[0] != 28 || days[1] != 27 || days[2] != 4 || days[3] != 0 {
		t.Errorf("days %v", days)
	}
	// The second page has too few clicks for a row of its own, but the site counts it.
	if len(list) != 6 || list[0].Page != 0 || list[0].Clicks != 28*4 || list[1].Clicks != 27*4 || list[2].Clicks != 16 || list[0].Position != nil {
		t.Fatalf("%+v", list)
	}
	page := list[3]
	if page.Page != id[0] || page.Period != 0 || page.Clicks != 28*3 || page.Impressions != 3000 || page.Position == nil || *page.Position < 4.799 || *page.Position > 4.801 || list[4].Clicks != 27*3 {
		t.Errorf("%+v, position %v", page, page.Position)
	}
	// Without the last day, the periods move.
	list, days, err = s.ClickPeriods(ctx, site.ID, last.AddDate(0, 0, -1), 2, 1)
	check(t, err)
	if len(days) != 2 || days[0] != 28 || days[1] != 27 || len(list) != 6 {
		t.Errorf("days %v, %d rows", days, len(list))
	}
}
