package value

import (
	"math"
	"strconv"
	"testing"
)

// shop is the synthetic shop of demo/page-value.sql: 500 pages, 12 months. The
// same numbers come out of PostgreSQL there.
func shop() (totals []Total, paths map[string]int32) {
	paths = map[string]int32{}
	for i := 1; i <= 500; i++ {
		section := "/help/"
		month := int64(15 + i%40)
		switch {
		case i <= 100:
			section, month = "/shoes/", int64(20+600/i)
		case i <= 300:
			section, month = "/bags/", int64(10+i%20)
		case i <= 480:
			section = "/blog/"
		}
		t := Total{Page: int32(i), Section: section, Clicks: month * 12, Recent: month}
		if i == 1 {
			t.Clicks, t.Recent = 900*10, 0 // closed two months ago
		}
		switch {
		case i == 1:
			t.Orders = 180
		case section == "/shoes/":
			t.Orders = t.Clicks / 90
		case section == "/bags/":
			t.Orders = t.Clicks / 250
		case section == "/blog/" && i%50 == 0:
			t.Orders = 1
		}
		t.Cents = t.Orders * 3500
		if i == 250 { // one lucky order on 12 clicks
			t.Clicks, t.Recent = 12, 1
			t.Orders, t.Cents = 1, 90000
		}
		totals = append(totals, t)
		paths[section+"p"+strconv.Itoa(i)] = int32(i)
	}
	return totals, paths
}

func span(from, to int32) (ids []int32) {
	for i := from; i <= to; i++ {
		ids = append(ids, i)
	}
	return ids
}

func TestClosedPageKeepsItsValue(t *testing.T) {
	totals, _ := shop()
	r := Pages(totals, 360)
	if r.Pages[0].Page != 1 {
		t.Fatalf("page %d is on top, and the page with noindex should be", r.Pages[0].Page)
	}
	if got := math.Round(r.Pages[0].Month / 100); got != 519 {
		t.Errorf("$%v a month, want $519 as in PostgreSQL", got)
	}
}

func TestLuckyOrderDoesNotMakeAPageValuable(t *testing.T) {
	totals, _ := shop()
	for _, w := range Pages(totals, 360).Pages {
		if w.Page == 250 {
			if raw := float64(w.Cents) / float64(w.Clicks); w.PerClick > raw/10 {
				t.Errorf("%.2f per click after %.2f without smoothing", w.PerClick, raw)
			}
		}
	}
}

func TestSectionWithoutOrdersIsWorthLess(t *testing.T) {
	totals, _ := shop()
	help, shoes := 0.0, math.Inf(1)
	for _, w := range Pages(totals, 360).Pages {
		if w.PerClick <= 0 {
			t.Fatalf("page %d has no estimate", w.Page)
		}
		switch w.Section {
		case "/help/":
			help = max(help, w.PerClick)
		case "/shoes/":
			shoes = min(shoes, w.PerClick)
		}
	}
	if help >= shoes {
		t.Errorf("a click to /help/ is worth %.2f, to /shoes/ %.2f", help, shoes)
	}
}

func TestMoneyTurnsTheOrderOfFixesAround(t *testing.T) {
	totals, _ := shop()
	r := Pages(totals, 360)
	fix := func(weight float64, ids []int32, pages int) *Fix {
		return &Fix{Weight: weight, Points: weight * float64(pages) / 500, Affected: ids}
	}
	noindex, description := fix(50, []int32{1}, 1), fix(5, span(301, 500), 200)
	h1, slow := fix(5, span(261, 300), 40), fix(5, span(2, 26), 26)
	Rank([]*Fix{noindex, description, h1, slow}, r)
	for _, want := range []struct {
		name               string
		fix                *Fix
		dollars            float64
		byPages, byMoney   int
		points, moneyShare float64
	}{
		{"noindex", noindex, 519, 4, 1, 0.1, 0}, {"slow", slow, 839, 3, 2, 0.26, 0},
		{"h1", h1, 67, 2, 3, 0.4, 0}, {"description", description, 25, 1, 4, 2, 0},
	} {
		if got := math.Round(want.fix.Month / 100); got != want.dollars {
			t.Errorf("%s: $%v a month, want $%v", want.name, got, want.dollars)
		}
		if want.fix.PlaceByPages != want.byPages || want.fix.PlaceByMoney != want.byMoney {
			t.Errorf("%s: place %d by pages and %d by money", want.name, want.fix.PlaceByPages, want.fix.PlaceByMoney)
		}
	}
}

func TestRankCountsAPageOnce(t *testing.T) {
	r := Pages([]Total{{Page: 1, Clicks: 100, Orders: 1, Cents: 1000}, {Page: 2, Clicks: 100}}, 30)
	once, twice := &Fix{Weight: 5, Affected: []int32{1}}, &Fix{Weight: 5, Affected: []int32{1, 1, 99}}
	Rank([]*Fix{once, twice}, r)
	if once.Month != twice.Month || once.Month <= 0 {
		t.Errorf("%v and %v", once.Month, twice.Month)
	}
	site := &Fix{Weight: 5, Points: 5, WholeSite: true}
	Rank([]*Fix{site}, r)
	if site.MoneyPoints != 5 {
		t.Errorf("a problem of the whole site has %v points", site.MoneyPoints)
	}
}

func TestWithoutOrdersClicksDecide(t *testing.T) {
	r := Pages([]Total{{Page: 1, Clicks: 10, Recent: 10}, {Page: 2, Clicks: 90, Recent: 90}}, 30)
	if r.ByMoney || r.Pages[0].Page != 2 || r.Month != 100 {
		t.Errorf("%+v", r)
	}
	if empty := Pages(nil, 0); empty.Month != 0 || len(empty.Pages) != 0 {
		t.Errorf("%+v", empty)
	}
	refunds := Pages([]Total{{Page: 1, Section: "/a/", Clicks: 100, Orders: 1, Cents: -100000}, {Page: 2, Section: "/b/", Clicks: 100, Orders: 9, Cents: 200000}}, 30)
	for _, w := range refunds.Pages {
		if w.Month < 0 || math.IsNaN(w.Month) {
			t.Errorf("page %d is worth %v", w.Page, w.Month)
		}
	}
}

func TestUsualMonth(t *testing.T) {
	for _, c := range []struct {
		clicks, recent int64
		days           int
		want           float64
	}{
		{1200, 100, 360, 100}, // steady
		{1200, 300, 360, 300}, // grows
		{1200, 0, 360, 100},   // closed
		{70, 70, 7, 300},      // a week of data
		{0, 0, 0, 0},
	} {
		if got := usualMonth(Total{Clicks: c.clicks, Recent: c.recent}, c.days); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestDrop(t *testing.T) {
	for _, c := range []struct {
		before, after int64
		want          bool
	}{
		{20, 7, true}, {20, 8, false}, {100, 68, true}, {100, 69, false}, {1000, 897, true}, {1000, 898, false},
		{8, 6, false}, {7, 0, true}, {6, 0, false}, {5, 9, false}, {0, 0, false},
	} {
		if got := Drop(c.before, c.after); got != c.want {
			t.Errorf("%d orders after %d: %v", c.after, c.before, got)
		}
	}
	for before, want := range map[int64]int64{20: 7, 100: 68, 7: 0, 6: -1, 0: -1} {
		if got := NoticeableFrom(before); got != want {
			t.Errorf("after %d orders, %d counts as a drop, want %d", before, got, want)
		}
	}
	if Drop(40_000_000, 39_999_000) || !Drop(40_000_000, 39_000_000) {
		t.Error("large numbers")
	}
}
