package auditor

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
)

const (
	audit = "49411fbf-7ec1-4011-9bd9-10f18f5948e1"
	key   = "test-key"
)

// The answers have the shape of SEO Auditor 1.1.0.
const (
	sitesJSON = `{"audits":3,"sites":[
		{"key":"site:other.example","label":"other.example","mode":"site","latest":{"id":"00000000-0000-4000-8000-000000000000","at":"2026-12-28T12:43:26+02:00","status":"completed","score":50,"pages":1}},
		{"key":"site:www.demo.example","label":"www.demo.example","mode":"site","latest":{"id":"` + audit + `","at":"2026-12-27T12:43:26.348107+02:00","status":"completed","score":94.57,"pages":104,"problems":10}},
		{"key":"run:1","label":"demo.example","mode":"list","latest":{"id":"00000000-0000-4000-8000-000000000001","at":"2026-12-28T12:43:26+02:00","status":"completed","score":null,"pages":3}},
		{"key":"site:new.example","label":"new.example","mode":"site","latest":null}]}`
	overviewJSON = `{"run":{"id":"` + audit + `","started_at":"2026-12-27T12:43:26.348107+02:00"},"weights":{"critical":15},"overview":{"site_key":"site:www.demo.example","origin":"https://www.demo.example","score":94.57,"base":102,"checked":104,
		"sections":[{"name":"/shoes/","pages":[[1,"/",200,1],[37,"/shoes/p1/",200,0],[41,"/shoes/p5/",404,0]]},{"name":"/list/","pages":[[50,"/list/?page=2",200,1]]}],
		"issues":[
		{"id":"traffic_loss","key":"traffic_loss","priority":"critical","title":"T","act":"A","why":"W","fix":"F","count":3,"pages":2,"share":0.5,"points":7.5,"targets":[37,41],"site":true},
		{"id":"noindex","key":"noindex","priority":"high","title":"T","act":"A","why":"W","fix":"F","count":1,"pages":1,"share":0.01,"points":0.5,"targets":[37]},
		{"id":"traffic_loss-medium","key":"traffic_loss","priority":"medium","title":"T","act":"A","why":"W","fix":"F","count":1,"pages":0,"share":0.1,"points":0.5,"site":true},
		{"id":"broken_links","key":"broken_links","priority":"high","title":"T","act":"A","why":"W","fix":"F","count":1,"pages":1,"share":0.02,"points":0.2,"targets":[1]},
		{"id":"security_headers","key":"security_headers","priority":"low","title":"T","act":"A","why":"W","fix":"F","count":4,"pages":1,"share":0.8,"points":1.6,"targets":[1],"site":true},
		{"id":"robots_blocked-low","key":"robots_blocked","priority":"low","title":"T","act":"A","why":"W","fix":"F","count":1,"pages":0,"share":0,"points":0,"review":true}]}}`
	issuesCSV = "\ufeffПріоритет,Проблема,URL,HTTP,Деталі,Рекомендація,Код проблеми,Target ID\n" +
		"Критичний,T,https://www.demo.example/shoes/p1/,200,\"Кліків: 900\nnoindex\",F,traffic_loss,37\n" +
		"Критичний,T,https://www.demo.example/shoes/p5/,404,HTTP 404,F,traffic_loss,41\n" +
		"Критичний,T,https://www.demo.example/outlet/,,robots.txt,F,traffic_loss,5\n" +
		"Високий,T,https://www.demo.example/shoes/p1/,200,meta robots,F,noindex,37\n" +
		"Середній,T,https://www.demo.example/shoes/p2/,301,redirect,F,traffic_loss,38\n" +
		"Високий,T,https://www.demo.example/shoes/p5/,404,1 page,F,broken_links,41\n" +
		"Низький,T,https://www.demo.example/outlet/,,robots.txt,F,robots_blocked,5\n"
)

type fakeAuditor struct {
	*httptest.Server
	csv  string
	busy int
	sent [][]string
	// values is the last body, and old means a version that does not know them.
	values string
	old    bool
}

func start(t *testing.T) *fakeAuditor {
	f := &fakeAuditor{csv: issuesCSV}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sites", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, sitesJSON) })
	mux.HandleFunc("GET /api/audits/"+audit+"/overview", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, overviewJSON) })
	mux.HandleFunc("GET /api/audits/"+audit+"/export/issues-csv", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, f.csv) })
	mux.HandleFunc("POST /api/audits/"+audit+"/coverage/gsc", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ ID, CSV string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-SEO-Auditor-Request") != "1" || len(body.ID) != 36 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		f.sent, _ = csv.NewReader(strings.NewReader(body.CSV)).ReadAll()
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"id":%q,"rows":%d,"skipped":0,"reused":false}`, body.ID, len(f.sent)-1)
	})
	mux.HandleFunc("POST /api/audits/"+audit+"/values", func(w http.ResponseWriter, r *http.Request) {
		if f.old {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		f.values = string(raw)
		_, _ = io.WriteString(w, `{"pages":1,"skipped":0}`)
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.busy > 0 {
			f.busy--
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func client(t *testing.T, address, token string) *Client {
	t.Helper()
	c, err := New(address, token)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReadsAnAudit(t *testing.T) {
	f := start(t)
	c := client(t, f.URL, key)
	sites, err := c.Sites(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	site, found := Latest(sites, "demo.example")
	if !found || site.Latest.ID != audit {
		t.Fatalf("%+v", site)
	}
	if _, found := Latest(sites, "new.example"); found {
		t.Error("a site without an audit was found")
	}
	got, issues, err := c.Read(t.Context(), audit)
	if err != nil || got.Pages != 104 || *got.Score != 94.57 || len(issues) != 6 {
		t.Fatalf("%+v, %d issues, %v", got, len(issues), err)
	}
	addresses := func(code string) string {
		var all []string
		for _, issue := range issues {
			if issue.Code == code {
				for _, a := range issue.Addresses {
					all = append(all, a.URL)
				}
			}
		}
		return strings.Join(all, " ")
	}
	for code, want := range map[string]string{
		"traffic_loss":        "/shoes/p1/ /shoes/p5/ /outlet/", // the last one is only in the export
		"traffic_loss-medium": "/shoes/p2/",
		"noindex":             "/shoes/p1/",
		"broken_links":        "/", // the page with the link, and not the page that is gone
		"robots_blocked-low":  "/outlet/",
	} {
		if got := addresses(code); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
	if noindex := issues[1]; noindex.Weight != 50 || noindex.WholeSite || noindex.Addresses[0].Key != "demo.example/shoes/p1" || noindex.Addresses[0].Details != "meta robots" {
		t.Errorf("%+v", noindex)
	}
	if issues[0].WholeSite || !issues[4].WholeSite || !issues[5].Review || issues[5].Weight != 2 {
		t.Errorf("%+v %+v %+v", issues[0], issues[4], issues[5])
	}
}

// SEO Auditor 1.5.0 adds the type of a page to its address and counts such pages
// as ten. The weight of a problem stays what it is.
func TestReadsPageTypes(t *testing.T) {
	var answer overview
	err := json.Unmarshal([]byte(`{"overview":{"origin":"https://www.demo.example","sections":[{"name":"/","pages":[[1,"/",200,1,"home"],[2,"/shoes/",200,1,"category"],[3,"/shoes/p1/",200,1]]}],
		"issues":[{"id":"canonical_wrong","key":"canonical_wrong","priority":"high","title":"T","count":1,"pages":1,"share":0.47619,"points":14.2857,"targets":[2],"kinds":{"category":1},"hidden":true}]}}`), &answer)
	if err != nil {
		t.Fatal(err)
	}
	o := answer.Overview
	if got := o.Sections[0].Pages; len(got) != 3 || got[1] != (page{2, "/shoes/"}) || got[2] != (page{3, "/shoes/p1/"}) {
		t.Errorf("%+v", got)
	}
	if weight := weightOf(o.Issues[0]); weight < 29.99 || weight > 30.01 || o.Issues[0].Targets[0] != 2 {
		t.Errorf("weight %f, %+v", weight, o.Issues[0])
	}
}

func TestSendsTheMostVisitedPages(t *testing.T) {
	f := start(t)
	f.busy = 1 // it asks to wait
	var list []Clicks
	for i := range SendPages + 10 {
		list = append(list, Clicks{URL: fmt.Sprintf("https://www.demo.example/p%d,a", i), Clicks: int64(i), Impressions: 1})
	}
	n, err := client(t, f.URL, key).Send(t.Context(), audit, list)
	if err != nil || n != SendPages || len(f.sent) != SendPages+1 || f.sent[0][0] != "Page" || f.sent[1][1] != "5009" || f.sent[1][0] != "https://www.demo.example/p5009,a" {
		t.Errorf("%d, %v, %v", n, err, f.sent[:min(2, len(f.sent))])
	}
}

func TestSendsTheValueOfPages(t *testing.T) {
	f := start(t)
	c := client(t, f.URL, key)
	v := Values{Currency: "USD", Total: 1000.5, Pages: []PageValue{{URL: "https://www.demo.example/shoes/p1/", Value: 519.25}}}
	if err := c.SendValues(t.Context(), audit, v); err != nil || f.values != `{"basis":"money","currency":"USD","pages":[{"url":"https://www.demo.example/shoes/p1/","value":519.25}],"total":1000.5}` {
		t.Errorf("%v, %s", err, f.values)
	}
	v.Currency = ""
	if err := c.SendValues(t.Context(), audit, v); err != nil || !strings.Contains(f.values, `"basis":"clicks"`) {
		t.Errorf("%v, %s", err, f.values)
	}
	f.old = true
	if err := c.SendValues(t.Context(), audit, v); !errors.Is(err, ErrOld) {
		t.Errorf("%v", err)
	}
}

func TestTroubles(t *testing.T) {
	f := start(t)
	if _, err := client(t, f.URL, "other").Sites(t.Context()); !errors.Is(err, ErrToken) {
		t.Errorf("%v", err)
	}
	f.csv = "Priority,Issue\n"
	if _, _, err := client(t, f.URL, key).Read(t.Context(), audit); !errors.Is(err, ErrAnswer) {
		t.Errorf("%v", err)
	}
	if _, _, err := client(t, f.URL, key).Read(t.Context(), "../../secret"); !errors.Is(err, ErrAnswer) {
		t.Errorf("%v", err)
	}
	f.Close()
	if _, err := client(t, f.URL, key).Sites(t.Context()); !errors.Is(err, ErrOff) {
		t.Errorf("%v", err)
	}
	for _, address := range []string{"http://192.168.0.5:8081", "https://demo.example", "http://localhost.evil.example:80", "http://127.0.0.1:8081/path", "file:///etc/passwd"} {
		if _, err := New(address, key); err == nil {
			t.Errorf("the key would go to %s", address)
		}
	}
	for _, address := range []string{"127.0.0.1:8081", "http://localhost:8081/", " http://[::1]:8081"} {
		if _, err := New(address, key); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEO_AUDITOR_HOME", dir)
	if _, _, found := Installed(); found {
		t.Error("found without settings")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"access_token":"abc","fingerprint_key":"secret","web_port":51234}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if address, token, found := Installed(); !found || address != "http://127.0.0.1:51234" || token != "abc" {
		t.Errorf("%s %s %v", address, token, found)
	}
}

func TestLoadsAnAuditOnce(t *testing.T) {
	s, f := storetest.Open(t), start(t)
	c := client(t, f.URL, key)
	site := store.Site{Name: "demo.example", Origin: "https://www.demo.example", Currency: "USD", TimeZone: "UTC", Money: store.MoneyGA4, WindowDays: 60}
	id, err := s.AddSite(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	site.ID = id
	index, err := s.Index(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	outlet, _ := pages.Parse("https://demo.example/outlet")
	if err := index.Add(t.Context(), []pages.Address{outlet}); err != nil {
		t.Fatal(err)
	}
	clicks := []Clicks{{URL: "https://www.demo.example/outlet/", Clicks: 5, Impressions: 10}}
	for i, want := range []bool{true, false} {
		if loaded, err := Load(t.Context(), s, c, site, clicks, false); err != nil || loaded != want {
			t.Fatalf("time %d: %v, %v", i+1, loaded, err)
		}
	}
	if loaded, err := Load(t.Context(), s, c, site, clicks, true); err != nil || !loaded {
		t.Errorf("%v, %v", loaded, err)
	}
	saved, issues, err := s.Audit(t.Context(), id)
	if err != nil || saved == nil || saved.ClicksSent != 1 || !saved.Audited.Equal(time.Date(2026, 12, 27, 10, 43, 26, 348107000, time.UTC)) || len(issues) != 6 {
		t.Fatalf("%+v, %d issues, %v", saved, len(issues), err)
	}
	if affected := issues[0].Affected; len(affected) != 1 || affected[0] != index.ID(outlet.Key) {
		t.Errorf("%v", affected)
	}
	site.Origin = "https://unknown.example"
	if _, err := Load(t.Context(), s, c, site, nil, false); !errors.Is(err, ErrNoAudit) {
		t.Errorf("%v", err)
	}
}
