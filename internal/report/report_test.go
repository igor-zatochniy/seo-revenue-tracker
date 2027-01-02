package report

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/demo"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
)

func sites(t *testing.T) (*store.Store, store.Site, store.Site) {
	t.Helper()
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	list, err := s.Sites(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatalf("%d sites, %v", len(list), err)
	}
	return s, list[1], list[0]
}

func TestShop(t *testing.T) {
	s, shop, _ := sites(t)
	r, err := Build(t.Context(), s, shop)
	if err != nil {
		t.Fatal(err)
	}
	// Every cent of GA4 has a place.
	if lost := r.Lost(); lost.Cents != 0 || lost.Orders != 0 || r.WithClicks.Cents+r.WithoutClick.Cents+r.Unlinked.Cents != r.Total.Cents || r.Total.Cents == 0 {
		t.Errorf("lost %+v of %+v", lost, r.Total)
	}
	if r.WithoutClick.Cents == 0 || r.Unlinked.Cents == 0 {
		t.Error("the demo should have money without clicks and without a page")
	}
	// Every fix can be checked by hand: its money is the sum over its pages, and
	// its points are the weight times the share.
	if len(r.Fixes) != 9 || len(r.Review) != 1 || r.Fixes[0].Code != "noindex" {
		t.Fatalf("%d fixes, %d to review, first %s", len(r.Fixes), len(r.Review), r.Fixes[0].Code)
	}
	// Security headers bring no money, so they stand apart. By the share of pages
	// they keep the place that SEO Auditor gives them.
	if len(r.Aside) != 1 || r.Aside[0].Kind != "security_headers" || r.Aside[0].PlaceByMoney != 0 || r.Aside[0].PlaceByPages == 0 {
		t.Errorf("apart from the order by money: %+v", r.Aside)
	}
	for i, f := range r.Fixes {
		if f.PlaceByMoney != i+1 {
			t.Errorf("%s: place %d in line %d", f.Code, f.PlaceByMoney, i+1)
		}
		if f.Issue.WholeSite {
			continue
		}
		money := 0.0
		for _, page := range r.Affected(f) {
			money += page.Month
		}
		if math.Abs(money-f.Month) > 0.01 || math.Abs(f.MoneyPoints-f.Fix.Weight*money/r.Value.Month) > 1e-9 {
			t.Errorf("%s: %.2f and %.2f, points %.4f", f.Code, money, f.Month, f.MoneyPoints)
		}
	}
	fell := map[string]bool{}
	share := 0.0
	for _, section := range r.Sections {
		fell[section.Name] = section.Fell
		share += section.Share
	}
	if !fell["/bags/"] || fell["/accessories/"] || fell["/blog/"] || math.Abs(share-1) > 1e-9 {
		t.Errorf("%+v", r.Sections)
	}
	if half := r.Half(); half < 5 || half > 60 {
		t.Errorf("half of the value is on %d pages", half)
	}
	if brand, known := r.BrandShare(); !known || brand < 0.05 || brand > 0.4 {
		t.Errorf("%.2f of clicks are about the brand, %v", brand, known)
	}
	// The closed page and the one that went down in Google, and nothing else.
	if len(r.Drops) != 2 || r.SiteDrop != nil || !r.ClicksCompared || r.ClicksPeriod.Days() != 28 || !r.ClicksPeriod.To.Equal(*r.Span.LastSearch) {
		t.Fatalf("%d drops, site %+v, %+v", len(r.Drops), r.SiteDrop, r.ClicksPeriod)
	}
	closed, lower := r.Drops[0], r.Drops[1]
	if closed.Path != "/shoes/leather-ankle-boots/" || closed.Now.Clicks != 0 || closed.Why != Gone || closed.Fix == nil || closed.Fix.Code != "noindex" || r.Page(closed.ID).Drop != closed {
		t.Errorf("%s: %+v", closed.Path, closed.ClickDrop)
	}
	if lower.Path != "/shoes/" || lower.Why != Lower || lower.Fix != nil || lower.Share() < 0.3 || lower.Share() > 0.7 || math.Abs(lower.Lost-(lower.Expected-float64(lower.Now.Clicks))*lower.PerClick) > 0.01 {
		t.Errorf("%s: %s %+v", lower.Path, lower.Why, lower.ClickDrop)
	}
	if r.NowPeriod.Days() != 28 || r.Now.Days != 28 || r.Before.Days != 28 || r.YearAgo == nil {
		t.Errorf("%+v %+v %+v", r.NowPeriod, r.Now, r.YearAgo)
	}
}

func TestSessionsWithoutClicksOrOrders(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60}
	var err error
	if site.ID, err = s.AddSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	index, err := s.Index(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := pages.Parse(site.Origin + "/offers")
	if err := index.Add(ctx, []pages.Address{a}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := s.SaveSearchDay(ctx, site.ID, day, store.SearchTotal{Impressions: 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLandingDays(ctx, site, day, day, []store.LandingTotal{{Day: day, Sessions: 4, AllSessions: 4}},
		[]store.LandingRow{{Day: day, Page: index.ID(a.Key), Sessions: 4}}); err != nil {
		t.Fatal(err)
	}
	r, err := Build(ctx, s, site)
	if err != nil {
		t.Fatal(err)
	}
	if r.WithoutClick.Sessions != 4 || r.Lost().Sessions != 0 || len(r.NoClicks) != 0 {
		t.Errorf("without clicks: %+v, lost: %+v, pages with money: %d", r.WithoutClick, r.Lost(), len(r.NoClicks))
	}
}

func TestCompany(t *testing.T) {
	s, _, company := sites(t)
	g, _, err := LastGroups(t.Context(), s, company, 60, nil)
	if err != nil || g == nil {
		t.Fatalf("%+v, %v", g, err)
	}
	// The table of the specification.
	if len(g.Rows) != 4 || g.Linked.Now.Cents != 1430000 || g.Linked.Before.Cents != 1730000 || g.Total.Now.Cents != 1550000 || g.Linked.Now.Clicks != 14540 || g.Linked.Now.Leads != 60 || g.Linked.Now.Sales != 11 {
		t.Errorf("%+v\n%+v", g.Total, g.Linked)
	}
	if g.Rows[0].Path != "/erp/" || g.Rows[0].Now.Cents != 900000 || g.Rows[0].Before.Cents != 1200000 || g.Fell {
		t.Errorf("%+v, fell %v: 12 deals after 14 are only chance", g.Rows[0], g.Fell)
	}
	short, _, err := LastGroups(t.Context(), s, company, 30, &g.Now.To)
	if err != nil || short.Now != g.Now || short.Linked.Now.Cents != 830000 {
		t.Errorf("%+v, %v", short, err)
	}
	r, err := Build(t.Context(), s, company)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pages) != 3 || r.Pages[0].Path != "/erp/" || !r.Value.ByMoney || r.Pages[0].Leads == 0 {
		t.Errorf("%d pages, %+v", len(r.Pages), r.Pages)
	}
	if len(r.Drops) != 0 || r.SiteDrop != nil || !r.ClicksCompared {
		t.Errorf("clicks of the company are as usual: %+v, site %+v", r.Drops, r.SiteDrop)
	}
	if r.Fixes[0].Code != "canonical_conflict" && r.Fixes[0].Code != "slow_response" {
		t.Errorf("first %s", r.Fixes[0].Code)
	}
	// A shorter register closes earlier groups only.
	until := g.Before.To
	if err := s.SetPaymentsUntil(t.Context(), company.ID, until); err != nil {
		t.Fatal(err)
	}
	company.PaymentsUntil = &until
	if g, _, err := LastGroups(t.Context(), s, company, 60, nil); err != nil || g == nil || !g.Now.To.AddDate(0, 0, 60).Equal(until) {
		t.Errorf("%+v, %v", g, err)
	}
}

func TestFullPaymentWindowAcrossClockChange(t *testing.T) {
	ctx, s := t.Context(), storetest.Open(t)
	until := time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)
	site := store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "Europe/Warsaw",
		Money: store.MoneyCRM, WindowDays: 30, PaymentsUntil: &until}
	var err error
	site.ID, err = s.AddSite(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	// The 56th day ends with a 23:30 lead. Its 720 hours run until
	// 00:30 on 31 March because Warsaw skips an hour on 29 March.
	first := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
	late := time.Date(2026, 2, 28, 22, 30, 0, 0, time.UTC)
	leads := &crm.File{Kind: crm.Leads, Leads: []crm.Lead{
		{Key: "first", Source: "google", Medium: "organic", Created: first, Updated: first},
		{Key: "late", Source: "google", Medium: "organic", Created: late, Updated: late},
	}}
	if _, err := s.Import(ctx, site, []*crm.File{leads}, true, false); err != nil {
		t.Fatal(err)
	}
	span := store.Span{FirstLead: &first, FirstSearch: &first, LastSearch: &until}
	if p := span.ValuePeriod(site); p.To.Format(time.DateOnly) != "2026-02-27" {
		t.Errorf("page values include an incomplete day: %v", p)
	}
	g, ready, err := LastGroups(ctx, s, site, 30, nil)
	if err != nil || g != nil || ready == nil || ready.Format(time.DateOnly) != "2026-03-31" {
		t.Fatalf("expected to wait until 31 March, ready=%v, error=%v", ready, err)
	}
	site.PaymentsUntil = ready
	g, _, err = LastGroups(ctx, s, site, 30, nil)
	if err != nil || g == nil || g.Now.To.Format(time.DateOnly) != "2026-02-28" || g.Total.Now.Leads != 1 {
		t.Fatalf("expected the last lead after its full window: %+v, %v", g, err)
	}
}

func TestEmptySite(t *testing.T) {
	s := storetest.Open(t)
	id, err := s.AddSite(t.Context(), store.Site{Name: "new.example", Origin: "https://new.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60})
	if err != nil {
		t.Fatal(err)
	}
	site, err := s.Site(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Build(t.Context(), s, site)
	if err != nil || !r.Period.Empty() || len(r.Pages) != 0 || r.Half() != 0 {
		t.Errorf("%+v, %v", r, err)
	}
	if g, ready, err := LastGroups(t.Context(), s, site, 60, nil); g != nil || ready != nil || err != nil {
		t.Errorf("%v %v %v", g, ready, err)
	}
	// Leads begin on 11 January, as in the plan: the first group with 60 days to
	// pay closes on 8 April, and the second one on 6 May.
	until := time.Date(2027, 4, 30, 0, 0, 0, 0, time.UTC)
	site.PaymentsUntil = &until
	at := time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC)
	if _, err := s.Import(t.Context(), site, []*crm.File{{Kind: crm.Leads, Leads: []crm.Lead{{Key: "1", Created: at, Source: "google", Medium: "organic", Updated: at}}}}, true, false); err != nil {
		t.Fatal(err)
	}
	g, ready, err := LastGroups(t.Context(), s, site, 60, nil)
	if g != nil || err != nil || ready == nil || ready.Format(time.DateOnly) != "2027-05-06" {
		t.Errorf("%v %v %v", g, ready, err)
	}
	enough := ready.AddDate(0, 0, 0)
	site.PaymentsUntil = &enough
	if g, _, err := LastGroups(t.Context(), s, site, 60, nil); err != nil || g == nil || g.Before.From.Format(time.DateOnly) != "2027-01-11" || g.Total.Before.Leads != 1 {
		t.Errorf("%+v %v", g, err)
	}
}

func TestWhy(t *testing.T) {
	at := func(clicks, impressions int64, position float64) store.ClickPeriod {
		return store.ClickPeriod{Clicks: clicks, Impressions: impressions, Position: &position}
	}
	before := at(1000, 20000, 4)
	for _, c := range []struct {
		now  store.ClickPeriod
		want Why
	}{
		{store.ClickPeriod{}, Gone}, {at(5, 900, 3), Gone}, {at(400, 21000, 9), Lower}, {at(400, 9000, 4.4), Rarer}, {at(400, 19000, 4.2), Ignored}, {at(0, 15000, 4), Ignored},
	} {
		if got := why(before, c.now); got != c.want {
			t.Errorf("%+v is %s, want %s", c.now, got, c.want)
		}
	}
}

// A client adds the sums of a list up, and every page is in them once.
func TestOwnsCountEveryPageOnce(t *testing.T) {
	s, shop, _ := sites(t)
	r, err := Build(t.Context(), s, shop)
	if err != nil {
		t.Fatal(err)
	}
	all := slices.Concat(r.Fixes, r.Aside)
	owns := r.Owns(all)
	together, added, plain, named := map[int32]float64{}, 0.0, 0.0, 0
	for i, f := range all {
		if f.Issue.WholeSite {
			if owns[i] != (Own{}) {
				t.Errorf("%s: %+v", f.Code, owns[i])
			}
			continue
		}
		for _, page := range r.Affected(f) {
			together[page.ID] = page.Month
		}
		added += owns[i].Month
		plain += f.Month
		named += owns[i].Named
	}
	want := 0.0
	for _, month := range together {
		want += month
	}
	if math.Abs(added-want) > 0.01 || added > r.Value.Month || named == 0 || plain < added+1 {
		t.Errorf("added up %.2f, the pages bring %.2f, without care %.2f, %d pages in several fixes", added, want, plain, named)
	}
	// The closed page is in the first two fixes, and only the first one has its money.
	if f := r.Fixes[1]; r.Fixes[0].Code != "noindex" || f.Code != "traffic_loss" || owns[0].Month != r.Fixes[0].Month || owns[1].Named != 1 || math.Abs(owns[1].Month-(f.Month-r.Fixes[0].Month)) > 0.01 {
		t.Errorf("%s %+v, %s %+v", r.Fixes[0].Code, owns[0], f.Code, owns[1])
	}
}

// SEO Auditor 1.5.0 found out about canonicals that lead to another page. Such a
// page drops out of Google, so this is why it lost its clicks.
func TestWrongCanonicalIsAReason(t *testing.T) {
	s, shop, _ := sites(t)
	boots := []store.IssuePage{{Key: "demo-shop.example/shoes/leather-ankle-boots", URL: "/shoes/leather-ankle-boots/"}}
	err := s.SaveAudit(t.Context(), shop.ID, store.Audit{AuditID: "00000000-0000-4000-8000-000000000150", Audited: time.Now(), Pages: 500}, []store.Issue{
		{Code: "traffic_loss", Kind: "traffic_loss", Priority: "critical", Title: "T", Weight: 15, Points: 1, Pages: 1, Addresses: boots},
		{Code: "canonical_wrong", Kind: "canonical_wrong", Priority: "high", Title: "T", Weight: 30, Points: 0.1, Pages: 1, Addresses: boots},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Build(t.Context(), s, shop)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Drops) == 0 || r.Drops[0].Fix == nil || r.Drops[0].Fix.Kind != "canonical_wrong" || r.Fixes[0].Kind != "canonical_wrong" {
		t.Errorf("%+v", r.Drops)
	}
}
