// Package web is the interface: pages in the browser of the same computer.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

//go:embed static templates
var files embed.FS

// Loader brings new data in the background.
type Loader interface {
	Start(site int32)
	Progress(site int32) (collect.Progress, bool)
	ReadAudit(ctx context.Context, site store.Site, again bool) (loaded bool, err error)
}

// Settings are the settings of the program in its data folder.
type Settings interface {
	Settings() local.Settings
	Change(func(*local.Settings)) error
}

// Config is what the interface works with. In the demo, Google and Loader are nil.
type Config struct {
	Store    *store.Store
	Google   *google.Account
	Loader   Loader
	Settings Settings
	Demo     bool
}

type server struct {
	Config
	screens map[string]*template.Template
	now     func() time.Time

	mu       sync.Mutex
	reports  map[int32]cached
	uploads  map[string]upload
	offers   offers
	reported sync.Mutex // one report at a time, because each reads a year of data
}

type cached struct {
	site    store.Site
	version int32
	report  *report.Report
}

// New makes the handler of all pages.
func New(config Config) http.Handler {
	s := &server{Config: config, screens: map[string]*template.Template{}, now: time.Now, reports: map[int32]cached{}, uploads: map[string]upload{}}
	layout := template.Must(template.New("layout.html").ParseFS(files, "templates/layout.html"))
	for _, name := range []string{"summary", "pages", "page", "fixes", "check", "client", "leads", "preview", "connect", "settings", "message"} {
		s.screens[name] = template.Must(template.Must(layout.Clone()).ParseFS(files, "templates/"+name+".html"))
	}
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET "+readyPath, func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("POST /language", s.language)
	mux.HandleFunc("GET /sites/{site}", s.site(s.summary))
	mux.HandleFunc("GET /sites/{site}/pages", s.site(s.pages))
	mux.HandleFunc("GET /sites/{site}/pages/{page}", s.site(s.page))
	mux.HandleFunc("GET /sites/{site}/fixes", s.site(s.fixes))
	mux.HandleFunc("GET /sites/{site}/report", s.site(s.client))
	mux.HandleFunc("POST /sites/{site}/report", s.site(s.sign))
	mux.HandleFunc("GET /sites/{site}/check", s.site(s.check))
	mux.HandleFunc("POST /sites/{site}/shop", s.site(s.saveShop))
	mux.HandleFunc("GET /sites/{site}/leads", s.site(s.leads))
	mux.HandleFunc("POST /sites/{site}/files", s.site(s.takeFiles))
	mux.HandleFunc("POST /sites/{site}/files/save", s.site(s.saveFiles))
	mux.HandleFunc("POST /sites/{site}/until", s.site(s.saveUntil))
	mux.HandleFunc("GET /sites/{site}/settings", s.site(s.settings))
	mux.HandleFunc("POST /sites/{site}/settings", s.site(s.saveSettings))
	mux.HandleFunc("POST /sites/{site}/delete", s.site(s.deleteSite))
	if !config.Demo {
		mux.HandleFunc("GET /sites/{site}/progress", s.site(s.progress))
		mux.HandleFunc("POST /sites/{site}/load", s.site(s.load))
		mux.HandleFunc("POST /sites/{site}/audit", s.site(s.readAudit))
		mux.HandleFunc("GET /connect", s.connect)
		mux.HandleFunc("POST /connect/client", s.takeClient)
		mux.HandleFunc("GET /connect/google", s.signIn)
		mux.HandleFunc("POST /connect/signout", s.signOut)
		mux.HandleFunc("POST /connect/site", s.addSite)
		mux.HandleFunc("POST /connect/auditor", s.saveAuditor)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.message(w, r, http.StatusNotFound, "not found", "") })
	return guard(mux)
}

// guard lets in only a browser on this computer, and only from pages of the
// program itself. A site on the internet cannot reach it, even by a trick with
// its own domain name.
func guard(next http.Handler) http.Handler {
	sameOrigin := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if ip := net.ParseIP(strings.Trim(host, "[]")); host != "localhost" && !ip.IsLoopback() {
			http.Error(w, "Open the program at http://127.0.0.1", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
		sameOrigin.ServeHTTP(w, r)
	})
}

// view is what every page needs. Templates call its methods through $.
type view struct {
	Lang   int
	Screen string
	Sites  []store.Site
	Site   store.Site
	Demo   bool
	Here   string // the address of the page, to come back to it
	Notice string
	Alert  string
}

func (s *server) view(r *http.Request, screen string) (view, error) {
	sites, err := s.Store.Sites(r.Context())
	v := view{Lang: languageOf(r), Screen: screen, Sites: sites, Demo: s.Demo, Here: r.URL.RequestURI()}
	q := r.URL.Query()
	if key := q.Get("done"); key != "" && words[key][0] != "" {
		v.Notice = v.T(key)
	}
	if key := q.Get("failed"); key != "" && words[key][0] != "" {
		v.Alert = v.T(key)
	}
	return v, err
}

func languageOf(r *http.Request) int {
	if cookie, err := r.Cookie("language"); err == nil {
		if cookie.Value == languages[ukrainian] {
			return ukrainian
		}
		return english
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		switch tag := strings.ToLower(strings.TrimSpace(part)); {
		case strings.HasPrefix(tag, "uk"), strings.HasPrefix(tag, "ru"):
			return ukrainian
		case strings.HasPrefix(tag, "en"):
			return english
		}
	}
	return english
}

func (v view) Code() string                               { return languages[v.Lang] }
func (v view) T(key string, args ...any) string           { return say(v.Lang, key, args...) }
func (v view) Rich(key string, args ...any) template.HTML { return rich(v.Lang, key, args...) }
func (v view) Num(n any) string                           { return number(v.Lang, whole(n)) }
func (v view) Dec(n float64) string                       { return decimal(v.Lang, n, 2) }
func (v view) One(n float64) string                       { return decimal(v.Lang, n, 1) }
func (v view) Weight(n float64) string                    { return decimal(v.Lang, n, weightPlaces(n)) }
func (v view) Pct(share float64) string                   { return percent(v.Lang, share) }
func (v view) Day(t time.Time) string                     { return day(v.Lang, t, true) }
func (v view) Between(p store.Period) string              { return span(v.Lang, p) }

// N writes a number with its word: 5 pages.
func (v view) N(n any, word string) string {
	return number(v.Lang, whole(n)) + nbsp + plural(v.Lang, whole(n), word)
}

// Month writes "November 2026".
func (v view) Month(t time.Time) string {
	return fullMonths[v.Lang][t.Month()-1] + nbsp + strconv.Itoa(t.Year())
}

// Money rounds summary figures to whole units.
func (v view) Money(cents any) string {
	switch c := cents.(type) {
	case float64:
		return money(v.Lang, v.Site.Currency, c, 0)
	default:
		return money(v.Lang, v.Site.Currency, float64(whole(c)), 0)
	}
}

// Price keeps cents.
func (v view) Price(cents float64) string { return money(v.Lang, v.Site.Currency, cents, 2) }

// Kind is the title of a problem from SEO Auditor.
func (v view) Kind(kind, title string) string {
	if names, there := kinds[kind]; there {
		return names[v.Lang]
	}
	if words := []rune(strings.ReplaceAll(kind, "_", " ")); v.Lang != ukrainian && len(words) > 0 {
		// A newer SEO Auditor finds something new and names it in Ukrainian.
		return string(unicode.ToUpper(words[0])) + string(words[1:])
	}
	return title
}

// SectionName names the pages that are in no folder.
func (v view) SectionName(section string) string {
	if section == "/" {
		return v.T("section home")
	}
	return section
}

func (s *server) show(w http.ResponseWriter, r *http.Request, status int, screen string, data any) {
	var page bytes.Buffer
	if err := s.screens[screen].Execute(&page, data); err != nil {
		slog.Error("Page", "address", r.URL.Path, "error", err)
		http.Error(w, "The page could not be drawn, see the log.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = page.WriteTo(w)
}

func (s *server) message(w http.ResponseWriter, r *http.Request, status int, title, text string) {
	v, _ := s.view(r, "message")
	s.show(w, r, status, "message", struct {
		view
		Title, Text string
	}{v, v.T(title), text})
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.message(w, r, http.StatusNotFound, "not found", "")
	case r.Context().Err() != nil: // the person has closed the page
	default:
		slog.Error("Request", "address", r.URL.Path, "error", err)
		s.message(w, r, http.StatusInternalServerError, "went wrong", err.Error())
	}
}

// back returns to a page of this program with a short answer on top.
func back(w http.ResponseWriter, r *http.Request, to, key, answer string) {
	u, err := url.Parse(to)
	if err != nil || u.Host != "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		u = &url.URL{Path: "/"}
	}
	q := u.Query()
	q.Del("done")
	q.Del("failed")
	if answer != "" {
		q.Set(key, answer)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *server) language(w http.ResponseWriter, r *http.Request) {
	other := languages[1-languageOf(r)]
	http.SetCookie(w, &http.Cookie{Name: "language", Value: other, Path: "/", MaxAge: 5 * 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	back(w, r, r.FormValue("here"), "", "")
}

type siteHandler func(w http.ResponseWriter, r *http.Request, v view) error

// site finds the site of the address and shows a failure as a page.
func (s *server) site(handle siteHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("site"), 10, 32)
		if err != nil {
			s.fail(w, r, store.ErrNotFound)
			return
		}
		site, err := s.Store.Site(r.Context(), int32(id))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		v, err := s.view(r, "")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		v.Site = site
		if err := handle(w, r, v); err != nil {
			s.fail(w, r, err)
		}
	}
}

func at(site store.Site, screen string) string {
	address := fmt.Sprintf("/sites/%d", site.ID)
	if screen != "" {
		address += "/" + screen
	}
	return address
}

// report gives the numbers of a site. They stay in memory until new data comes.
func (s *server) report(ctx context.Context, site store.Site) (*report.Report, error) {
	version, err := s.Store.Version(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	fresh := func() *report.Report {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c, there := s.reports[site.ID]; there && c.version == version && same(c.site, site) {
			return c.report
		}
		return nil
	}
	if r := fresh(); r != nil {
		return r, nil
	}
	s.reported.Lock()
	defer s.reported.Unlock()
	if r := fresh(); r != nil {
		return r, nil
	}
	built, err := report.Build(ctx, s.Store, site)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports[site.ID] = cached{site, version, built}
	return built, nil
}

func same(a, b store.Site) bool {
	x, y := a.PaymentsUntil, b.PaymentsUntil
	a.PaymentsUntil, b.PaymentsUntil = nil, nil
	return a == b && (x == nil) == (y == nil) && (x == nil || x.Equal(*y))
}

// home opens the first site. Google also sends the person here after the
// sign-in, with its answer in the address.
func (s *server) home(w http.ResponseWriter, r *http.Request) {
	if !s.Demo && r.URL.Query().Get("state") != "" {
		s.signedIn(w, r)
		return
	}
	sites, err := s.Store.Sites(r.Context())
	switch {
	case err != nil:
		s.fail(w, r, err)
	case len(sites) == 0:
		http.Redirect(w, r, "/connect", http.StatusSeeOther)
	default:
		site := sites[0]
		for _, other := range sites { // a shop shows more than a site without purchases
			if other.Money == store.MoneyGA4 && site.Money != store.MoneyGA4 {
				site = other
			}
		}
		http.Redirect(w, r, at(site, ""), http.StatusSeeOther)
	}
}

func weightPlaces(n float64) int {
	if math.Abs(n-math.Round(n)) < 0.05 {
		return 0
	}
	return 1
}
