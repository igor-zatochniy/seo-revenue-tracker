// Package auditor reads audits from SEO Auditor, which runs on the same
// computer, and gives it the clicks from Search Console and the value of pages.
package auditor

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

const (
	// SendPages is how many pages one import of SEO Auditor takes.
	SendPages = 5000
	// ValuePages is how many pages with their value it takes at once.
	ValuePages = 50000

	maxAnswer   = 256 << 20
	maxDetails  = 200 // letters
	patience    = 2 * time.Minute
	csvAddress  = "URL"
	csvCode     = "Код проблеми"
	csvPriority = "Пріоритет"
	csvDetails  = "Деталі"
)

// Failures that the interface explains.
var (
	ErrOff    = errors.New("SEO Auditor does not answer")
	ErrToken  = errors.New("SEO Auditor does not accept the access key")
	ErrAnswer = errors.New("SEO Auditor gave an answer that this version does not understand")
	ErrOld    = errors.New("this version of SEO Auditor does not take the value of pages")
)

// Client talks to SEO Auditor.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New makes a client. SEO Auditor answers only on its own computer, so any
// other address is a mistake.
func New(address, token string) (*Client, error) {
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "http" || u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("address %q", address)
	}
	if host := u.Hostname(); host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return nil, fmt.Errorf("address %q is not on this computer", address)
	}
	// Neither a system proxy nor a redirect may see the access key.
	direct := &http.Client{Timeout: patience, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{base: "http://" + u.Host, token: strings.TrimSpace(token), http: direct}, nil
}

// Address is where SEO Auditor lives.
func (c *Client) Address() string { return c.base }

// Installed finds SEO Auditor for Windows on this computer. Its settings hold
// other secrets, too, and only these two fields are read.
func Installed() (address, token string, found bool) {
	dir := os.Getenv("SEO_AUDITOR_HOME")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", "", false
		}
		dir = filepath.Join(base, "SEO Auditor")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return "", "", false
	}
	var settings struct {
		Port  int    `json:"web_port"`
		Token string `json:"access_token"`
	}
	if json.Unmarshal(raw, &settings) != nil || settings.Port <= 0 || settings.Token == "" {
		return "", "", false
	}
	return "http://127.0.0.1:" + strconv.Itoa(settings.Port), settings.Token, true
}

func (c *Client) do(ctx context.Context, method, path string, body any) (io.ReadCloser, error) {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", c.base)
			req.Header.Set("X-SEO-Auditor-Request", "1")
		}
		res, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrOff, err)
		}
		if res.StatusCode < 300 {
			return struct {
				io.Reader
				io.Closer
			}{io.LimitReader(res.Body, maxAnswer), res.Body}, nil
		}
		text, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		_ = res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
			return nil, ErrToken
		case method == http.MethodPost && strings.HasSuffix(path, "/values") && (res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed):
			return nil, ErrOld
		case res.StatusCode == http.StatusTooManyRequests && attempt < 5:
			// It answers three heavy questions at a time.
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		default:
			return nil, fmt.Errorf("%w: %s %d %s", ErrAnswer, path, res.StatusCode, text)
		}
	}
}

func (c *Client) get(ctx context.Context, path string, answer any) error {
	body, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(body).Decode(answer); err != nil {
		return fmt.Errorf("%w: %v", ErrAnswer, err)
	}
	return nil
}

// Site is a site that SEO Auditor has checked.
type Site struct {
	Label  string
	Mode   string
	Latest *struct {
		ID     string
		At     time.Time
		Status string
		Score  *float32
		Pages  int32
	}
}

// Sites lists what SEO Auditor has checked.
func (c *Client) Sites(ctx context.Context) ([]Site, error) {
	var answer struct{ Sites []Site }
	err := c.get(ctx, "/api/sites", &answer)
	return answer.Sites, err
}

// Latest finds the last finished audit of a whole site by its host.
func Latest(sites []Site, host string) (Site, bool) {
	var found Site
	for _, site := range sites {
		if site.Mode == "site" && site.Latest != nil && pages.Host(site.Label) == pages.Host(host) && (found.Latest == nil || site.Latest.At.After(found.Latest.At)) {
			found = site
		}
	}
	return found, found.Latest != nil
}

type overview struct {
	Run struct {
		Started time.Time `json:"started_at"`
	}
	Overview struct {
		Origin   string
		Score    *float32
		Checked  int32
		Issues   []issue
		Sections []struct {
			Pages []page
		}
	}
}

type issue struct {
	ID       string
	Key      string
	Priority string
	Title    string
	Act      string
	Why      string
	Fix      string
	Pages    int32
	Share    float64
	Points   float64
	Review   bool
	Site     bool
	Targets  []int64
}

// page is packed as [number, address, status, whether Google can show it].
type page struct {
	id   int64
	path string
}

func (p *page) UnmarshalJSON(raw []byte) error {
	var status, shown int
	return json.Unmarshal(raw, &[]any{&p.id, &p.path, &status, &shown})
}

// These problems name a link or a file, and not the page that has to change.
var aboutLinks = []string{"broken_links", "redirect_links", "images_alt", "images_empty_alt", "broken_resources", "broken_external"}

// SEO Auditor counts these over the whole site, but they do name lost pages.
var namesPages = []string{"traffic_loss", "redirect_chain"}

// Read gives an audit with its problems and their addresses.
func (c *Client) Read(ctx context.Context, id string) (store.Audit, []store.Issue, error) {
	if !auditID.MatchString(id) {
		return store.Audit{}, nil, fmt.Errorf("%w: audit %q", ErrAnswer, id)
	}
	var answer overview
	if err := c.get(ctx, "/api/audits/"+id+"/overview", &answer); err != nil {
		return store.Audit{}, nil, err
	}
	o := answer.Overview
	known := map[int64]pages.Address{}
	for _, section := range o.Sections {
		for _, p := range section.Pages {
			if a, ok := address(o.Origin, p.path); ok {
				known[p.id] = a
			}
		}
	}
	list := make([]store.Issue, len(o.Issues))
	place := map[[2]string]int{}
	for i, found := range o.Issues {
		weight := weightOf(found)
		list[i] = store.Issue{Code: found.ID, Kind: found.Key, Priority: found.Priority, Title: found.Title, Action: found.Act, Reason: found.Why, Fix: found.Fix,
			Weight: float32(weight), Points: float32(found.Points), Pages: found.Pages, WholeSite: found.Site && !slices.Contains(namesPages, found.Key), Review: found.Review}
		place[[2]string{found.Key, found.Priority}] = i
		for _, target := range found.Targets {
			if a, there := known[target]; there {
				list[i].Addresses = append(list[i].Addresses, store.IssuePage{Key: a.Key, URL: a.Path})
			}
		}
	}
	if err := c.addresses(ctx, id, list, place); err != nil {
		return store.Audit{}, nil, err
	}
	return store.Audit{AuditID: id, Audited: answer.Run.Started, Score: o.Score, Pages: o.Checked}, list, nil
}

var auditID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// address reads a path, or a host with a path when the audit has several hosts.
func address(origin, path string) (pages.Address, bool) {
	if strings.HasPrefix(path, "/") {
		return pages.Join(origin, path)
	}
	return pages.Parse("https://" + path)
}

// weightOf is how many points a problem takes when every page has it. SEO
// Auditor multiplies it by the share of pages.
func weightOf(i issue) float64 {
	if i.Share > 0 && i.Points > 0 {
		return i.Points / i.Share
	}
	return map[string]float64{"critical": 15, "high": 10, "medium": 5, "low": 2}[i.Priority]
}

var priorities = map[string]string{"Критичний": "critical", "Високий": "high", "Середній": "medium", "Низький": "low"}

// addresses adds pages that the overview leaves out: redirects and pages that
// robots.txt closes. They are only in the export of problems.
func (c *Client) addresses(ctx context.Context, id string, list []store.Issue, place map[[2]string]int) error {
	body, err := c.do(ctx, http.MethodGet, "/api/audits/"+id+"/export/issues-csv", nil)
	if err != nil {
		return err
	}
	defer body.Close()
	reader := csv.NewReader(body)
	reader.FieldsPerRecord = -1
	reader.ReuseRecord = true
	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAnswer, err)
	}
	at := map[string]int{}
	for i, name := range header {
		at[strings.TrimPrefix(name, "\ufeff")] = i
	}
	for _, name := range []string{csvAddress, csvCode, csvPriority, csvDetails} {
		if _, there := at[name]; !there {
			return fmt.Errorf("%w: the export has no column %q", ErrAnswer, name)
		}
	}
	seen := make([]map[string]int, len(list))
	for i, issue := range list {
		seen[i] = map[string]int{}
		for n, a := range issue.Addresses {
			seen[i][a.Key] = n
		}
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrAnswer, err)
		}
		if len(row) != len(header) {
			return fmt.Errorf("%w: a row of the export has %d cells", ErrAnswer, len(row))
		}
		i, there := place[[2]string{row[at[csvCode]], priorities[row[at[csvPriority]]]}]
		if !there || slices.Contains(aboutLinks, list[i].Kind) {
			continue
		}
		a, ok := pages.Parse(row[at[csvAddress]])
		if !ok {
			continue
		}
		details := shorten(row[at[csvDetails]])
		if n, there := seen[i][a.Key]; there {
			list[i].Addresses[n].Details = cmp.Or(list[i].Addresses[n].Details, details)
			continue
		}
		seen[i][a.Key] = len(list[i].Addresses)
		list[i].Addresses = append(list[i].Addresses, store.IssuePage{Key: a.Key, URL: a.Path, Details: details})
	}
}

func shorten(text string) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > maxDetails {
		return strings.TrimSpace(string(runes[:maxDetails])) + "…"
	}
	return strings.Clone(string(runes))
}

// Clicks is what Search Console knows about a page.
type Clicks struct {
	URL         string
	Clicks      int64
	Impressions int64
}

// Send gives an audit the clicks of the most visited pages. SEO Auditor then
// finds those that had visitors and are gone or closed now. It takes the same
// numbers only once. The number of accepted pages comes back.
func (c *Client) Send(ctx context.Context, id string, list []Clicks) (int32, error) {
	if !auditID.MatchString(id) {
		return 0, fmt.Errorf("%w: audit %q", ErrAnswer, id)
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b Clicks) int { return cmp.Compare(b.Clicks, a.Clicks) })
	var text bytes.Buffer
	writer := csv.NewWriter(&text)
	_ = writer.Write([]string{"Page", "Clicks", "Impressions"}) // a buffer never fails
	for _, row := range list[:min(len(list), SendPages)] {
		_ = writer.Write([]string{row.URL, strconv.FormatInt(row.Clicks, 10), strconv.FormatInt(row.Impressions, 10)})
	}
	writer.Flush()
	body, err := c.do(ctx, http.MethodPost, "/api/audits/"+id+"/coverage/gsc", map[string]any{"id": newID(), "csv": text.String(), "important": false})
	if err != nil {
		return 0, err
	}
	defer body.Close()
	var answer struct{ Rows int32 }
	if err := json.NewDecoder(body).Decode(&answer); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrAnswer, err)
	}
	return answer.Rows, nil
}

// PageValue is what a page brings from Google in an ordinary month.
type PageValue struct {
	URL   string  `json:"url"`
	Value float64 `json:"value"`
}

// Values are the value of all pages of a site. Without a currency, they are clicks.
type Values struct {
	Currency string
	Total    float64
	Pages    []PageValue // the most valuable first
}

// SendValues lets SEO Auditor put its own plan in the order of money. New values
// take the place of the old ones, and they work for the next audits, too.
func (c *Client) SendValues(ctx context.Context, id string, v Values) error {
	if !auditID.MatchString(id) {
		return fmt.Errorf("%w: audit %q", ErrAnswer, id)
	}
	basis := "money"
	if v.Currency == "" {
		basis = "clicks"
	}
	body, err := c.do(ctx, http.MethodPost, "/api/audits/"+id+"/values", map[string]any{"basis": basis, "currency": v.Currency, "total": v.Total, "pages": v.Pages[:min(len(v.Pages), ValuePages)]})
	if err != nil {
		return err
	}
	return body.Close()
}
