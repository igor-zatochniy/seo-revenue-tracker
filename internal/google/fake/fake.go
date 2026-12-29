// Package fake is a small Google for tests: sign-in, Search Console, and GA4
// with the numbers that a test gives it.
package fake

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
)

// ClientFile is the file that Google Cloud gives for a desktop app.
const ClientFile = `{"installed":{"client_id":"1-test.apps.googleusercontent.com","project_id":"my-project","client_secret":"test-secret","redirect_uris":["http://localhost"]}}`

// Search is one page of one day in Search Console.
type Search struct {
	Day         string
	URL         string
	Clicks      int
	Impressions int
	Position    float64
	Brand       int
}

// Visit is a number of sessions in GA4 that began on the same page.
type Visit struct {
	Day      string
	Host     string
	Landing  string // with parameters
	Channel  string // google / organic
	Sessions int
	Orders   int
	Revenue  float64
}

// Google is the server. Change its fields only between requests.
type Google struct {
	*httptest.Server

	mu         sync.Mutex
	Properties map[string]string // Search Console: address and permission
	Search     []Search
	BrandSplit bool
	Analytics  map[string]string // GA4: name and title
	Currency   string
	TimeZone   string
	Visits     []Visit
	Metadata   map[string]any
	Refuse     func(r *http.Request, body string) (status int, answer string) // 0 lets the request through
	Decline    bool                                                           // the person presses Cancel
	Scopes     []string
	Revoked    bool
	Asked      []string // every question to an API

	challenge, redirect string
	refresh             string
	access              map[string]time.Time
	serial              int
}

// Start runs the server until the test ends.
func Start(cleanup func(func())) *Google {
	g := &Google{Properties: map[string]string{}, Analytics: map[string]string{}, Currency: "USD", TimeZone: "Europe/Kyiv", access: map[string]time.Time{},
		Scopes: []string{google.ScopeSearch, google.ScopeAnalytics}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth", g.auth)
	mux.HandleFunc("POST /token", g.token)
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) { g.mu.Lock(); g.Revoked = true; g.mu.Unlock() })
	mux.HandleFunc("GET /search/sites", g.api(g.sites))
	mux.HandleFunc("POST /search/sites/{site}/searchAnalytics/query", g.api(g.search))
	mux.HandleFunc("GET /admin/accountSummaries", g.api(g.accounts))
	mux.HandleFunc("GET /admin/properties/{id}", g.api(g.property))
	mux.HandleFunc("POST /reports/properties/{call}", g.api(g.report))
	g.Server = httptest.NewServer(mux)
	cleanup(g.Close)
	return g
}

// Endpoints are the addresses of this server.
func (g *Google) Endpoints() google.Endpoints {
	return google.Endpoints{Auth: g.URL + "/auth", Token: g.URL + "/token", Revoke: g.URL + "/revoke", Search: g.URL + "/search", Reports: g.URL + "/reports", Admin: g.URL + "/admin"}
}

// Expire makes every access token old, as an hour does.
func (g *Google) Expire() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.access)
}

// Forget makes the refresh token useless, as the person or a week in testing does.
func (g *Google) Forget() {
	g.mu.Lock()
	defer g.mu.Unlock()
	clear(g.access)
	g.refresh = "forgotten"
}

func (g *Google) auth(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	q := r.URL.Query()
	if q.Get("client_id") != "1-test.apps.googleusercontent.com" || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	g.challenge, g.redirect = q.Get("code_challenge"), q.Get("redirect_uri")
	back := url.Values{"state": {q.Get("state")}, "code": {"the-code"}, "scope": {strings.Join(g.Scopes, " ")}}
	if g.Decline {
		back = url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}
	}
	http.Redirect(w, r, g.redirect+"/?"+back.Encode(), http.StatusFound)
}

func (g *Google) token(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fail := func(reason string) {
		w.WriteHeader(http.StatusBadRequest)
		answer(w, map[string]any{"error": reason, "error_description": "Token has been expired or revoked."})
	}
	if r.PostFormValue("client_secret") != "test-secret" {
		fail("invalid_client")
		return
	}
	out := map[string]any{"expires_in": 3599, "token_type": "Bearer", "scope": strings.Join(g.Scopes, " ")}
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if r.PostFormValue("code") != "the-code" || r.PostFormValue("redirect_uri") != g.redirect || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			fail("invalid_grant")
			return
		}
		g.refresh = "refresh-" + strconv.Itoa(g.serial)
		out["refresh_token"] = g.refresh
	case "refresh_token":
		if r.PostFormValue("refresh_token") != g.refresh {
			fail("invalid_grant")
			return
		}
	default:
		fail("unsupported_grant_type")
		return
	}
	g.serial++
	access := "access-" + strconv.Itoa(g.serial)
	g.access[access] = time.Now().Add(time.Hour)
	out["access_token"] = access
	answer(w, out)
}

func (g *Google) api(handle func(w http.ResponseWriter, r *http.Request, body map[string]any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		g.Asked = append(g.Asked, r.Method+" "+r.URL.Path+" "+string(raw))
		if g.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")].Before(time.Now()) {
			w.WriteHeader(http.StatusUnauthorized)
			answer(w, map[string]any{"error": map[string]any{"code": 401, "status": "UNAUTHENTICATED", "message": "Invalid Credentials"}})
			return
		}
		if g.Refuse != nil {
			if status, text := g.Refuse(r, string(raw)); status != 0 {
				w.WriteHeader(status)
				fmt.Fprint(w, text)
				return
			}
		}
		handle(w, r, body)
	}
}

func answer(w http.ResponseWriter, value any) { _ = json.NewEncoder(w).Encode(value) }

func (g *Google) sites(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
	list := []map[string]string{}
	for _, site := range slices.Sorted(maps.Keys(g.Properties)) {
		list = append(list, map[string]string{"siteUrl": site, "permissionLevel": g.Properties[site]})
	}
	answer(w, map[string]any{"siteEntry": list})
}

func texts(value any) (all []string) {
	list, _ := value.([]any)
	for _, item := range list {
		switch item := item.(type) {
		case string:
			all = append(all, item)
		case map[string]any:
			name, _ := item["name"].(string)
			all = append(all, name)
		}
	}
	return all
}

func (g *Google) search(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if _, there := g.Properties[r.PathValue("site")]; !there {
		w.WriteHeader(http.StatusForbidden)
		answer(w, map[string]any{"error": map[string]any{"code": 403, "message": "User does not have sufficient permission for site", "errors": []any{map[string]string{"reason": "forbidden"}}}})
		return
	}
	dimensions := texts(body["dimensions"])
	if slices.Contains(dimensions, "brandedClassification") && !g.BrandSplit {
		w.WriteHeader(http.StatusBadRequest)
		answer(w, map[string]any{"error": map[string]any{"code": 400, "message": "Property is not eligible for brandedClassification", "errors": []any{map[string]string{"reason": "badRequest"}}}})
		return
	}
	type sum struct{ clicks, impressions, weighted float64 }
	groups := map[string]*sum{}
	add := func(row Search, kind string, clicks, impressions int) {
		keys := make([]string, len(dimensions))
		for i, name := range dimensions {
			keys[i] = map[string]string{"date": row.Day, "page": row.URL, "brandedClassification": kind}[name]
		}
		key := strings.Join(keys, "\x00")
		if groups[key] == nil {
			groups[key] = &sum{}
		}
		groups[key].clicks += float64(clicks)
		groups[key].impressions += float64(impressions)
		groups[key].weighted += row.Position * float64(impressions)
	}
	for _, row := range g.Search {
		if row.Day < body["startDate"].(string) || row.Day > body["endDate"].(string) {
			continue
		}
		if slices.Contains(dimensions, "brandedClassification") {
			if row.Brand > 0 {
				add(row, "BRANDED", row.Brand, row.Impressions/2)
			}
			add(row, "NON_BRANDED", row.Clicks-row.Brand, row.Impressions/2)
			continue
		}
		add(row, "", row.Clicks, row.Impressions)
	}
	keys := slices.SortedFunc(maps.Keys(groups), func(a, b string) int {
		if groups[a].clicks != groups[b].clicks {
			return int(groups[b].clicks - groups[a].clicks)
		}
		return strings.Compare(a, b)
	})
	start, limit := int(body["startRow"].(float64)), int(body["rowLimit"].(float64))
	keys = keys[min(start, len(keys)):min(start+limit, len(keys))]
	rows := []map[string]any{}
	for _, key := range keys {
		s := groups[key]
		position := 0.0
		if s.impressions > 0 {
			position = s.weighted / s.impressions
		}
		rows = append(rows, map[string]any{"keys": strings.Split(key, "\x00"), "clicks": s.clicks, "impressions": s.impressions, "position": position})
	}
	out := map[string]any{"responseAggregationType": "byPage"}
	if len(rows) > 0 {
		out["rows"] = rows
	}
	answer(w, out)
}

func (g *Google) accounts(w http.ResponseWriter, r *http.Request, _ map[string]any) {
	// One property on every page of the answer, to see that all are read.
	names := slices.Sorted(maps.Keys(g.Analytics))
	at, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	out := map[string]any{}
	if at < len(names) {
		out["accountSummaries"] = []any{map[string]any{"displayName": "My account", "propertySummaries": []any{map[string]string{"property": names[at], "displayName": g.Analytics[names[at]]}}}}
	}
	if at+1 < len(names) {
		out["nextPageToken"] = strconv.Itoa(at + 1)
	}
	answer(w, out)
}

func (g *Google) property(w http.ResponseWriter, r *http.Request, _ map[string]any) {
	name := "properties/" + r.PathValue("id")
	answer(w, map[string]string{"name": name, "displayName": g.Analytics[name], "currencyCode": g.Currency, "timeZone": g.TimeZone})
}

func (g *Google) report(w http.ResponseWriter, r *http.Request, body map[string]any) {
	id, isReport := strings.CutSuffix(r.PathValue("call"), ":runReport")
	if _, there := g.Analytics["properties/"+id]; !there || !isReport {
		w.WriteHeader(http.StatusForbidden)
		answer(w, map[string]any{"error": map[string]any{"code": 403, "status": "PERMISSION_DENIED", "message": "User does not have sufficient permissions for this property."}})
		return
	}
	span := body["dateRanges"].([]any)[0].(map[string]any)
	dimensions, metrics := texts(body["dimensions"]), texts(body["metrics"])
	groups := map[string]*[3]float64{}
	for _, v := range g.Visits {
		if v.Day < span["startDate"].(string) || v.Day > span["endDate"].(string) || !passes(body["dimensionFilter"], v) {
			continue
		}
		keys := make([]string, len(dimensions))
		for i, name := range dimensions {
			keys[i] = field(v, name)
		}
		key := strings.Join(keys, "\x00")
		if groups[key] == nil {
			groups[key] = &[3]float64{}
		}
		groups[key][0] += float64(v.Sessions)
		groups[key][1] += float64(v.Orders)
		groups[key][2] += v.Revenue
	}
	keys := slices.Sorted(maps.Keys(groups))
	all := len(keys)
	limit, _ := strconv.Atoi(body["limit"].(string))
	offset, _ := strconv.Atoi(body["offset"].(string))
	limit = min(limit, 1000) // smaller pages than asked for, as Google may do
	rows := []map[string]any{}
	for _, key := range keys[min(offset, all):min(offset+limit, all)] {
		cells := func(values []string) (list []map[string]string) {
			for _, value := range values {
				list = append(list, map[string]string{"value": value})
			}
			return list
		}
		var numbers []string
		for _, metric := range metrics {
			at := map[string]int{"sessions": 0, "ecommercePurchases": 1, "purchaseRevenue": 2}[metric]
			numbers = append(numbers, strconv.FormatFloat(groups[key][at], 'f', -1, 64))
		}
		rows = append(rows, map[string]any{"dimensionValues": cells(strings.Split(key, "\x00")), "metricValues": cells(numbers)})
	}
	metadata := map[string]any{"currencyCode": g.Currency, "timeZone": g.TimeZone}
	maps.Copy(metadata, g.Metadata)
	answer(w, map[string]any{"rows": rows, "rowCount": all, "metadata": metadata})
}

func field(v Visit, name string) string {
	switch name {
	case "date":
		return strings.ReplaceAll(v.Day, "-", "")
	case "hostName":
		return v.Host
	case "sessionSourceMedium":
		return v.Channel
	case "landingPagePlusQueryString":
		return v.Landing
	case "landingPage": // without parameters and without the last slash
		path, _, _ := strings.Cut(v.Landing, "?")
		if len(path) > 1 {
			path = strings.TrimSuffix(path, "/")
		}
		return path
	}
	return ""
}

func passes(filter any, v Visit) bool {
	f, _ := filter.(map[string]any)
	if group, there := f["andGroup"].(map[string]any); there {
		for _, part := range group["expressions"].([]any) {
			if !passes(part, v) {
				return false
			}
		}
		return true
	}
	one, there := f["filter"].(map[string]any)
	if !there {
		return true
	}
	rule := one["stringFilter"].(map[string]any)
	value := field(v, one["fieldName"].(string))
	if rule["matchType"] == "FULL_REGEXP" {
		return regexp.MustCompile("^(?:" + rule["value"].(string) + ")$").MatchString(value)
	}
	return value == rule["value"]
}
