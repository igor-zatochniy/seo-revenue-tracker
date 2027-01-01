package collect

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google/fake"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
)

// today is Monday. The final data of Search Console ends on Friday.
var today = time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)

type bench struct {
	*testing.T
	server    *fake.Google
	store     *store.Store
	collector *Collector
	site      int32
}

func set(t *testing.T, change func(*fake.Google, *store.Site)) *bench {
	t.Helper()
	b := &bench{T: t, server: fake.Start(t.Cleanup), store: storetest.Open(t)}
	b.server.Properties["sc-domain:demo.example"] = "siteOwner"
	b.server.Analytics["properties/1"] = "Shop"
	site := store.Site{Name: "demo.example", Origin: "https://demo.example", SearchConsole: "sc-domain:demo.example", Analytics: "properties/1", Currency: "USD", TimeZone: "Europe/Kyiv", Money: store.MoneyGA4, WindowDays: 60}
	if change != nil {
		change(b.server, &site)
	}
	account, err := google.Open(filepath.Join(t.TempDir(), "google.json"), b.server.Endpoints())
	b.check(err)
	b.check(account.SetClient([]byte(fake.ClientFile)))
	address, err := account.Begin("http://127.0.0.1:8090")
	b.check(err)
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := browser.Get(address)
	b.check(err)
	_ = res.Body.Close()
	back, err := res.Location()
	b.check(err)
	b.check(account.Finish(t.Context(), back.Query()))
	b.collector = New(b.store, account)
	b.collector.now = func() time.Time { return today }
	b.site, err = b.store.AddSite(t.Context(), site)
	b.check(err)
	return b
}

func (b *bench) check(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

func (b *bench) load() error { return b.collector.Site(b.Context(), b.site) }

// pages gives clicks and cents by path.
func (b *bench) pages(from, to string) map[string][2]int64 {
	b.Helper()
	site, err := b.store.Site(b.Context(), b.site)
	b.check(err)
	totals, err := b.store.PageTotals(b.Context(), site, span(from, to))
	b.check(err)
	found := map[string][2]int64{}
	for _, t := range totals {
		found[t.Path] = [2]int64{t.Clicks, t.Cents}
	}
	return found
}

func span(from, to string) store.Period {
	a, _ := time.Parse(time.DateOnly, from)
	b, _ := time.Parse(time.DateOnly, to)
	return store.Period{From: a, To: b}
}

func (b *bench) questions(word string) (n int) {
	for _, asked := range b.server.Asked {
		if strings.Contains(asked, word) {
			n++
		}
	}
	return n
}

// month fills the days of December up to the 25th in Search Console, and up to
// the 27th in GA4.
func month(g *fake.Google) {
	for day := 1; day <= 27; day++ {
		date := time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		if day <= 25 {
			g.Search = append(g.Search,
				fake.Search{Day: date, URL: "https://www.demo.example/", Clicks: 10, Impressions: 50, Position: 2},
				fake.Search{Day: date, URL: "https://www.demo.example/shoes/", Clicks: 5, Impressions: 100, Position: 5},
				fake.Search{Day: date, URL: "https://www.demo.example/shoes/?srsltid=" + date, Clicks: 1, Impressions: 10, Position: 5})
		}
		g.Visits = append(g.Visits,
			fake.Visit{Day: date, Host: "www.demo.example", Landing: "/", Channel: "google / organic", Sessions: 9, Orders: 1, Revenue: 10},
			fake.Visit{Day: date, Host: "www.demo.example", Landing: "/shoes/?srsltid=" + date, Channel: "google / organic", Sessions: 5, Orders: 1, Revenue: 20},
			fake.Visit{Day: date, Host: "www.demo.example", Landing: "(not set)", Channel: "google / organic", Sessions: 1, Orders: 0, Revenue: 1.5},
			fake.Visit{Day: date, Host: "www.demo.example", Landing: "/shoes/", Channel: "google / cpc", Sessions: 3, Orders: 1, Revenue: 30})
	}
}

func TestLoadsOnceAndThenOnlyTheLastDays(t *testing.T) {
	b := set(t, func(g *fake.Google, _ *store.Site) { month(g) })
	b.check(b.load())
	want := map[string][2]int64{"/": {250, 27000}, "/shoes/": {150, 54000}}
	verify := func() {
		t.Helper()
		got := b.pages("2026-12-01", "2026-12-31")
		if len(got) != len(want) || got["/"] != want["/"] || got["/shoes/"] != want["/shoes/"] {
			t.Errorf("%v, want %v", got, want)
		}
		sums, err := b.store.Sums(t.Context(), b.site, span("2026-12-01", "2026-12-31"))
		b.check(err)
		if sums.Clicks != 400 || sums.Cents != 27*3150 || sums.Orders != 54 || sums.AllCents != 27*6150 || sums.AllOrders != 81 {
			t.Errorf("%+v", sums)
		}
		unlinked, err := b.store.Unlinked(t.Context(), b.site, span("2026-12-01", "2026-12-31"))
		b.check(err)
		if unlinked.Cents != 27*150 {
			t.Errorf("%+v", unlinked)
		}
	}
	verify()
	if n := b.questions(`"page"`); n != 26 { // 25 days, and one more to find the main host
		t.Errorf("%d questions about pages", n)
	}
	site, err := b.store.Site(t.Context(), b.site)
	b.check(err)
	if site.Origin != "https://www.demo.example" || site.AnalyticsHost != "" || site.QueryPages || site.BrandSplit {
		t.Errorf("%+v", site)
	}
	b.server.Asked = nil
	b.check(b.load())
	verify()
	if n := b.questions(`"page"`); n != 5 {
		t.Errorf("the second load asked about %d days", n)
	}
	if n := b.questions(`"dateRanges":[{"endDate":"2026-12-27","startDate":"2026-12-23"}]`); n != 3 { // the last five days in GA4: by page, from Google, and from everywhere
		t.Errorf("%d questions to GA4", n)
	}
	// The computer was off for a week.
	b.collector.now = func() time.Time { return today.AddDate(0, 0, 7) }
	b.server.Search = append(b.server.Search, fake.Search{Day: "2027-01-01", URL: "https://www.demo.example/", Clicks: 3, Impressions: 5, Position: 1})
	b.server.Asked = nil
	b.check(b.load())
	if n := b.questions(`"page"`); n != 1 { // nobody saw the site from 26 to 31 December
		t.Errorf("after a week, the load asked about %d days", n)
	}
	loaded, err := b.store.LoadedDays(t.Context(), b.site, store.SearchConsole)
	b.check(err)
	if len(loaded) != 32 {
		t.Errorf("%d days are loaded, want all of them", len(loaded))
	}
	if got := b.pages("2026-12-26", "2027-01-01")["/"][0]; got != 3 {
		t.Errorf("%d clicks", got)
	}
}

func TestInterruptedLoadGoesOn(t *testing.T) {
	b := set(t, func(g *fake.Google, _ *store.Site) { month(g) })
	b.server.Refuse = func(_ *http.Request, body string) (int, string) {
		if strings.Contains(body, "2026-12-10") && strings.Contains(body, `"page"`) {
			return http.StatusForbidden, `{"error":{"code":403,"errors":[{"reason":"forbidden"}]}}`
		}
		return 0, ""
	}
	if err := b.load(); google.KindOf(err) != google.Access {
		t.Fatalf("%v", err)
	}
	runs, err := b.store.LastRuns(t.Context(), b.site)
	b.check(err)
	if run := runs[store.SearchConsole]; run.Problem != google.Access || run.Last != nil {
		t.Errorf("%+v", run)
	}
	if run := runs[store.Analytics]; run.Problem != "" || run.Last == nil {
		t.Errorf("a problem with one source stopped the other: %+v", run)
	}
	if got := b.pages("2026-12-25", "2026-12-25")["/"][0]; got != 10 {
		t.Errorf("the days that had been loaded are lost: %d clicks", got)
	}
	b.server.Refuse, b.server.Asked = nil, nil
	b.check(b.load())
	if got := b.pages("2026-12-01", "2026-12-25")["/"][0]; got != 250 {
		t.Errorf("%d clicks", got)
	}
	if n := b.questions(`"page"`); n >= 25 {
		t.Errorf("the load began from the start: %d days", n)
	}
}

func TestBrandClicks(t *testing.T) {
	b := set(t, func(g *fake.Google, s *store.Site) {
		s.Analytics = ""
		g.Search = []fake.Search{
			{Day: "2026-02-20", URL: "https://demo.example/", Clicks: 8, Impressions: 10, Position: 1, Brand: 5},
			{Day: "2026-12-25", URL: "https://demo.example/", Clicks: 8, Impressions: 10, Position: 1, Brand: 5},
			{Day: "2026-12-25", URL: "https://demo.example/a", Clicks: 2, Impressions: 10, Position: 1},
		}
	})
	b.check(b.load())
	brand := func() (known, clicks int64) {
		site, err := b.store.Site(t.Context(), b.site)
		b.check(err)
		totals, err := b.store.PageTotals(t.Context(), site, span("2026-01-01", "2026-12-31"))
		b.check(err)
		for _, total := range totals {
			known += total.Known
			if total.Brand != nil {
				clicks += *total.Brand
			}
		}
		return known, clicks
	}
	if known, clicks := brand(); known != 0 || clicks != 0 {
		t.Errorf("Google does not split yet: %d of %d", clicks, known)
	}
	// The site has grown, and Google splits its clicks now.
	b.server.BrandSplit = true
	b.check(b.load())
	if known, clicks := brand(); known != 10 || clicks != 5 {
		t.Errorf("%d of %d clicks are about the brand, want 5 of 10: nothing is known before 21 February", clicks, known)
	}
}

func TestInterruptedBrandBackfill(t *testing.T) {
	b := set(t, func(g *fake.Google, s *store.Site) {
		s.Analytics = ""
		g.Search = []fake.Search{
			{Day: "2026-12-04", URL: "https://demo.example/", Clicks: 8, Impressions: 10, Position: 1, Brand: 5},
			{Day: "2026-12-25", URL: "https://demo.example/", Clicks: 2, Impressions: 10, Position: 1, Brand: 1},
		}
	})
	b.check(b.load())
	b.server.BrandSplit = true
	b.server.Refuse = func(_ *http.Request, body string) (int, string) {
		if strings.Contains(body, "2026-12-04") && strings.Contains(body, "brandedClassification") {
			return http.StatusForbidden, `{"error":{"code":403,"errors":[{"reason":"forbidden"}]}}`
		}
		return 0, ""
	}
	if err := b.load(); google.KindOf(err) != google.Access {
		t.Fatalf("expected interruption, got %v", err)
	}
	b.server.Refuse = nil
	b.check(b.load())
	site, err := b.store.Site(t.Context(), b.site)
	b.check(err)
	totals, err := b.store.PageTotals(t.Context(), site, span("2026-12-04", "2026-12-04"))
	b.check(err)
	if !site.BrandSplit || len(totals) != 1 || totals[0].Brand == nil || *totals[0].Brand != 5 {
		t.Errorf("missing brand clicks after retry: %+v", totals)
	}
}

func TestSettingsChangedDuringAnalyticsLoad(t *testing.T) {
	for _, dimension := range []string{"hostName", "landingPage"} {
		t.Run(dimension, func(t *testing.T) {
			b := set(t, func(g *fake.Google, s *store.Site) {
				s.SearchConsole = ""
				g.Visits = []fake.Visit{
					{Day: "2026-12-25", Host: "demo.example", Landing: "/", Channel: "google / organic", Sessions: 2, Orders: 1, Revenue: 10},
					{Day: "2026-12-25", Host: "other.example", Landing: "/", Channel: "google / organic", Sessions: 2},
				}
			})
			next, err := b.store.Site(t.Context(), b.site)
			b.check(err)
			if dimension == "hostName" {
				next.Analytics = "properties/2"
			} else {
				next.Currency = "EUR"
			}
			b.server.Refuse = func(_ *http.Request, body string) (int, string) {
				if strings.Contains(body, dimension) {
					if err := b.store.SaveSite(t.Context(), next); err != nil {
						t.Error(err)
					}
				}
				return 0, ""
			}
			if err := b.load(); !errors.Is(err, store.ErrAnalyticsChanged) {
				t.Errorf("expected an outdated report error, got %v", err)
			}
			site, err := b.store.Site(t.Context(), b.site)
			b.check(err)
			if site.Analytics != next.Analytics || site.Currency != next.Currency {
				t.Errorf("settings overwritten: %+v", site)
			}
			days, err := b.store.LoadedDays(t.Context(), b.site, store.Analytics)
			b.check(err)
			if len(days) != 0 {
				t.Errorf("saved %d days from the previous configuration", len(days))
			}
		})
	}
}

func TestOtherSitesInTheSameProperty(t *testing.T) {
	visit := func(host string, cents float64) fake.Visit {
		return fake.Visit{Day: "2026-12-20", Host: host, Landing: "/", Channel: "google / organic", Sessions: 50, Orders: 1, Revenue: cents}
	}
	b := set(t, func(g *fake.Google, _ *store.Site) {
		g.Visits = []fake.Visit{visit("demo.example", 10), visit("shop.demo.example", 5), visit("demo.other", 70)}
		g.Search = []fake.Search{{Day: "2026-12-20", URL: "https://demo.example/", Clicks: 1, Impressions: 1}}
	})
	b.check(b.load())
	if got := b.pages("2026-12-20", "2026-12-20")["/"][1]; got != 1500 {
		t.Errorf("%d cents", got)
	}
	b = set(t, func(g *fake.Google, _ *store.Site) { g.Visits = []fake.Visit{visit("demo.other", 70)} })
	if err := b.load(); err == nil {
		t.Error("a property of another site was accepted")
	}
	runs, err := b.store.LastRuns(t.Context(), b.site)
	b.check(err)
	if run := runs[store.Analytics]; run.Problem != WrongHost || run.Details != "demo.other" {
		t.Errorf("%+v", run)
	}
}

func TestPagesThatDifferByParameters(t *testing.T) {
	b := set(t, func(g *fake.Google, _ *store.Site) {
		g.Search = []fake.Search{
			{Day: "2026-12-20", URL: "https://demo.example/product?id=5", Clicks: 9, Impressions: 10},
			{Day: "2026-12-20", URL: "https://demo.example/product?id=6", Clicks: 9, Impressions: 10},
			{Day: "2026-12-20", URL: "https://demo.example/?id=7", Clicks: 20, Impressions: 30},
			{Day: "2026-12-20", URL: "https://demo.example/", Clicks: 9, Impressions: 10},
		}
		g.Visits = []fake.Visit{
			{Day: "2026-12-20", Host: "demo.example", Landing: "/product?id=5&gclid=1", Channel: "google / organic", Sessions: 5, Orders: 1, Revenue: 7},
			{Day: "2026-12-20", Host: "demo.example", Landing: "/", Channel: "google / organic", Sessions: 3, Orders: 1, Revenue: 12},
			{Day: "2026-12-20", Host: "demo.example", Landing: "/?id=7", Channel: "google / organic", Sessions: 4, Orders: 1, Revenue: 23},
		}
	})
	b.check(b.load())
	got := b.pages("2026-12-20", "2026-12-20")
	for path, want := range map[string][2]int64{"/product?id=5": {9, 700}, "/product?id=6": {9, 0}, "/": {9, 1200}, "/?id=7": {20, 2300}} {
		if got[path] != want {
			t.Errorf("%s: got %v, want %v", path, got[path], want)
		}
	}
}

func TestBlogOnASubdomain(t *testing.T) {
	b := set(t, func(g *fake.Google, _ *store.Site) {
		g.Search = []fake.Search{
			{Day: "2026-12-20", URL: "https://demo.example/", Clicks: 90, Impressions: 100},
			{Day: "2026-12-20", URL: "https://blog.demo.example/how-to-choose/", Clicks: 9, Impressions: 10},
			{Day: "2026-12-20", URL: "android-app://com.demo/x", Clicks: 120, Impressions: 130},
		}
		g.Visits = []fake.Visit{{Day: "2026-12-20", Host: "blog.demo.example", Landing: "/how-to-choose/", Channel: "google / organic", Sessions: 5, Orders: 1, Revenue: 7}}
	})
	b.check(b.load())
	site, err := b.store.Site(t.Context(), b.site)
	b.check(err)
	if site.Origin != "https://demo.example" {
		t.Errorf("unexpected site origin: %s", site.Origin)
	}
	if got := b.pages("2026-12-20", "2026-12-20"); got["/how-to-choose/"] != [2]int64{9, 700} || len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func TestNewSiteWithoutData(t *testing.T) {
	b := set(t, nil)
	b.check(b.load())
	if got := b.pages("2026-12-01", "2026-12-31"); len(got) != 0 {
		t.Errorf("%v", got)
	}
	b.check(b.collector.All(t.Context()))
	if _, busy := b.collector.Progress(b.site); busy {
		t.Error("the load has ended, and its progress has not")
	}
}
