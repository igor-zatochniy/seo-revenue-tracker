package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// Group is four weeks of the company. The last two closed groups, A and B, have
// the numbers of the specification, and demo/groups.sql checks them in plain SQL.
type Group struct {
	Name string
	From time.Time
	Rows []Row
}

// Row is one landing page of a group.
type Row struct {
	Path      string
	Clicks    int
	Brand     int
	Sessions  int
	Leads     int
	Qualified int
	Early     int // deals that pay on the 12th day
	Late      int // deals that pay on the 43rd day
	Price     int64
}

const (
	groupDays = 28
	window    = 60
)

var (
	groupA = []Row{{"/erp/", 1600, 300, 1440, 40, 20, 4, 4, 1500}, {"/crm/", 800, 180, 710, 20, 10, 4, 0, 1200}, {"/blog/", 10000, 300, 8750, 6, 2, 1, 0, 500}}
	groupB = []Row{{"/erp/", 1200, 300, 1080, 32, 16, 2, 4, 1500}, {"/crm/", 840, 190, 750, 21, 11, 4, 0, 1200}, {"/blog/", 12500, 350, 10900, 7, 2, 1, 0, 500}}
	before = []Row{{"/erp/", 1540, 290, 1390, 38, 19, 4, 3, 1500}, {"/crm/", 770, 170, 690, 19, 9, 3, 1, 1200}, {"/blog/", 8900, 280, 7900, 5, 2, 0, 0, 500}}
	after  = []Row{{"/erp/", 1180, 290, 1060, 31, 15, 3, 4, 1500}, {"/crm/", 860, 190, 770, 21, 11, 4, 0, 1200}, {"/blog/", 12900, 340, 11200, 7, 2, 1, 0, 500}}
)

// groups lays four-week groups on the calendar. The register of payments is
// complete up to the day before yesterday, so B is the last group whose leads
// all had 60 days to pay.
func groups(today time.Time) (list []Group, paid time.Time) {
	paid = today.AddDate(0, 0, -2)
	b := paid.AddDate(0, 0, -window-groupDays+1)
	for i := 6; i >= 1; i-- {
		list = append(list, Group{fmt.Sprintf("P%d", i), b.AddDate(0, 0, -groupDays*(i+1)), before})
	}
	list = append(list, Group{"A", b.AddDate(0, 0, -groupDays), groupA}, Group{"B", b, groupB}, Group{"C", b.AddDate(0, 0, groupDays), after}, Group{"D", b.AddDate(0, 0, 2*groupDays), after})
	return list, paid
}

func fillCompany(ctx context.Context, s *store.Store, today time.Time) error {
	const origin = "https://demo-b2b.example"
	zone, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return err
	}
	list, paid := groups(today)
	site := store.Site{Name: "demo-b2b.example", Origin: origin, SearchConsole: "sc-domain:demo-b2b.example", Analytics: "properties/100000002", AnalyticsName: "Demo company", BrandSplit: true,
		Currency: "USD", TimeZone: zone.String(), Money: store.MoneyCRM, WindowDays: window, PaymentsUntil: &paid}
	if site.ID, err = s.AddSite(ctx, site); err != nil {
		return err
	}
	if err := companyTraffic(ctx, s, site, list, today); err != nil {
		return err
	}
	leads, deals, payments := records(list, origin, zone, time.Date(paid.Year(), paid.Month(), paid.Day()+1, 0, 0, 0, 0, zone))
	files := []*crm.File{{Kind: crm.Leads, Leads: leads}, {Kind: crm.Deals, Deals: deals}, {Kind: crm.Payments, Payments: payments}}
	if _, err := s.Import(ctx, site, files, true, false); err != nil {
		return err
	}
	found, issues := audit("demo-b2b.example", today, 64, []finding{
		{kind: "description_missing", priority: "medium", title: "No meta description", weight: 5, paths: []string{"/blog/"}, share: 0.78},
		{kind: "title_duplicate", priority: "medium", title: "The same title on several pages", weight: 5, paths: []string{"/blog/"}, share: 0.2},
		{kind: "slow_response", priority: "medium", title: "Slow answer of the server", weight: 5, paths: []string{"/erp/"}, details: "1,700 ms"},
		{kind: "canonical_conflict", priority: "high", title: "Different canonical in HTML and in the header", weight: 10, paths: []string{"/crm/"}},
		{kind: "security_headers", priority: "low", title: "No security headers", weight: 2, share: 0.6, wholeSite: true, paths: []string{"/"}},
	})
	if err := s.SaveAudit(ctx, site.ID, found, issues); err != nil {
		return err
	}
	return journal(ctx, s, site.ID, list[0].From, today.AddDate(0, 0, -1), store.SearchConsole, store.Analytics, store.Auditor)
}

// spread divides a sum over the days of a group without losing anything.
func spread(sum, day int) int32 {
	return int32(sum*(day+1)/groupDays - sum*day/groupDays)
}

func companyTraffic(ctx context.Context, s *store.Store, site store.Site, list []Group, today time.Time) error {
	index, err := s.Index(ctx, site.ID)
	if err != nil {
		return err
	}
	var addresses []pages.Address
	for _, row := range groupA {
		a, _ := pages.Parse(site.Origin + row.Path)
		addresses = append(addresses, a)
	}
	if err := index.Add(ctx, addresses); err != nil {
		return err
	}
	for _, group := range list {
		var landings []store.LandingRow
		var totals []store.LandingTotal
		for n := range groupDays {
			day := group.From.AddDate(0, 0, n)
			if !day.Before(today) {
				break
			}
			var rows []store.SearchRow
			var searched store.SearchTotal
			total := store.LandingTotal{Day: day}
			for i, row := range group.Rows {
				page, brand := index.ID(addresses[i].Key), spread(row.Brand, n)
				next := store.SearchRow{Page: page, Clicks: spread(row.Clicks, n), Impressions: spread(row.Clicks*31, n), Position: float32(4 + 2*i), Brand: &brand}
				searched.Clicks += next.Clicks
				searched.Impressions += next.Impressions
				rows = append(rows, next)
				sessions := spread(row.Sessions, n)
				total.Sessions += sessions
				landings = append(landings, store.LandingRow{Day: day, Page: page, Sessions: sessions})
			}
			total.AllSessions = total.Sessions * 2
			totals = append(totals, total)
			if err := s.SaveSearchDay(ctx, site.ID, day, searched, rows); err != nil {
				return err
			}
		}
		if len(totals) > 0 {
			if err := s.SaveLandingDays(ctx, site.ID, totals[0].Day, totals[len(totals)-1].Day, totals, landings); err != nil {
				return err
			}
		}
	}
	return nil
}

// records makes the CRM of the company up to the given moment.
func records(list []Group, origin string, zone *time.Location, until time.Time) (leads []crm.Lead, deals []crm.Deal, payments []crm.Payment) {
	add := func(group Group, name, source, medium, path string, n int, qualified bool, payDay int, price int64) {
		at := time.Date(group.From.Year(), group.From.Month(), group.From.Day()+n%groupDays, 12, 0, 0, 0, zone)
		if !at.Before(until) {
			return
		}
		key := fmt.Sprintf("%s-%s-%d", group.Name, name, n+1)
		lead := crm.Lead{Key: "L-" + key, Created: at, Source: source, Medium: medium, Form: "/contact/", Updated: at}
		if path != "" {
			lead.Landing = origin + path
		}
		if qualified {
			lead.Qualified = &at
		}
		leads = append(leads, lead)
		if payDay == 0 {
			return
		}
		cents := price * 100
		deals = append(deals, crm.Deal{Key: "D-" + key, Lead: lead.Key, Status: "won", Won: &at, Cents: &cents, Currency: "USD", Updated: at})
		pay := func(id string, day int, cents int64) {
			if posted := at.Add(time.Duration(day) * 24 * time.Hour); posted.Before(until) {
				payments = append(payments, crm.Payment{Key: id + "-" + key, Deal: "D-" + key, Posted: posted, Cents: cents, Currency: "USD"})
			}
		}
		if path == "/blog/" { // one customer always gets a part of the money back
			pay("P", payDay, cents+20000)
			pay("R", 20, -20000)
			return
		}
		pay("P", payDay, cents)
	}
	for _, group := range list {
		for _, row := range group.Rows {
			for n := range row.Leads {
				day := 0
				if n < row.Early {
					day = 12
				} else if n < row.Early+row.Late {
					day = 43
				}
				add(group, row.Path[1:len(row.Path)-1], "google", "organic", row.Path, n, n < row.Qualified, day, row.Price)
			}
		}
		for n := range 4 { // the form lost the address of the page
			day := 0
			if n == 0 {
				day = 15
			}
			add(group, "lost", "google", "organic", "", n, n == 0, day, 1200)
		}
		if group.Name == "B" {
			add(group, "ads", "google", "cpc", "/erp/", 16, true, 9, 2500)
			add(group, "unknown", "", "", "/erp/", 17, true, 9, 700)
		}
	}
	return leads, deals, payments
}
