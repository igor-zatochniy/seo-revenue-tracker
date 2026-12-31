package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/auditor"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/google"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

const offersLife = 10 * time.Minute

// offers are the sites and properties that Google lets the person read.
type offers struct {
	at        time.Time
	search    []google.SearchProperty
	analytics []google.AnalyticsProperty
}

type offered struct {
	google.SearchProperty
	Added   bool
	Suggest string // the GA4 property whose name looks like the site
}

type connectPage struct {
	view
	Google     google.State
	Offers     []offered
	Properties []google.AnalyticsProperty
	Trouble    []string

	AuditorAddress string
	AuditorFound   bool // on this computer, without typing anything
	AuditorAnswer  string
	AuditorWorks   bool
	SendClicks     bool
}

func (s *server) connect(w http.ResponseWriter, r *http.Request) {
	v, err := s.view(r, "connect")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := connectPage{view: v, Google: s.Google.State(), SendClicks: !s.Settings.Settings().KeepClicks}
	if p.Google.Connected {
		list, troubles := s.offered(r.Context())
		for _, err := range troubles {
			p.Trouble = append(p.Trouble, v.T("problem "+google.KindOf(err)))
		}
		p.Properties = list.analytics
		added := map[string]bool{}
		for _, site := range v.Sites {
			added[site.SearchConsole] = true
		}
		for _, property := range list.search {
			p.Offers = append(p.Offers, offered{property, added[property.URL], suggest(property.Host, list.analytics)})
		}
	}
	client, found, err := s.auditorClient()
	if err == nil && client != nil {
		p.AuditorAddress, p.AuditorFound = client.Address(), found
		ctx, stop := context.WithTimeout(r.Context(), 5*time.Second)
		defer stop()
		if _, err := client.Sites(ctx); err != nil {
			p.AuditorAnswer = v.T(auditorTrouble(err))
		} else {
			p.AuditorAnswer, p.AuditorWorks = v.T("auditor works"), true
		}
	}
	s.show(w, r, http.StatusOK, "connect", p)
}

// offered asks Google what there is, and remembers it for a while.
func (s *server) offered(ctx context.Context) (offers, []error) {
	s.mu.Lock()
	list := s.offers
	s.mu.Unlock()
	if s.now().Sub(list.at) < offersLife {
		return list, nil
	}
	state := s.Google.State()
	list = offers{at: s.now()}
	var troubles []error
	var err error
	if state.Search {
		if list.search, err = s.Google.SearchProperties(ctx); err != nil {
			troubles = append(troubles, err)
		}
	}
	if state.Analytics {
		if list.analytics, err = s.Google.AnalyticsProperties(ctx); err != nil {
			troubles = append(troubles, err)
		}
	}
	if len(troubles) == 0 {
		s.mu.Lock()
		s.offers = list
		s.mu.Unlock()
	}
	for _, err := range troubles {
		slog.Warn("Google", "error", err)
	}
	return list, troubles
}

// suggest finds a property that is named after the site: "Example.com – GA4".
func suggest(host string, properties []google.AnalyticsProperty) string {
	plain := func(text string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, strings.ToLower(text))
	}
	name, _, _ := strings.Cut(host, ".")
	for _, needle := range []string{plain(host), plain(name)} {
		if len(needle) < 4 {
			continue
		}
		for _, p := range properties {
			if strings.Contains(plain(p.Title), needle) {
				return p.Name
			}
		}
	}
	return ""
}

func (s *server) takeClient(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("client")
	if err != nil {
		back(w, r, "/connect", "failed", "file none")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err == nil {
		err = s.Google.SetClient(raw)
	}
	switch {
	case errors.Is(err, google.ErrWebClient):
		back(w, r, "/connect", "failed", "client web")
	case errors.Is(err, google.ErrNoClient):
		back(w, r, "/connect", "failed", "client wrong")
	case err != nil:
		s.fail(w, r, err)
	default:
		back(w, r, "/connect", "", "")
	}
}

// signIn sends the person to Google, which later sends them back to the start
// page. Google allows a desktop app any port on 127.0.0.1. This is a link and not
// a form, because a browser lets a form lead only to the program itself.
func (s *server) signIn(w http.ResponseWriter, r *http.Request) {
	_, port, found := strings.Cut(r.Host, ":")
	if i := strings.LastIndexByte(r.Host, ':'); i >= 0 {
		port = r.Host[i+1:]
	}
	if !found {
		port = "80"
	}
	address, err := s.Google.Begin("http://127.0.0.1:" + port)
	if err != nil {
		back(w, r, "/connect", "failed", "client wrong")
		return
	}
	http.Redirect(w, r, address, http.StatusSeeOther)
}

func (s *server) signedIn(w http.ResponseWriter, r *http.Request) {
	err := s.Google.Finish(r.Context(), r.URL.Query())
	s.forgetOffers()
	switch {
	case errors.Is(err, google.ErrDeclined):
		back(w, r, "/connect", "failed", "sign declined")
	case errors.Is(err, google.ErrStranger):
		back(w, r, "/connect", "failed", "sign stranger")
	case err != nil:
		v, _ := s.view(r, "")
		slog.Warn("Sign-in", "error", err)
		s.message(w, r, http.StatusBadGateway, "went wrong", v.T("sign failed", err))
	default:
		sites, err := s.Store.Sites(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, site := range sites { // after a lost sign-in, the loads go on by themselves
			s.Loader.Start(site.ID)
		}
		back(w, r, "/connect", "done", "sign done")
	}
}

func (s *server) forgetOffers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offers = offers{}
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request) {
	s.forgetOffers()
	if err := s.Google.Disconnect(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	back(w, r, "/connect", "", "")
}

// addSite takes only what Google itself has offered.
func (s *server) addSite(w http.ResponseWriter, r *http.Request) {
	list, troubles := s.offered(r.Context())
	if len(troubles) > 0 {
		back(w, r, "/connect", "failed", "problem "+google.KindOf(troubles[0]))
		return
	}
	var site store.Site
	for _, property := range list.search {
		if property.URL == r.FormValue("search") {
			site = store.Site{Name: property.Host, Origin: "https://" + property.Host, SearchConsole: property.URL, Currency: "USD", TimeZone: zoneHere(), Money: store.MoneyGA4, WindowDays: 60}
			if u, err := url.Parse(property.URL); err == nil && u.Host != "" {
				site.Origin = u.Scheme + "://" + u.Host
			}
		}
	}
	if site.SearchConsole == "" {
		back(w, r, "/connect", "", "")
		return
	}
	if problem := s.chooseAnalytics(r.Context(), &site, r.FormValue("analytics"), list.analytics); problem != "" {
		back(w, r, "/connect", "failed", problem)
		return
	}
	id, err := s.Store.AddSite(r.Context(), site)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	site.ID = id
	s.Loader.Start(id)
	http.Redirect(w, r, at(site, ""), http.StatusSeeOther)
}

// Only an explicit empty choice disconnects GA4. Access to a property may
// have changed while the form was open.
func (s *server) chooseAnalytics(ctx context.Context, site *store.Site, choice string, properties []google.AnalyticsProperty) string {
	if choice == "" {
		site.Analytics, site.AnalyticsName, site.AnalyticsHost, site.QueryPages = "", "", "", false
		return ""
	}
	for _, property := range properties {
		if property.Name != choice {
			continue
		}
		details, err := s.Google.AnalyticsDetails(ctx, choice)
		if err != nil {
			return "problem " + google.KindOf(err)
		}
		site.Analytics, site.AnalyticsName, site.Currency, site.TimeZone = choice, property.Title, details.Currency, details.TimeZone
		site.AnalyticsHost, site.QueryPages = "", false
		return ""
	}
	return "property missing"
}

// zoneHere is the time zone of this computer, if it has a name.
func zoneHere() string {
	if name := time.Local.String(); name != "Local" && name != "" {
		return name
	}
	return "Europe/Kyiv"
}

func (s *server) load(w http.ResponseWriter, r *http.Request, v view) error {
	s.Loader.Start(v.Site.ID)
	back(w, r, r.FormValue("here"), "", "")
	return nil
}

// progress answers to the script of the page, which asks every two seconds.
func (s *server) progress(w http.ResponseWriter, r *http.Request, v view) error {
	p, busy := s.Loader.Progress(v.Site.ID)
	answer := struct {
		Busy  bool    `json:"busy"`
		Text  string  `json:"text"`
		Share float64 `json:"share"`
	}{Busy: busy}
	if busy {
		answer.Text = v.T("load wait")
		if p.Total > 0 {
			answer.Text = v.T("load "+p.Source, v.Num(p.Done), v.Num(p.Total))
			answer.Share = float64(p.Done) / float64(p.Total)
		} else if p.Source != "" {
			answer.Text = v.T("source " + p.Source)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(answer)
}

// auditorClient takes the address that the person typed in, or finds SEO
// Auditor on this computer.
func (s *server) auditorClient() (client *auditor.Client, found bool, err error) {
	return FindAuditor(s.Settings)
}

// FindAuditor gives nil if SEO Auditor is neither connected nor installed.
func FindAuditor(settings Settings) (client *auditor.Client, found bool, err error) {
	if settings == nil {
		return nil, false, nil
	}
	saved := settings.Settings()
	address, token := saved.AuditorAddress, saved.AuditorToken
	if address == "" {
		if address, token, found = auditor.Installed(); !found {
			return nil, false, nil
		}
	}
	client, err = auditor.New(address, token)
	return client, found, err
}

func auditorTrouble(err error) string {
	switch {
	case errors.Is(err, auditor.ErrOff), errors.Is(err, context.DeadlineExceeded):
		return "auditor off"
	case errors.Is(err, auditor.ErrToken):
		return "auditor token"
	case errors.Is(err, auditor.ErrNoAudit):
		return "auditor none"
	}
	return "auditor answer"
}

func (s *server) saveAuditor(w http.ResponseWriter, r *http.Request) {
	address, token := strings.TrimSpace(r.FormValue("address")), strings.TrimSpace(r.FormValue("token"))
	if address != "" {
		if _, err := auditor.New(address, token); err != nil {
			back(w, r, "/connect", "failed", "auditor wrong")
			return
		}
	}
	err := s.Settings.Change(func(settings *local.Settings) {
		if token == "" && address == settings.AuditorAddress {
			token = settings.AuditorToken // an empty field means that the key has not changed
		}
		settings.AuditorAddress, settings.AuditorToken, settings.KeepClicks = address, token, r.FormValue("clicks") == ""
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	back(w, r, "/connect", "done", "saved")
}

func (s *server) readAudit(w http.ResponseWriter, r *http.Request, v view) error {
	client, _, err := s.auditorClient()
	if err != nil || client == nil {
		back(w, r, at(v.Site, "fixes"), "failed", "auditor missing")
		return nil
	}
	if _, err := s.Loader.ReadAudit(r.Context(), v.Site, true); err != nil {
		slog.Warn("SEO Auditor", "site", v.Site.Name, "error", err)
		back(w, r, at(v.Site, "fixes"), "failed", auditorTrouble(err))
		return nil
	}
	back(w, r, at(v.Site, "fixes"), "done", "auditor read")
	return nil
}

type settingsPage struct {
	view
	Properties []google.AnalyticsProperty
	Listed     bool // the property of the site is among them
}

func (s *server) settings(w http.ResponseWriter, r *http.Request, v view) error {
	v.Screen = "settings"
	p := settingsPage{view: v}
	if !s.Demo && s.Google.State().Analytics {
		list, _ := s.offered(r.Context())
		p.Properties = list.analytics
	}
	for _, property := range p.Properties {
		p.Listed = p.Listed || property.Name == v.Site.Analytics
	}
	s.show(w, r, http.StatusOK, "settings", p)
	return nil
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *server) saveSettings(w http.ResponseWriter, r *http.Request, v view) error {
	site := v.Site
	if r.FormValue("money") == store.MoneyCRM {
		site.Money = store.MoneyCRM
	} else {
		site.Money = store.MoneyGA4
	}
	switch r.FormValue("window") {
	case "30":
		site.WindowDays = 30
	case "90":
		site.WindowDays = 90
	default:
		site.WindowDays = 60
	}
	site.Currency = strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))
	if !currencyCode.MatchString(site.Currency) {
		back(w, r, at(site, "settings"), "failed", "currency wrong")
		return nil
	}
	site.TimeZone = strings.TrimSpace(r.FormValue("zone"))
	if _, err := time.LoadLocation(site.TimeZone); err != nil || site.TimeZone == "" || site.TimeZone == "Local" {
		back(w, r, at(site, "settings"), "failed", "zone wrong")
		return nil
	}
	if chosen, sent := r.PostForm["analytics"]; sent && !s.Demo && chosen[0] != site.Analytics {
		var list offers
		if chosen[0] != "" {
			var troubles []error
			list, troubles = s.offered(r.Context())
			if len(troubles) != 0 && len(list.analytics) == 0 {
				back(w, r, at(site, "settings"), "failed", "problem "+google.KindOf(troubles[0]))
				return nil
			}
		}
		if problem := s.chooseAnalytics(r.Context(), &site, chosen[0], list.analytics); problem != "" {
			back(w, r, at(site, "settings"), "failed", problem)
			return nil
		}
	}
	reload := site.Analytics != "" && (site.Analytics != v.Site.Analytics || site.Currency != v.Site.Currency)
	if err := s.Store.SaveSite(r.Context(), site); err != nil {
		return err
	}
	if reload && s.Loader != nil {
		s.Loader.Start(site.ID)
	}
	back(w, r, at(site, "settings"), "done", "saved")
	return nil
}

func (s *server) deleteSite(w http.ResponseWriter, r *http.Request, v view) error {
	if r.FormValue("sure") == "" {
		back(w, r, at(v.Site, "settings"), "failed", "delete tick")
		return nil
	}
	if err := s.Store.DeleteSite(r.Context(), v.Site.ID); err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}
