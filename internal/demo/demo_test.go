package demo

import (
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

func filled(t *testing.T) (*store.Store, store.Site, store.Site) {
	t.Helper()
	s := storetest.Open(t)
	started := time.Now()
	if err := Fill(t.Context(), s, time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	t.Logf("filled in %v", time.Since(started).Round(time.Millisecond))
	sites, err := s.Sites(t.Context())
	if err != nil || len(sites) != 2 {
		t.Fatalf("%d sites, %v", len(sites), err)
	}
	return s, sites[1], sites[0]
}

// The specification gives these sums for the two groups. The page without an
// address, advertising, and the unknown channel stay out of the pages.
func TestCompanyHasTheNumbersOfTheSpecification(t *testing.T) {
	s, _, company := filled(t)
	list, paid := groups(time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC))
	type sum struct{ leads, linked, all, onPages int64 }
	for _, c := range []struct {
		group  string
		window int
		want   sum
	}{{"A", 30, sum{70, 66, 1250000, 1130000}}, {"A", 60, sum{70, 66, 1850000, 1730000}}, {"B", 30, sum{64, 60, 950000, 830000}}, {"B", 60, sum{64, 60, 1550000, 1430000}}} {
		for _, group := range list {
			if group.Name != c.group {
				continue
			}
			p := store.Period{From: group.From, To: group.From.AddDate(0, 0, groupDays-1)}
			if !p.To.AddDate(0, 0, c.window).Before(paid.AddDate(0, 0, 1)) {
				t.Errorf("group %s is still open", c.group)
			}
			rows, err := s.Group(t.Context(), company, p, c.window)
			if err != nil {
				t.Fatal(err)
			}
			var got sum
			for _, row := range rows {
				got.leads += row.Leads
				got.all += row.Cents
				if row.Page != 0 {
					got.linked += row.Leads
					got.onPages += row.Cents
				}
				if row.Path == "/erp/" && c.group == "B" {
					want := map[int]store.GroupRow{30: {Leads: 32, Sales: 2, Cents: 300000}, 60: {Leads: 32, Sales: 6, Cents: 900000}}[c.window]
					if row.Leads != want.Leads || row.Sales != want.Sales || row.Cents != want.Cents || row.Clicks != 1200 || *row.Brand != 300 || row.Sessions != 1080 || row.Qualified != 16 {
						t.Errorf("/erp/ after %d days: %+v", c.window, row)
					}
				}
				if row.Path == "/blog/" && c.window == 60 && (row.Cents != 50000 || row.Sales != 1) {
					t.Errorf("/blog/: %+v", row)
				}
			}
			if got != c.want {
				t.Errorf("group %s after %d days: %+v, want %+v", c.group, c.window, got, c.want)
			}
		}
	}
}

func TestShopTellsItsStory(t *testing.T) {
	s, shop, _ := filled(t)
	ctx := t.Context()
	x, err := s.Span(ctx, shop)
	if err != nil {
		t.Fatal(err)
	}
	period := x.ValuePeriod(shop)
	if period.Days() != 365 {
		t.Fatalf("%d days", period.Days())
	}
	totals, err := s.PageTotals(ctx, shop, period)
	if err != nil {
		t.Fatal(err)
	}
	var list []value.Total
	paths := map[int32]string{}
	var orders, withoutClicks int64
	for _, p := range totals {
		paths[p.ID] = p.Path
		orders += p.Orders
		if p.Clicks == 0 {
			withoutClicks += p.Orders
			continue
		}
		list = append(list, value.Total{Page: p.ID, Section: p.Section, Clicks: p.Clicks, Recent: p.Recent, Orders: p.Orders, Cents: p.Cents})
	}
	r := value.Pages(list, period.Days())
	if paths[r.Pages[0].Page] != "/" && paths[r.Pages[0].Page] != bestSeller {
		t.Errorf("the most valuable page is %s", paths[r.Pages[0].Page])
	}
	if withoutClicks == 0 || withoutClicks*10 > orders {
		t.Errorf("%d of %d orders are on pages without clicks", withoutClicks, orders)
	}
	_, issues, err := s.Audit(ctx, shop.ID)
	if err != nil {
		t.Fatal(err)
	}
	var fixes []*value.Fix
	byCode := map[string]*value.Fix{}
	for _, issue := range issues {
		f := &value.Fix{Weight: float64(issue.Weight), Points: float64(issue.Points), WholeSite: issue.WholeSite, Affected: issue.Affected}
		fixes = append(fixes, f)
		byCode[issue.Code] = f
	}
	value.Rank(fixes, r)
	if f := byCode["noindex"]; f.PlaceByMoney != 1 || f.PlaceByPages < 6 {
		t.Errorf("the closed best seller is number %d by money and %d by pages", f.PlaceByMoney, f.PlaceByPages)
	}
	if f := byCode["description_missing"]; f.PlaceByPages != 2 || f.PlaceByMoney < 5 {
		t.Errorf("descriptions of the blog are number %d by money and %d by pages", f.PlaceByMoney, f.PlaceByPages)
	}
	now := store.Period{From: period.To.AddDate(0, 0, -27), To: period.To}
	after, err := s.SectionOrders(ctx, shop.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	earlier, err := s.SectionOrders(ctx, shop.ID, now.Before())
	if err != nil {
		t.Fatal(err)
	}
	if !value.Drop(earlier["/bags/"], after["/bags/"]) {
		t.Errorf("bags: %d orders after %d should be noticeable", after["/bags/"], earlier["/bags/"])
	}
	for _, section := range []string{"/accessories/", "/blog/"} {
		if value.Drop(earlier[section], after[section]) {
			t.Errorf("%s: %d orders after %d is only chance", section, after[section], earlier[section])
		}
	}
	for _, w := range r.Pages[:6] {
		t.Logf("%-40s %6d clicks %4d orders $%6.0f a year, $%5.0f a month", paths[w.Page], w.Clicks, w.Orders, float64(w.Cents)/100, w.Month/100)
	}
	for _, issue := range issues {
		f := byCode[issue.Code]
		t.Logf("%-22s %3d pages $%5.0f a month, %5.2f points by money, %5.2f by pages, places %d and %d", issue.Code, issue.Pages, f.Month/100, f.MoneyPoints, f.Points, f.PlaceByMoney, f.PlaceByPages)
	}
	t.Logf("sections before %v, after %v; %d orders, average $%.0f, %.0f clicks per order, $%.0f a month", earlier, after, orders, r.AverageOrder/100, r.ClicksPerOrder, r.Month/100)
}
