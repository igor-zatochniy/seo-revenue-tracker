package web

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/demo"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
)

type memory struct{ settings local.Settings }

func (m *memory) Settings() local.Settings { return m.settings }
func (m *memory) Change(change func(*local.Settings)) error {
	change(&m.settings)
	return nil
}

func TestClientReport(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	settings := &memory{}
	p := visit(t, New(Config{Store: s, Settings: settings, Demo: true}))
	p.sees(p.open("/sites/1"), `href="/sites/1/report"`)
	p.sees(p.open("/sites/1/fixes"), `href="/sites/1/report"`)

	page := p.open("/sites/1/report")
	p.sees(page, "9 fixes in the order of revenue", "SEO report for demo-shop.example", "The page is closed for Google (noindex)", "Remove noindex from the page.",
		`href="https://demo-shop.example/shoes/leather-ankle-boots/"`, "Pages that lost visitors", "Not about revenue", "It is not a promise of what a fix adds.", "made up", "data-print")
	for _, advice := range []string{"look for the reason", "start there", "Prepared by", "Questions about the report"} {
		if strings.Contains(page, advice) {
			t.Errorf("a client reads %q", advice)
		}
	}
	// Security headers are not among the fixes that have a place.
	order, apart, found := strings.Cut(page, "Not about revenue")
	if !found || strings.Contains(order, "No security headers") || !strings.Contains(apart, "No security headers") {
		t.Error("security headers stand in the order by money")
	}

	long := strings.Repeat("я", 500)
	p.sees(p.send("/sites/1/report", url.Values{"name": {"  Igor\n <b>Z</b> "}, "contact": {long}}), "Prepared by Igor &lt;b&gt;Z&lt;/b&gt;", "Questions about the report: Igor &lt;b&gt;Z&lt;/b&gt;, яя")
	if got := settings.settings.Author; got.Name != "Igor <b>Z</b>" || len([]rune(got.Contact)) != longestName {
		t.Errorf("%+v", got)
	}
	// The name is the same for all sites and in both languages.
	p.sees(p.send("/language", url.Values{"here": {"/sites/2/report"}}), "4 правки у порядку доходу", "Автор звіту: Igor", "SEO-звіт для demo-b2b.example", "оплати з CRM")
	p.sees(p.open("/sites/1/report"), "Відкрити для Google 1 сторінку.", "випадково таке майже не трапляється.")
	if strings.Contains(p.open("/sites/1/report"), "шукайте причину") {
		t.Error("a client is asked to look for the reason")
	}
	if problems := p.send("/sites/1/report", url.Values{}); strings.Contains(problems, "Автор звіту") {
		t.Error("the name is not removed")
	}
}

func TestReportWithoutData(t *testing.T) {
	s := storetest.Open(t)
	id, err := s.AddSite(t.Context(), store.Site{Name: "new.example", Origin: "https://new.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60})
	if err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Settings: &memory{}, Demo: true}))
	p.sees(p.open(fmt.Sprintf("/sites/%d/report", id)), "No data yet")
}

func TestFixesApart(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	byMoney := p.open("/sites/1/fixes")
	list, rest, _ := strings.Cut(byMoney, "Not about revenue")
	if strings.Contains(list, "No security headers") || !strings.Contains(rest, `id="security_headers"`) {
		t.Error("by money, security headers belong below the list")
	}
	p.sees(byMoney, "They do not affect positions directly.")
	byPages := p.open("/sites/1/fixes?by=pages")
	p.sees(byPages, `id="security_headers"`, "not in the order by money", "no. 1 by money")
	if strings.Contains(byPages, "Not about revenue") {
		t.Error("by pages, everything is in one list")
	}
}

// A link to a problem leads to a place that exists, doubts included.
func TestLinksToFixes(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	fixes := p.open("/sites/1/fixes")
	screens := []string{p.open("/sites/1")}
	for _, page := range regexp.MustCompile(`/sites/1/pages/\d+`).FindAllString(fixes, -1) {
		screens = append(screens, p.open(page))
	}
	codes := map[string]bool{}
	for _, code := range regexp.MustCompile(`/sites/1/fixes#([^"]+)"`).FindAllStringSubmatch(strings.Join(screens, ""), -1) {
		codes[code[1]] = true
	}
	if len(codes) < 9 {
		t.Errorf("%d links to problems, want all of them", len(codes))
	}
	for code := range codes {
		if strings.Count(fixes, `id="`+code+`"`) != 1 {
			t.Errorf("a link leads to #%s, and the fixes have no such place", code)
		}
	}
}

// The sums in the report agree with their total, and no page is there twice.
func TestReportAddsUp(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	number := func(text string) int {
		n, err := strconv.Atoi(strings.ReplaceAll(text, ",", ""))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, site := range []string{"1", "2"} {
		page := p.open("/sites/" + site + "/report")
		sum := 0
		for _, found := range regexp.MustCompile(`<div class="worth"><strong>\$([\d,]+)</strong>`).FindAllStringSubmatch(page, -1) {
			sum += number(found[1])
		}
		total := regexp.MustCompile(`Together: \$([\d,]+) in an ordinary month`).FindStringSubmatch(page)
		if sum == 0 || total == nil || number(total[1]) != sum {
			t.Errorf("site %s: the lines give %d, the total is %v", site, sum, total)
		}
	}
	p.sees(p.open("/sites/1/report"), "1 page already counted above", "A page with several problems is counted once, in the first fix.")
	p.sees(p.open("/sites/1/fixes"), "A page can be in several fixes, so do not add the sums up.")
	p.sees(p.open("/sites/1"), "A page can be in several fixes, so do not add the sums up.")
}

// Pages without visitors bring nothing, and a fix that adds only them does not
// bring $0. A problem from a newer SEO Auditor is named in English all the same.
func TestReportCountsPagesWithoutVisitors(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	at := func(paths ...string) (list []store.IssuePage) {
		for _, path := range paths {
			list = append(list, store.IssuePage{Key: "demo-shop.example" + strings.TrimSuffix(path, "/"), URL: path})
		}
		return list
	}
	const boots = "/shoes/leather-ankle-boots/"
	err := s.SaveAudit(t.Context(), 1, store.Audit{AuditID: "00000000-0000-4000-8000-000000000151", Audited: time.Now(), Pages: 500}, []store.Issue{
		{Code: "noindex", Kind: "noindex", Priority: "high", Title: "Закрито", Weight: 50, Points: 1, Pages: 1, Addresses: at(boots)},
		{Code: "brand_new", Kind: "brand_new", Priority: "high", Title: "Нова проблема", Action: "Нова дія", Reason: "Нова причина", Weight: 30, Points: 1, Pages: 3, Addresses: at(boots, "/nobody-1/", "/nobody-2/")},
	})
	if err != nil {
		t.Fatal(err)
	}
	page := visit(t, New(Config{Store: s, Demo: true})).open("/sites/1/report")
	if strings.Contains(page, "$0</strong>") || !strings.Contains(page, "<small>Already counted above</small>") {
		t.Error("a fix without money of its own shows $0")
	}
	if !strings.Contains(page, "<h4>Brand new</h4>") || strings.Contains(page, "Нова") {
		t.Error("the new problem is not named in English")
	}
}

func TestKinds(t *testing.T) {
	if got := (view{Lang: english}).Kind("canonical_wrong", "Canonical веде на сторінку з іншим вмістом"); got != "Canonical leads to a page with different content" {
		t.Error(got)
	}
	// A problem from a newer SEO Auditor: no Ukrainian words in English.
	if got := (view{Lang: english}).Kind("brand_new_problem", "Нова проблема"); got != "Brand new problem" {
		t.Error(got)
	}
	if got := (view{Lang: ukrainian}).Kind("brand_new_problem", "Нова проблема"); got != "Нова проблема" {
		t.Error(got)
	}
}
