package web

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/demo"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google/fake"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

// Every text exists in both languages and takes the same arguments.
func TestWords(t *testing.T) {
	marks := regexp.MustCompile(`%(\[\d\])?s`)
	for key, text := range words {
		if text[english] == "" || text[ukrainian] == "" {
			t.Errorf("%q lacks a language", key)
		}
		if a, b := len(marks.FindAllString(text[english], -1)), len(marks.FindAllString(text[ukrainian], -1)); a != b {
			t.Errorf("%q takes %d arguments in English and %d in Ukrainian", key, a, b)
		}
	}
	for key, text := range kinds {
		if text[english] == "" || text[ukrainian] == "" {
			t.Errorf("%q lacks a language", key)
		}
	}
	for kind := range kinds {
		if advice[kind][0] == "" || advice[kind][1] == "" {
			t.Errorf("no advice about %q", kind)
		}
	}
	used := regexp.MustCompile(`(?:\.T|\.Rich) "([^"]+)"`)
	var all []byte
	for _, name := range []string{"layout", "summary", "pages", "page", "fixes", "client", "check", "leads", "preview", "connect", "settings", "message"} {
		raw, err := files.ReadFile("templates/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, raw...)
	}
	for _, found := range used.FindAllSubmatch(all, -1) {
		if _, there := words[string(found[1])]; !there && !strings.HasSuffix(string(found[1]), " ") {
			t.Errorf("templates use %q, and it is not in the dictionary", found[1])
		}
	}
}

func TestFormats(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{number(english, 1234567), "1,234,567"}, {number(ukrainian, 1234567), "1 234 567"}, {number(ukrainian, 1234), "1234"}, {number(english, -5), "−5"},
		{money(english, "USD", 123456, 0), "$1,235"}, {money(ukrainian, "UAH", 123456, 2), "1234,56 ₴"}, {money(english, "PLN", 100, 0), "1 zł"}, {money(english, "USD", -500, 0), "−$5"}, {money(english, "USD", -1, 0), "$0"},
		{percent(english, 0.053), "5.3%"}, {percent(ukrainian, 0.053), "5,3%"}, {percent(english, 1), "100%"}, {percent(english, 0), "0%"},
		{plural(ukrainian, 1, "page"), "сторінка"}, {plural(ukrainian, 22, "page"), "сторінки"}, {plural(ukrainian, 12, "page"), "сторінок"}, {plural(ukrainian, 111, "page"), "сторінок"}, {plural(english, 1, "page"), "page"},
	} {
		if got := strings.ReplaceAll(c.got, nbsp, " "); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	for text, want := range map[string]float64{"12,345.60": 12345.6, "12 345,60": 12345.6, "12.345,60": 12345.6, "1,234": 1234, "1234": 1234, "1234,5": 1234.5, "$1 200": 1200} {
		if got, ok := readNumber(text); !ok || got != want {
			t.Errorf("%q is %v, want %v", text, got, want)
		}
	}
	if _, ok := readNumber("  "); ok {
		t.Error("an empty field is not a zero")
	}
}

// person is a browser that keeps cookies.
type person struct {
	*testing.T
	*http.Client
	base string
}

func visit(t *testing.T, handler http.Handler) person {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	return person{t, &http.Client{Jar: jar}, server.URL}
}

func (p person) read(res *http.Response, err error) string {
	p.Helper()
	if err != nil {
		p.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		p.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		p.Fatalf("%s: %d %s", res.Request.URL, res.StatusCode, raw)
	}
	text := strings.ReplaceAll(string(raw), nbsp, " ")
	for _, bad := range []string{"%!", "ZgotmplZ", "&lt;nil&gt;", ">?"} {
		if at := strings.Index(text, bad); at >= 0 {
			p.Errorf("%s: %q in %q", res.Request.URL, bad, text[max(0, at-60):min(len(text), at+60)])
		}
	}
	return text
}

func (p person) open(path string) string { p.Helper(); return p.read(p.Get(p.base + path)) }

func (p person) send(path string, form url.Values) string {
	p.Helper()
	return p.read(p.PostForm(p.base+path, form))
}

func (p person) upload(path, field string, contents map[string]string) string {
	p.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	names := make([]string, 0, len(contents))
	for name := range contents {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		part, _ := writer.CreateFormFile(field, name)
		_, _ = io.WriteString(part, contents[name])
	}
	_ = writer.Close()
	return p.read(p.Post(p.base+path, writer.FormDataContentType(), &body))
}

func (p person) sees(text string, parts ...string) {
	p.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			p.Errorf("%q is not on the page", part)
		}
	}
}

func TestDemoInBothLanguages(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	screens := []string{"/", "/sites/1", "/sites/1/pages", "/sites/1/pages?q=boots&sort=brand&in=/shoes/", "/sites/1/pages?from=500", "/sites/1/pages?q=nothing-like-this", "/sites/1/pages/1", "/sites/1/fixes", "/sites/1/fixes?by=pages", "/sites/1/report", "/sites/1/check", "/sites/1/settings",
		"/sites/2", "/sites/2/pages", "/sites/2/fixes", "/sites/2/report", "/sites/2/leads", "/sites/2/leads?window=30", "/sites/2/leads?window=90", "/sites/2/check", "/sites/2/settings"}
	for _, address := range screens {
		p.open(address)
	}
	p.sees(p.open("/"), "What to fix first", "In /bags/ orders fell", "Clicks fell more than usual", "0 clicks instead of ", "Half of the value of the site is on ", "SEO Auditor: The page is closed for Google (noindex)", "The position went from ")
	p.sees(p.open("/sites/1/pages"), "clicks −100%")
	p.sees(p.open("/sites/2"), "no valuable page fell clearly below its usual clicks")
	p.sees(p.send("/language", url.Values{"here": {"/sites/1/fixes"}}), `lang="uk"`, "Сторінку закрито від індексації Google", "№ 10 за часткою сторінок")
	for _, address := range screens {
		p.open(address)
	}
	// Every page of the catalog opens, also those without clicks.
	for _, page := range []string{"/cart/", "/shoes/leather-ankle-boots/"} {
		list := p.open("/sites/1/pages?q=" + page)
		link := regexp.MustCompile(`/sites/1/pages/\d+`).FindString(list)
		p.sees(p.open(link), page)
		if page != "/cart/" {
			p.sees(p.open(link), "замість приблизно", "середній із трьох попередніх періодів")
		}
	}
	for address, want := range map[string]int{"/sites/99": 404, "/sites/x": 404, "/sites/1/pages/999999": 404, "/nothing": 404, "/connect": 404} {
		res, err := p.Get(p.base + address)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: %d, want %d", address, res.StatusCode, want)
		}
	}
}

func TestStrangersStayOut(t *testing.T) {
	s := storetest.Open(t)
	p := visit(t, New(Config{Store: s, Demo: true}))
	try := func(method, host string, headers map[string]string) int {
		req, _ := http.NewRequest(method, p.base+"/language", strings.NewReader("here=/"))
		req.Host = host
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for name, text := range headers {
			req.Header.Set(name, text)
		}
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if got := try("POST", "evil.example:8090", nil); got != http.StatusForbidden {
		t.Errorf("another host name: %d", got)
	}
	if got := try("POST", "127.0.0.1:8090", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}); got != http.StatusForbidden {
		t.Errorf("a form on another site: %d", got)
	}
	for _, host := range []string{"127.0.0.1:8090", "localhost:8090", "[::1]:8090"} {
		if got := try("POST", host, map[string]string{"Origin": "http://" + host, "Sec-Fetch-Site": "same-origin"}); got != http.StatusSeeOther {
			t.Errorf("%s: %d", host, got)
		}
	}
	// A redirect never leaves the program.
	for _, to := range []string{"https://evil.example/", "//evil.example/", "javascript:alert(1)", ""} {
		w := httptest.NewRecorder()
		back(w, httptest.NewRequest("GET", "/", nil), to, "done", "saved")
		if at := w.Header().Get("Location"); !strings.HasPrefix(at, "/?") {
			t.Errorf("%q leads to %q", to, at)
		}
	}
}

// now runs a load at once, so that a test does not have to wait.
type now struct {
	*testing.T
	collector *collect.Collector
}

func (n now) Start(site int32) { _ = n.collector.Site(n.Context(), site) }
func (n now) Progress(int32) (collect.Progress, bool) {
	return collect.Progress{Source: store.SearchConsole, Done: 3, Total: 10}, false
}
func (n now) ReadAudit(context.Context, store.Site, bool) (bool, error) { return false, nil }

func TestFromSignInToRevenue(t *testing.T) {
	server := fake.Start(t.Cleanup)
	server.Properties["sc-domain:my-shop.example"] = "siteOwner"
	server.Analytics = map[string]string{"properties/1": "Blog", "properties/2": "My-Shop.example – GA4"}
	server.Currency = "PLN"
	for ago := 90; ago >= 1; ago-- {
		date := time.Now().UTC().AddDate(0, 0, -ago).Format(time.DateOnly)
		if ago > 2 {
			server.Search = append(server.Search, fake.Search{Day: date, URL: "https://my-shop.example/boots/", Clicks: 20, Impressions: 300, Position: 3})
		}
		server.Visits = append(server.Visits, fake.Visit{Day: date, Host: "my-shop.example", Landing: "/boots/", Channel: "google / organic", Sessions: 18, Orders: 2, Revenue: 250})
	}
	dir := t.TempDir()
	home, err := local.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	t.Setenv("SEO_AUDITOR_HOME", dir) // no SEO Auditor on this computer
	account, err := google.Open(filepath.Join(dir, "google.json"), server.Endpoints())
	if err != nil {
		t.Fatal(err)
	}
	s := storetest.Open(t)
	p := visit(t, New(Config{Store: s, Google: account, Loader: now{t, collect.New(s, account)}, Settings: home}))

	p.sees(p.open("/"), "Your own key to Google", "Publish app")
	p.sees(p.upload("/connect/client", "client", map[string]string{"client.json": `{"web":{}}`}), "Desktop app", `role="alert"`)
	p.sees(p.upload("/connect/client", "client", map[string]string{"client.json": fake.ClientFile}), "my-project", "Sign in to Google")
	// The button leads to Google and back to the start page of the program.
	signed := p.open("/connect/google")
	p.sees(signed, "Google is connected", "my-shop.example", `value="properties/2" selected`)
	if strings.Contains(signed, "the-code") {
		t.Error("the code of the sign-in is left on the page")
	}
	// A form left open while access changes must not silently create a site without GA4.
	p.sees(p.send("/connect/site", url.Values{"search": {"sc-domain:my-shop.example"}, "analytics": {"properties/99"}}), `role="alert"`)
	if sites, err := s.Sites(t.Context()); err != nil || len(sites) != 0 {
		t.Fatalf("unexpected site after choosing an unavailable property: %v, %v", sites, err)
	}
	summary := p.send("/connect/site", url.Values{"search": {"sc-domain:my-shop.example"}, "analytics": {"properties/2"}})
	p.sees(summary, "my-shop.example", "7,000 zł", "Revenue from Google by month")
	p.sees(p.open("/sites/1/pages"), "/boots/")
	p.sees(p.open("/sites/1/check"), "On pages with clicks from Google", "Search Console")
	// A site that Google did not offer cannot be added.
	p.send("/connect/site", url.Values{"search": {"sc-domain:evil.example"}})
	if sites, err := s.Sites(t.Context()); err != nil || len(sites) != 1 {
		t.Errorf("%d sites, %v", len(sites), err)
	}
	now := time.Now().UTC()
	month := now.AddDate(0, 0, -now.Day()).Format("2006-01")
	p.sees(p.send("/sites/1/shop", url.Values{"orders-" + month: {"100"}, "revenue-" + month: {"12 500,50"}}), `value="100"`, `value="12500.50"`)
	p.sees(p.send("/connect/auditor", url.Values{"address": {"http://192.168.0.1:8080"}, "token": {"x"}}), "not an address on this computer")
	p.sees(p.send("/connect/auditor", url.Values{"address": {"http://127.0.0.1:1"}, "token": {"secret-key"}}), "SEO Auditor does not answer")
	if page := p.open("/connect"); strings.Contains(page, "secret-key") {
		t.Error("the access key is on the page")
	}
	if saved := home.Settings(); saved.AuditorToken != "secret-key" || !saved.KeepClicks {
		t.Errorf("%+v", saved)
	}
	server.Decline = true
	p.sees(p.open("/connect/google"), "nothing has changed")
	server.Forget()
	p.send("/sites/1/load", url.Values{"here": {"/sites/1"}})
	p.sees(p.open("/sites/1"), "Sign in again")
	p.sees(p.open("/connect"), "Google no longer accepts the sign-in")
	p.sees(p.send("/sites/1/delete", nil), "Tick the box")
	p.send("/sites/1/delete", url.Values{"sure": {"1"}})
	if sites, err := s.Sites(t.Context()); err != nil || len(sites) != 0 {
		t.Errorf("%d sites, %v", len(sites), err)
	}
}

func TestUnavailablePropertyKeepsSavedDays(t *testing.T) {
	s, ctx := storetest.Open(t), t.Context()
	site := store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60, Analytics: "properties/1"}
	id, err := s.AddSite(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	site.ID = id
	if err := s.SaveLandingDays(ctx, site, day, day, []store.LandingTotal{{Day: day, Orders: 1, Cents: 1234}}, nil); err != nil {
		t.Fatal(err)
	}
	account, err := google.Open(filepath.Join(t.TempDir(), "google.json"), fake.Start(t.Cleanup).Endpoints())
	if err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Google: account}))
	save := func(property string) string {
		return p.send("/sites/1/settings", url.Values{"currency": {"USD"}, "zone": {"UTC"}, "analytics": {property}})
	}
	check := func(want string, cents int64) {
		t.Helper()
		saved, err := s.Site(ctx, id)
		if err != nil || saved.Analytics != want {
			t.Errorf("property %q, want %q, %v", saved.Analytics, want, err)
		}
		sums, err := s.Sums(ctx, id, store.Period{From: day, To: day})
		if err != nil || sums.Cents != cents {
			t.Errorf("revenue %d, want %d, %v", sums.Cents, cents, err)
		}
	}
	p.sees(save("properties/99"), `role="alert"`)
	check("properties/1", 1234)
	p.sees(save(""), "Saved")
	check("", 0)
}

func TestShopFigures(t *testing.T) {
	s := storetest.Open(t)
	id, err := s.AddSite(t.Context(), store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60})
	if err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	save := func(orders, revenue string) string {
		t.Helper()
		return p.send("/sites/1/shop", url.Values{"orders-2026-11": {orders}, "revenue-2026-11": {revenue}})
	}
	check := func(cents int64) {
		t.Helper()
		months, err := s.ShopMonths(t.Context(), id)
		if err != nil || len(months) != 1 || months[0].Orders != 2 || months[0].Cents != cents {
			t.Errorf("want two orders and %d cents, got %+v, %v", cents, months, err)
		}
	}
	save("2", "1,15")
	check(115)
	save("2", "−$0.29")
	check(-29)
	for _, invalid := range [][2]string{{"1.5", "10"}, {"", "oops"}, {"2", "1-2"}, {"2", "1.2.3"}} {
		p.sees(save(invalid[0], invalid[1]), `role="alert"`)
		check(-29)
	}
	save("", "")
	if months, err := s.ShopMonths(t.Context(), id); err != nil || len(months) != 0 {
		t.Errorf("empty fields should clear the month: %+v, %v", months, err)
	}
}

func TestPaymentPreviewAndRegisterKeepCents(t *testing.T) {
	var preview previewPage
	var register checkPage
	for _, tc := range []struct {
		cents  int64
		en, uk string
	}{
		{120000, "$1,200", "1200" + nbsp + "$"},
		{120034, "$1,200.34", "1200,34" + nbsp + "$"},
		{-1, "−$0.01", "−0,01" + nbsp + "$"},
		{9007199254740993, "$90,071,992,547,409.93", "90" + nbsp + "071" + nbsp + "992" + nbsp + "547" + nbsp + "409,93" + nbsp + "$"},
	} {
		for lang, want := range []string{tc.en, tc.uk} {
			preview.Lang, register.Lang = lang, lang
			if a, b := preview.In("USD", tc.cents), register.In("USD", tc.cents); a != want || b != want {
				t.Errorf("%d cents: preview %q, register %q, want %q", tc.cents, a, b, want)
			}
		}
	}
}

func TestPaymentCutoffUsesSiteDay(t *testing.T) {
	s := storetest.Open(t)
	site := store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "America/New_York", Money: store.MoneyCRM, WindowDays: 60}
	id, err := s.AddSite(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	site.ID = id
	app := &server{Config: Config{Store: s}, now: func() time.Time {
		return time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	}}
	r := httptest.NewRequest(http.MethodPost, "/sites/1/until?until=2026-12-01", nil)
	if err := app.saveUntil(httptest.NewRecorder(), r, view{Site: site}); err != nil {
		t.Fatal(err)
	}
	saved, err := s.Site(t.Context(), id)
	if err != nil || saved.PaymentsUntil == nil || saved.PaymentsUntil.Format(time.DateOnly) != "2026-11-30" {
		t.Errorf("payments marked complete beyond the site's day: %v, %v", saved.PaymentsUntil, err)
	}
}

func TestStalePaymentPreview(t *testing.T) {
	s := storetest.Open(t)
	site := store.Site{Name: "shop.example", Origin: "https://shop.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyCRM, WindowDays: 60}
	id, err := s.AddSite(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	site.ID = id
	p := visit(t, New(Config{Store: s, Demo: true}))
	preview := func(rows string) string {
		t.Helper()
		page := p.upload("/sites/1/files", "files", map[string]string{"payments.csv": "event_key,deal_key,kind,posted_at,amount_minor,currency\n" + rows})
		token := regexp.MustCompile(`name="token" value="(\w+)"`).FindStringSubmatch(page)
		if token == nil {
			t.Fatal("nothing to save")
		}
		return token[1]
	}
	save := func(token string) string {
		return p.send("/sites/1/files/save", url.Values{"token": {token}, "overwrite": {"1"}})
	}
	p.sees(save(preview("E1,D9,payment,2026-09-12,10000,USD\n")), "The files are saved")
	stale := preview("E1,D9,payment,2026-09-12,11000,USD\nE2,D9,payment,2026-09-13,500,USD\n")
	p.sees(save(preview("E1,D9,payment,2026-09-12,12001,USD\n")), "The files are saved")
	p.sees(save(stale), "Choose the files again")
	p.sees(p.open("/sites/1/check"), "$120.01")
	local := preview("E3,D9,payment,2026-10-01T00:30,900,USD\n")
	site.TimeZone = "Europe/Warsaw"
	if err := s.SaveSite(t.Context(), site); err != nil {
		t.Fatal(err)
	}
	p.sees(save(local), "Choose the files again")
	rows, err := s.Register(t.Context(), site)
	if err != nil || len(rows) != 1 || rows[0].Events != 1 || rows[0].Net() != 12001 {
		t.Errorf("a stale preview changed the register: %+v, %v", rows, err)
	}
	// A new preview can keep the disputed amount and save a separate refund.
	fresh := preview("E1,D9,payment,2026-09-12T00:00:00Z,11000,USD\nE4,D9,refund,2026-09-13,2,USD\n")
	p.sees(p.send("/sites/1/files/save", url.Values{"token": {fresh}}), "The files are saved")
	p.sees(p.open("/sites/1/check"), "$119.99")
}

func TestCRMFiles(t *testing.T) {
	s := storetest.Open(t)
	if _, err := s.AddSite(t.Context(), store.Site{Name: "demo.example", Origin: "https://demo.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60}); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	p.sees(p.send("/sites/1/settings", url.Values{"money": {"crm"}, "window": {"30"}, "currency": {"usd"}, "zone": {"Europe/Warsaw"}}), "Saved", "Leads and deals")
	p.sees(p.send("/sites/1/settings", url.Values{"money": {"crm"}, "window": {"30"}, "currency": {"USD"}, "zone": {"Mars/Base"}}), "no such time zone")
	control := map[string]string{
		"leads.csv":    "lead_key,created_at,source,medium,landing_url,form_path,qualified_at,updated_at,phone\nL42,2026-09-01T10:00:00Z,google,organic,https://demo.example/erp/,/contact/,2026-09-03T12:00:00Z,2026-09-03T12:00:00Z,+1\n",
		"deals.csv":    "deal_key,lead_key,status,won_at,amount_minor,currency,updated_at\nD9,L42,won,2026-09-10T09:00:00Z,150000,USD,2026-09-10T09:00:00Z\n",
		"payments.csv": "event_key,deal_key,kind,posted_at,amount_minor,currency\nE1,D9,payment,2026-09-12T12:00:00Z,60000,USD\nE2,D9,payment,2026-09-21T12:00:00Z,90000,USD\nE3,D9,refund,2026-09-25T12:00:00Z,10000,USD\nE4,D9,payment,2026-09-26T12:00:00Z,1.5,USD\n",
		"photo.csv":    "\xff\xd8",
	}
	preview := p.upload("/sites/1/files", "files", control)
	p.sees(preview, "$1,400", "From Google, page known", "Columns that are not kept: phone", "not a whole number of cents", "not in UTF-8")
	if register, err := s.Register(t.Context(), store.Site{ID: 1, TimeZone: "UTC"}); err != nil || len(register) != 0 {
		t.Errorf("the preview saved something: %+v, %v", register, err)
	}
	token := regexp.MustCompile(`name="token" value="(\w+)"`).FindStringSubmatch(preview)
	if token == nil {
		t.Fatal("nothing to save")
	}
	p.sees(p.send("/sites/1/files/save", url.Values{"token": {token[1]}}), "The files are saved")
	p.sees(p.send("/sites/1/files/save", url.Values{"token": {token[1]}}), "Choose the files again")
	p.sees(p.open("/sites/1/check"), "$1,400", "September 2026")
	p.sees(p.send("/sites/1/until", url.Values{"until": {"2026-10-25"}}), "can be compared from")
	p.sees(p.upload("/sites/1/files", "files", map[string]string{"payments.csv": "event_key,deal_key,kind,posted_at,amount_minor,currency\nE1,D9,payment,2026-09-12T12:00:00Z,70000,USD\n"}), "$600 → $700", "Take the new amounts")
	p.sees(p.upload("/sites/1/files", "files", map[string]string{"payments.csv": "event_key,deal_key,kind,posted_at,amount_minor,currency\nE1,D10,payment,2026-09-13T12:00:00Z,60001,EUR\n"}),
		"$600 → €600.01", "D9 → D10", "2026-09-12T12:00:00Z → 2026-09-13T12:00:00Z")
}

// Every reason has a text, and a long list opens on demand.
func TestDropsOnTheScreen(t *testing.T) {
	position, lower := 3.2, 7.9
	n := numbers{view: view{Lang: english, Site: store.Site{ID: 1, Currency: "USD"}}, Report: &report.Report{Value: value.Result{ByMoney: true}, SiteDrop: &value.ClickDrop{Now: 12000, Expected: 20000, Swing: 0.08}}}
	for i, why := range []report.Why{report.Gone, report.Lower, report.Rarer, report.Ignored, report.Gone, report.Gone, report.Gone} {
		n.Drops = append(n.Drops, &report.ClickDrop{ClickDrop: value.ClickDrop{Now: 48, Expected: 100}, Page: &report.Page{PageTotal: store.PageTotal{ID: int32(i + 1)}}, Why: why,
			Usual: store.ClickPeriod{Position: &position}, Now: store.ClickPeriod{Position: &lower}})
	}
	if first, rest := n.DropRows(false), n.DropRows(true); len(first.Rows) != 5 || len(rest.Rows) != 2 {
		t.Errorf("%d and %d rows", len(first.Rows), len(rest.Rows))
	}
	for _, d := range n.Drops {
		if text := n.Look(d).Text; text == "" || strings.Contains(text, "?why") {
			t.Errorf("%s: %q", d.Why, text)
		}
	}
	if text := n.Look(n.Drops[1]).Text; !strings.Contains(text, "from 3.2 to 7.9") {
		t.Error(text)
	}
	if got := n.Change(n.Drops[0]); got != "−52%" {
		t.Error(got)
	}
	if text := n.WholeSite(n.SiteDrop); !strings.Contains(strings.ReplaceAll(text, nbsp, " "), "12,000 clicks instead of about 20,000. Such a period usually differs by about 8%") {
		t.Error(text)
	}
	n.Drops = n.Drops[:5]
	if n.DropRows(true) != nil {
		t.Error("nothing to open")
	}
}
