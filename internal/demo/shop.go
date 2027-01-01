// Package demo makes two synthetic sites: a shop with purchases in GA4 and a
// company that sells to companies, with leads and payments from a CRM. Nothing
// in them is real.
package demo

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// Fill writes both sites into an empty database. The numbers are always the
// same, and only the dates move with the calendar.
func Fill(ctx context.Context, s *store.Store, now time.Time) error {
	if err := fillShop(ctx, s, store.Day(now)); err != nil {
		return fmt.Errorf("demo shop: %w", err)
	}
	if err := fillCompany(ctx, s, store.Day(now)); err != nil {
		return fmt.Errorf("demo company: %w", err)
	}
	return nil
}

const (
	history    = 420 // days
	bestSeller = "/shoes/leather-ankle-boots/"
	closedFor  = 63 // days ago the best seller was closed for Google
	brokenFor  = 30 // days ago the bags began to sell worse
	slipped    = "/shoes/"
	slippedFor = 33 // days ago this page went down in Google
)

type product struct {
	path    string
	section string
	clicks  float64 // on an ordinary day
	brand   float64 // share of searches with the name of the shop
	rate    float64 // orders per click
	price   float64
	id      int32
}

var words = map[string][2][]string{
	"/shoes/": {{"leather", "suede", "canvas", "waterproof", "vegan", "winter", "white", "black", "brown", "wide-fit", "classic", "kids"},
		{"ankle-boots", "sneakers", "loafers", "sandals", "chelsea-boots", "ballet-flats", "hiking-boots", "slippers", "derby-shoes", "running-shoes"}},
	"/bags/": {{"leather", "canvas", "small", "large", "waterproof", "vintage", "black", "beige", "red", "laptop", "travel", "quilted", "woven", "suede", "minimalist"},
		{"backpack", "tote", "crossbody", "clutch", "shopper", "belt-bag", "duffel", "satchel", "messenger-bag", "bucket-bag", "wallet", "card-holder"}},
	"/accessories/": {{"leather", "wool", "silk", "knitted", "reversible", "slim", "striped", "warm", "gift"},
		{"belt", "scarf", "gloves", "hat", "key-ring", "socks", "umbrella", "shoelaces", "insoles", "care-kit"}},
	"/blog/": {{"how-to-clean", "how-to-choose", "how-to-store", "what-to-wear-with", "best", "how-to-repair", "size-guide-for", "history-of", "trends-in", "how-to-break-in"},
		{"suede-shoes", "leather-boots", "white-sneakers", "a-leather-bag", "winter-boots", "sandals", "a-backpack", "loafers", "hiking-boots", "canvas-shoes"}},
}

func catalog(r *rand.Rand) []*product {
	list := []*product{{path: "/", section: "/", clicks: 95, brand: 0.72, rate: 0.021, price: 74}}
	add := func(section string, top, brand, rate, price float64) {
		lists := words[section]
		var paths []string
		for _, second := range lists[1] {
			for _, first := range lists[0] {
				paths = append(paths, section+first+"-"+second+"/")
			}
		}
		r.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
		if section == "/shoes/" { // the best seller is always the same page
			at := slices.Index(paths, bestSeller)
			paths[0], paths[at] = paths[at], paths[0]
		}
		list = append(list, &product{path: section, section: section, clicks: top * 1.3, brand: brand, rate: rate * 0.8, price: price})
		for i, path := range paths {
			p := &product{path: path, section: section, clicks: top / math.Pow(float64(i+1), 0.95), brand: brand,
				rate: rate * math.Exp(0.45*r.NormFloat64()-0.1), price: price * math.Exp(0.3*r.NormFloat64()-0.045)}
			if path == bestSeller {
				p.rate, p.price = rate*1.9, price*1.35
			}
			list = append(list, p)
		}
	}
	add("/shoes/", 33, 0.02, 0.013, 86)
	add("/bags/", 21, 0.02, 0.011, 97)
	add("/accessories/", 9, 0.01, 0.015, 24)
	add("/blog/", 46, 0, 0.0004, 70)
	for i, name := range []string{"delivery", "returns", "size-guide", "contacts", "gift-cards", "careers", "stores", "care-instructions"} {
		list = append(list, &product{path: "/help/" + name + "/", section: "/help/", clicks: 3 / float64(i+1), brand: 0.5, rate: 0.0015, price: 74})
	}
	list = append(list, &product{path: "/outlet/", section: "/outlet/", clicks: 4.5, rate: 0.012, price: 45})
	return list
}

// poisson draws how many times something rare happens.
func poisson(r *rand.Rand, mean float64) int {
	if mean > 60 {
		return max(0, int(math.Round(mean+math.Sqrt(mean)*r.NormFloat64())))
	}
	limit, product, n := math.Exp(-mean), r.Float64(), 0
	for product > limit {
		product *= r.Float64()
		n++
	}
	return n
}

// season makes weekends quieter, November busier, and the whole year grow.
func season(day time.Time, ago int) float64 {
	week := [7]float64{0.86, 1.08, 1.07, 1.05, 1.03, 0.98, 0.93}[day.Weekday()]
	peak := 1 + 0.42*math.Exp(-math.Pow(float64(day.YearDay()-332)/17, 2)) + 0.12*math.Exp(-math.Pow(float64(day.YearDay()-95)/25, 2))
	return week * peak * (1.12 - 0.3*float64(ago)/history)
}

func fillShop(ctx context.Context, s *store.Store, today time.Time) error {
	const origin = "https://demo-shop.example"
	site := store.Site{Name: "demo-shop.example", Origin: origin, SearchConsole: "sc-domain:demo-shop.example", Analytics: "properties/100000001", AnalyticsName: "Demo shop",
		BrandSplit: true, Currency: "USD", TimeZone: "Europe/Warsaw", Money: store.MoneyGA4, WindowDays: 60}
	id, err := s.AddSite(ctx, site)
	if err != nil {
		return err
	}
	site.ID = id
	r := rand.New(rand.NewPCG(20, 26))
	list := catalog(r)
	// People come back to the cart straight from the address bar. GA4 still counts
	// Google as the source, and the cart has no clicks in Search Console.
	list = append(list, &product{path: "/cart/", section: "/cart/"}, &product{path: "/checkout/", section: "/checkout/"})
	index, err := s.Index(ctx, id)
	if err != nil {
		return err
	}
	addresses := make([]pages.Address, len(list))
	for i, p := range list {
		addresses[i], _ = pages.Parse(origin + p.path)
	}
	if err := index.Add(ctx, addresses); err != nil {
		return err
	}
	for i, p := range list {
		p.id = index.ID(addresses[i].Key)
	}
	brandSince := time.Date(2026, 2, 21, 0, 0, 0, 0, time.UTC)
	var landings []store.LandingRow
	var totals []store.LandingTotal
	months := map[time.Time]*store.ShopMonth{}
	for ago := history; ago >= 1; ago-- {
		day := today.AddDate(0, 0, -ago)
		factor := season(day, ago)
		var rows []store.SearchRow
		var searched store.SearchTotal
		total := store.LandingTotal{Day: day}
		sell := func(page int32, sessions, orders int, price float64) {
			row := store.LandingRow{Day: day, Page: page, Sessions: int32(sessions), Orders: int32(orders)}
			for range orders {
				row.Cents += int64(math.Round(price*math.Exp(0.35*r.NormFloat64()-0.06))) * 100
			}
			total.Sessions += row.Sessions
			total.Orders += row.Orders
			total.Cents += row.Cents
			landings = append(landings, row)
		}
		for _, p := range list {
			mean := p.clicks * factor
			if p.path == bestSeller && ago <= closedFor {
				mean *= math.Exp(-float64(closedFor-ago) / 4) // Google forgets a closed page within days
				if closedFor-ago > 14 {
					mean = 0
				}
			}
			lower := 0.0
			seen := poisson(r, mean*24+p.clicks*0.4)
			if p.path == slipped && ago <= slippedFor { // shown as often, but further down
				mean, lower = mean*0.4, 4.6
			}
			clicks := poisson(r, mean)
			if mean == 0 || seen == 0 {
				continue
			}
			row := store.SearchRow{Page: p.id, Clicks: int32(clicks), Impressions: int32(max(seen, clicks)), Position: float32(3 + 40/(4+p.clicks) + r.Float64() + lower)}
			if !day.Before(brandSince) {
				brand := int32(min(clicks, poisson(r, mean*p.brand)))
				row.Brand = &brand
			}
			searched.Clicks += row.Clicks
			searched.Impressions += row.Impressions
			rows = append(rows, row)
			rate := p.rate
			if p.section == "/bags/" && ago <= brokenFor {
				rate *= 0.35
			}
			if sessions := poisson(r, float64(clicks)*0.84); sessions > 0 {
				sell(p.id, sessions, min(sessions, poisson(r, float64(clicks)*rate)), p.price)
			}
		}
		if ago > 2 { // the last days in Search Console are not final yet
			if err := s.SaveSearchDay(ctx, id, day, searched, rows); err != nil {
				return err
			}
		}
		orders := float64(total.Orders)
		sell(0, poisson(r, 9*factor), poisson(r, orders*0.024), 74)
		sell(list[len(list)-2].id, poisson(r, 5*factor), poisson(r, orders*0.03), 81)
		sell(list[len(list)-1].id, poisson(r, 2*factor), poisson(r, orders*0.017), 88)
		others := poisson(r, 11.5*factor)
		total.AllSessions = total.Sessions + int32(poisson(r, 1150*factor))
		total.AllOrders = total.Orders + int32(others)
		total.AllCents = total.Cents + int64(math.Round(float64(others)*78*math.Exp(0.08*r.NormFloat64())))*100
		totals = append(totals, total)
		// Some buyers refuse cookies, so the shop sees more orders than GA4.
		month := day.AddDate(0, 0, 1-day.Day())
		if months[month] == nil {
			months[month] = &store.ShopMonth{Month: month}
		}
		more := poisson(r, float64(total.AllOrders)*0.09)
		months[month].Orders += total.AllOrders + int32(more)
		months[month].Cents += total.AllCents + int64(more)*7800
	}
	first, last := today.AddDate(0, 0, -history), today.AddDate(0, 0, -1)
	if err := s.SaveLandingDays(ctx, site, first, last, totals, landings); err != nil {
		return err
	}
	var complete []store.ShopMonth
	for month, m := range months {
		if month.Before(first) || month.AddDate(0, 1, 0).After(today) {
			continue // the shop adds up only whole months
		}
		complete = append(complete, *m)
	}
	if err := s.SaveShopMonths(ctx, id, complete, nil); err != nil {
		return err
	}
	found, issues := shopAudit(today, list)
	if err := s.SaveAudit(ctx, id, found, issues); err != nil {
		return err
	}
	return journal(ctx, s, id, first, last, store.SearchConsole, store.Analytics, store.Auditor)
}

// journal writes down that the sources were read, as a real load does.
func journal(ctx context.Context, s *store.Store, site int32, first, last time.Time, sources ...string) error {
	for _, source := range sources {
		run, err := s.StartRun(ctx, site, source)
		if err != nil {
			return err
		}
		done := store.Run{ID: run}
		if source != store.Auditor { // an audit has no days
			until := last
			if source == store.SearchConsole {
				until = last.AddDate(0, 0, -2)
			}
			done.First, done.Last = &first, &until
		}
		if err := s.FinishRun(ctx, done); err != nil {
			return err
		}
	}
	return nil
}

type finding struct {
	kind, priority string
	code           string
	title          string
	weight         float64
	paths          []string
	details        string
	wholeSite      bool
	review         bool
	share          float64 // when SEO Auditor does not count pages
}

// audit turns findings into what SEO Auditor would answer.
func audit(host string, today time.Time, base int, findings []finding) (store.Audit, []store.Issue) {
	score := 100.0
	var issues []store.Issue
	for _, f := range findings {
		share := f.share
		if share == 0 {
			share = float64(len(f.paths)) / float64(base)
		}
		words := advice[f.kind]
		issue := store.Issue{Code: f.kind, Kind: f.kind, Priority: f.priority, Title: f.title, Action: words[0], Reason: words[1], Fix: words[2], Weight: float32(f.weight), Points: float32(f.weight * share), Pages: int32(len(f.paths)), WholeSite: f.wholeSite, Review: f.review}
		if f.code != "" {
			issue.Code = f.code
		}
		if f.review {
			issue.Points = 0
		}
		for _, path := range f.paths {
			a, _ := pages.Parse("https://" + host + path)
			issue.Addresses = append(issue.Addresses, store.IssuePage{Key: a.Key, URL: a.Path, Details: f.details})
		}
		score -= float64(issue.Points)
		issues = append(issues, issue)
	}
	rounded := float32(math.Round(score*100) / 100)
	return store.Audit{AuditID: "00000000-0000-4000-8000-000000000001", Audited: today.AddDate(0, 0, -1).Add(9 * time.Hour), Score: &rounded, Pages: int32(base)}, issues
}

func shopAudit(today time.Time, list []*product) (store.Audit, []store.Issue) {
	inside := func(section string, from, to int) (paths []string) {
		n := 0
		for _, p := range list {
			if p.section == section && p.path != section && p.path != bestSeller {
				if n++; n > from && n <= to {
					paths = append(paths, p.path)
				}
			}
		}
		return paths
	}
	base := 0
	for _, p := range list {
		if !strings.HasPrefix(p.path, "/c") {
			base++
		}
	}
	return audit("demo-shop.example", today, base, []finding{
		{kind: "traffic_loss", priority: "critical", title: "Pages with visitors from Google are gone", weight: 15, share: 0.034, paths: []string{bestSeller, "/outlet/"}},
		{kind: "description_missing", priority: "medium", title: "No meta description", weight: 5, paths: slices.Concat(inside("/blog/", 0, 100), inside("/help/", 0, 8))},
		{kind: "images_alt", priority: "low", title: "Images without alt", weight: 2, paths: slices.Concat(inside("/bags/", 60, 180), inside("/accessories/", 0, 90))},
		{kind: "h1_missing", priority: "medium", title: "No H1", weight: 5, paths: inside("/bags/", 135, 180)},
		{kind: "title_duplicate", priority: "medium", title: "The same title on several pages", weight: 5, paths: inside("/accessories/", 40, 74)},
		{kind: "slow_response", priority: "medium", title: "Slow answer of the server", weight: 5, paths: append(inside("/bags/", 0, 25), "/bags/"), details: "1,900 ms"},
		{kind: "broken_links", priority: "high", title: "Links to pages that are gone", weight: 10, paths: slices.Concat(inside("/blog/", 0, 6), inside("/shoes/", 3, 5))},
		{kind: "noindex", priority: "high", title: "The page is closed for Google", weight: 50, paths: []string{bestSeller}, details: "meta robots: noindex"},
		{kind: "redirect_links", priority: "medium", title: "Links go through a redirect", weight: 5, paths: inside("/shoes/", 8, 20)},
		{kind: "security_headers", priority: "low", title: "No security headers", weight: 2, share: 0.8, wholeSite: true, paths: []string{"/"}},
		{kind: "robots_blocked", code: "robots_blocked-low", priority: "low", title: "robots.txt closes the page", weight: 2, paths: []string{"/outlet/"}, review: true, details: "Disallow: /outlet/"},
	})
}
