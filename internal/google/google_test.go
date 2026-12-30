package google_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google/fake"
)

func signIn(t *testing.T, server *fake.Google) (*google.Account, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "google.json")
	account, err := google.Open(file, server.Endpoints())
	if err != nil {
		t.Fatal(err)
	}
	google.NoPauses(account)
	if err := account.SetClient([]byte(fake.ClientFile)); err != nil {
		t.Fatal(err)
	}
	if err := account.Finish(t.Context(), consent(t, account)); err != nil {
		t.Fatal(err)
	}
	return account, file
}

// consent goes through the sign-in page as a browser does, up to the way back.
func consent(t *testing.T, account *google.Account) url.Values {
	t.Helper()
	address, err := account.Begin("http://127.0.0.1:8090")
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := browser.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	back, err := res.Location()
	if err != nil {
		t.Fatalf("status %d: %v", res.StatusCode, err)
	}
	if back.Host != "127.0.0.1:8090" {
		t.Fatalf("Google sends to %s", back.Host)
	}
	return back.Query()
}

func day(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func TestSignIn(t *testing.T) {
	server := fake.Start(t.Cleanup)
	account, file := signIn(t, server)
	if s := account.State(); !s.Connected || !s.Search || !s.Analytics || s.Lost || s.Project != "my-project" {
		t.Errorf("%+v", s)
	}
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the token: %v, %v", info.Mode(), err)
	}
	// The next start of the program needs no sign-in.
	again, err := google.Open(file, server.Endpoints())
	if err != nil || !again.State().Connected {
		t.Errorf("%+v, %v", again.State(), err)
	}
	if err := account.Disconnect(t.Context()); err != nil || account.State().Connected || !account.State().HasClient || !server.Revoked {
		t.Errorf("%+v, %v", account.State(), err)
	}
}

func TestSomebodyElsesSignInIsRefused(t *testing.T) {
	server := fake.Start(t.Cleanup)
	account, _ := signIn(t, server)
	answer := consent(t, account)
	stolen := url.Values{"code": answer["code"], "state": {"guess"}}
	if err := account.Finish(t.Context(), stolen); !errors.Is(err, google.ErrStranger) {
		t.Errorf("%v", err)
	}
	if err := account.Finish(t.Context(), answer); err != nil {
		t.Errorf("%v", err)
	}
	if err := account.Finish(t.Context(), answer); !errors.Is(err, google.ErrStranger) {
		t.Errorf("the same answer worked twice: %v", err)
	}
	server.Decline = true
	if err := account.Finish(t.Context(), consent(t, account)); !errors.Is(err, google.ErrDeclined) {
		t.Errorf("%v", err)
	}
	if !account.State().Connected {
		t.Error("pressing Cancel signed the person out")
	}
}

func TestClientFile(t *testing.T) {
	account, err := google.Open(filepath.Join(t.TempDir(), "google.json"), google.Public)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]error{
		`{"web":{"client_id":"1.apps.googleusercontent.com"}}`: google.ErrWebClient,
		`{"type":"service_account"}`:                           google.ErrNoClient,
		`not json`:                                             google.ErrNoClient,
		`{"installed":{"client_id":"evil.example"}}`:           google.ErrNoClient,
	} {
		if err := account.SetClient([]byte(text)); !errors.Is(err, want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, err := account.Begin("http://127.0.0.1:1"); !errors.Is(err, google.ErrNoClient) {
		t.Errorf("%v", err)
	}
	if err := account.SetClient([]byte("\ufeff" + fake.ClientFile)); err != nil {
		t.Error(err)
	}
	address, err := account.Begin("http://127.0.0.1:8090")
	if err != nil || !strings.HasPrefix(address, google.Public.Auth+"?") || strings.Contains(address, "test-secret") {
		t.Errorf("%s, %v", address, err)
	}
}

func TestTokenIsRenewed(t *testing.T) {
	server := fake.Start(t.Cleanup)
	server.Properties["sc-domain:demo.example"] = "siteOwner"
	account, file := signIn(t, server)
	for range 3 {
		server.Expire()
		if sites, err := account.SearchProperties(t.Context()); err != nil || len(sites) != 1 {
			t.Fatalf("%v, %v", sites, err)
		}
	}
	server.Forget()
	_, err := account.SearchProperties(t.Context())
	if google.KindOf(err) != google.Access || !account.State().Lost || account.State().Connected {
		t.Errorf("%v, %+v", err, account.State())
	}
	if again, err := google.Open(file, server.Endpoints()); err != nil || !again.State().Lost {
		t.Errorf("%+v, %v", again.State(), err)
	}
}

func TestSearchConsole(t *testing.T) {
	server := fake.Start(t.Cleanup)
	server.Properties = map[string]string{"https://www.demo.example/": "siteFullUser", "sc-domain:demo.example": "siteOwner", "https://stranger.example/": "siteUnverifiedUser", "https://new-spelling.example/": "SITE_UNVERIFIED_USER", "sc-creator-profile:12345": "siteOwner"}
	for i := range 25001 { // more than one answer can hold
		server.Search = append(server.Search, fake.Search{Day: "2026-11-01", URL: "https://demo.example/p" + strings.Repeat("0", i%7) + "/" + time.Duration(i).String(), Clicks: 1, Impressions: 10, Position: 2})
	}
	server.Search = append(server.Search, fake.Search{Day: "2026-11-02", URL: "https://demo.example/", Clicks: 40, Impressions: 100, Position: 1.5, Brand: 30})
	account, _ := signIn(t, server)
	sites, err := account.SearchProperties(t.Context())
	if err != nil || len(sites) != 2 || sites[0].URL != "sc-domain:demo.example" || sites[1].Host != "demo.example" {
		t.Fatalf("%+v, %v", sites, err)
	}
	rows, err := account.SearchPages(t.Context(), "sc-domain:demo.example", day("2026-11-01"))
	if err != nil || len(rows) != 25001 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	days, err := account.SearchDays(t.Context(), "sc-domain:demo.example", day("2026-10-01"), day("2026-11-30"))
	if err != nil || len(days) != 2 {
		t.Fatalf("%+v, %v", days, err)
	}
	if split, err := account.SplitsBrand(t.Context(), "sc-domain:demo.example", day("2026-10-01"), day("2026-11-30")); err != nil || split {
		t.Errorf("a small site has no brand split: %v, %v", split, err)
	}
	server.BrandSplit = true
	if split, err := account.SplitsBrand(t.Context(), "sc-domain:demo.example", day("2025-10-01"), day("2026-11-30")); err != nil || !split {
		t.Errorf("%v, %v", split, err)
	}
	if split, err := account.SplitsBrand(t.Context(), "sc-domain:demo.example", day("2025-10-01"), day("2025-11-30")); err != nil || split {
		t.Errorf("Google split nothing before February 2026: %v, %v", split, err)
	}
	brand, err := account.BrandClicks(t.Context(), "sc-domain:demo.example", day("2026-11-02"))
	if err != nil || brand["https://demo.example/"] != 30 {
		t.Errorf("%v, %v", brand, err)
	}
	if _, err := account.SearchPages(t.Context(), "https://other.example/", day("2026-11-01")); google.KindOf(err) != google.Access {
		t.Errorf("%v", err)
	}
}

func TestAnalytics(t *testing.T) {
	server := fake.Start(t.Cleanup)
	server.Analytics = map[string]string{"properties/1": "Shop", "properties/2": "Blog", "properties/3": "Other"}
	server.Currency, server.TimeZone = "PLN", "Europe/Warsaw"
	server.Visits = []fake.Visit{
		{Day: "2026-11-01", Host: "www.demo.example", Landing: "/shoes/?utm_source=x", Channel: "google / organic", Sessions: 9, Orders: 2, Revenue: 149.95},
		{Day: "2026-11-01", Host: "www.demo.example", Landing: "/shoes/", Channel: "google / organic", Sessions: 1, Orders: 1, Revenue: 0.1},
		{Day: "2026-11-01", Host: "www.demo.example", Landing: "/shoes/", Channel: "google / cpc", Sessions: 5, Orders: 1, Revenue: 1000},
		{Day: "2026-11-01", Host: "demo.other", Landing: "/shoes/", Channel: "google / organic", Sessions: 50, Orders: 5, Revenue: 5000},
	}
	for i := range 2500 {
		server.Visits = append(server.Visits, fake.Visit{Day: "2026-11-02", Host: "demo.example", Landing: "/p" + time.Duration(i).String(), Channel: "google / organic", Sessions: 1})
	}
	server.Metadata = map[string]any{"dataTruncationReasons": []any{map[string]string{"dataTruncationType": "DATA_TRUNCATION_TYPE_PROPERTY"}}, "subjectToThresholding": true, "samplingMetadatas": []any{map[string]string{"samplesReadCount": "1"}},
		"schemaRestrictionResponse": map[string]any{"activeMetricRestrictions": []any{map[string]any{"metricName": "purchaseRevenue", "restrictedMetricTypes": []string{"REVENUE_DATA"}}}}}
	account, _ := signIn(t, server)
	list, err := account.AnalyticsProperties(t.Context())
	if err != nil || len(list) != 3 || list[0].Account != "My account" {
		t.Fatalf("%+v, %v", list, err)
	}
	details, err := account.AnalyticsDetails(t.Context(), "properties/1")
	if err != nil || details.Currency != "PLN" || details.TimeZone != "Europe/Warsaw" {
		t.Errorf("%+v, %v", details, err)
	}
	from, to := day("2026-11-01"), day("2026-11-30")
	l := google.Landing{Property: "properties/1", Currency: "PLN", Site: "demo.example"}
	rows, notes, err := account.LandingDays(t.Context(), l, from, to)
	if err != nil || len(rows) != 2501 || strings.Join(notes, " ") != "hidden restricted sampled truncated" {
		t.Fatalf("%d rows, %v, %v", len(rows), notes, err)
	}
	if first := rows[0]; first.Path != "/shoes" || first.Sessions != 10 || first.Orders != 3 || first.Cents != 15005 || !first.Day.Equal(from) {
		t.Errorf("%+v", first)
	}
	l.Query = true
	if rows, _, err := account.LandingDays(t.Context(), l, from, from); err != nil || len(rows) != 2 || rows[1].Path != "/shoes/?utm_source=x" {
		t.Errorf("%+v, %v", rows, err)
	}
	all, err := account.DayTotals(t.Context(), l, false, from, from)
	if err != nil || len(all) != 1 || all[0].Cents != 115005 {
		t.Errorf("%+v, %v", all, err)
	}
	hosts, err := account.Hosts(t.Context(), "properties/1", from, to)
	if err != nil || len(hosts) != 3 {
		t.Errorf("%+v, %v", hosts, err)
	}
	if _, _, err := account.LandingDays(t.Context(), google.Landing{Property: "properties/9"}, from, to); google.KindOf(err) != google.Access {
		t.Errorf("%v", err)
	}
	if _, err := account.AnalyticsDetails(t.Context(), "properties/1/../../secret"); err == nil {
		t.Error("a strange property name was sent to Google")
	}
}

func TestIncompleteAnalyticsReport(t *testing.T) {
	server := fake.Start(t.Cleanup)
	account, _ := signIn(t, server)
	server.Refuse = func(_ *http.Request, body string) (int, string) {
		if strings.Contains(body, `"offset":"0"`) {
			return 200, `{"rowCount":2,"rows":[{"dimensionValues":[{"value":"demo.example"}],"metricValues":[{"value":"12"}]}]}`
		}
		return 200, `{}`
	}
	rows, err := account.Hosts(t.Context(), "properties/1", day("2026-11-01"), day("2026-11-30"))
	if google.KindOf(err) != google.Answer || len(rows) != 0 {
		t.Errorf("an incomplete report was accepted: %v, %v", rows, err)
	}
}

func TestTroubles(t *testing.T) {
	server := fake.Start(t.Cleanup)
	server.Properties["sc-domain:demo.example"] = "siteOwner"
	account, _ := signIn(t, server)
	asked := 0
	fail := func(times, status int, body string) {
		asked = 0
		server.Refuse = func(*http.Request, string) (int, string) {
			if asked++; asked <= times {
				return status, body
			}
			return 0, ""
		}
	}
	for name, c := range map[string]struct {
		times, status int
		body          string
		kind          string
		asked         int
	}{
		"a short trouble passes":     {2, 503, "", "", 3},
		"a short limit passes":       {1, 429, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED"}}`, "", 2},
		"a long trouble does not":    {99, 500, "", google.Network, 5},
		"the limit of a day":         {99, 403, `{"error":{"code":403,"errors":[{"reason":"quotaExceeded"}],"message":"Quota exceeded"}}`, google.Quota, 5},
		"no permission":              {99, 403, `{"error":{"code":403,"errors":[{"reason":"forbidden"}]}}`, google.Access, 1},
		"the API is not turned on":   {99, 403, `{"error":{"code":403,"status":"PERMISSION_DENIED","details":[{"reason":"SERVICE_DISABLED"}]}}`, google.Disabled, 1},
		"the old way to say it":      {99, 403, `{"error":{"code":403,"errors":[{"reason":"accessNotConfigured"}]}}`, google.Disabled, 1},
		"an answer that is not JSON": {99, 200, `<html>`, google.Answer, 1},
	} {
		fail(c.times, c.status, c.body)
		if _, err := account.SearchProperties(t.Context()); google.KindOf(err) != c.kind || asked != c.asked {
			t.Errorf("%s: %v after %d questions", name, err, asked)
		}
	}
	// A token can expire just as the last retry is made.
	asked = 0
	server.Refuse = func(*http.Request, string) (int, string) {
		asked++
		switch {
		case asked == 5:
			return http.StatusUnauthorized, ""
		case asked > 6:
			return 0, ""
		default:
			return http.StatusServiceUnavailable, ""
		}
	}
	if _, err := account.SearchProperties(t.Context()); google.KindOf(err) != google.Access || asked != 5 {
		t.Errorf("the last attempt should stop retries: %v after %d requests", err, asked)
	}
	server.Close()
	if _, err := account.SearchProperties(t.Context()); google.KindOf(err) != google.Network {
		t.Errorf("%v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if _, err := account.SearchProperties(stopped); err == nil {
		t.Error("a stopped program goes on asking")
	}
}
