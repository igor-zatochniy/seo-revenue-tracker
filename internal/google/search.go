package google

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// SearchHistory is how far back Search Console goes.
const SearchHistory = 16 // months

// BrandSince is the first day for which Search Console tells brand clicks apart.
var BrandSince = time.Date(2026, 2, 21, 0, 0, 0, 0, time.UTC)

const searchRows = 25000 // the most that one answer can hold

// SearchProperty is a site in Search Console.
type SearchProperty struct {
	URL  string // sc-domain:example.com or https://www.example.com/
	Host string
}

// SearchProperties lists the sites that the account may read. A domain comes
// before addresses, because it covers all of them.
func (a *Account) SearchProperties(ctx context.Context) ([]SearchProperty, error) {
	var answer struct {
		Sites []struct {
			URL        string `json:"siteUrl"`
			Permission string `json:"permissionLevel"`
		} `json:"siteEntry"`
	}
	if err := a.ask(ctx, http.MethodGet, a.endpoints.Search+"/sites", nil, &answer); err != nil {
		return nil, err
	}
	var found []SearchProperty
	for _, site := range answer.Sites {
		// Google writes this level in two ways: siteUnverifiedUser and SITE_UNVERIFIED_USER.
		if strings.EqualFold(strings.ReplaceAll(site.Permission, "_", ""), "siteUnverifiedUser") {
			continue
		}
		// A profile in a social network can be a property, too. It has no pages of a site.
		if host := PropertyHost(site.URL); host != "" {
			found = append(found, SearchProperty{URL: site.URL, Host: host})
		}
	}
	slices.SortFunc(found, func(a, b SearchProperty) int {
		if order := strings.Compare(a.Host, b.Host); order != 0 {
			return order
		}
		return strings.Compare(b.URL, a.URL) // "sc-domain:" after "https:" in the alphabet
	})
	return found, nil
}

// PropertyHost is the host that a property is about.
func PropertyHost(property string) string {
	if domain, ok := strings.CutPrefix(property, "sc-domain:"); ok {
		return domain
	}
	u, err := url.Parse(property)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.")
}

// SearchRow is one line of an answer from Search Console.
type SearchRow struct {
	Keys        []string
	Clicks      int32
	Impressions int32
	Position    float32
}

type searchQuestion struct {
	From       string   `json:"startDate"`
	To         string   `json:"endDate"`
	Dimensions []string `json:"dimensions"`
	Type       string   `json:"type"`
	State      string   `json:"dataState"`
	Limit      int      `json:"rowLimit"`
	Start      int      `json:"startRow"`
}

// search asks for all rows of a period. The answer is complete or an error, so
// a failure on the second page never leaves half of a day.
func (a *Account) search(ctx context.Context, property string, from, to time.Time, dimensions ...string) ([]SearchRow, error) {
	question := searchQuestion{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Dimensions: dimensions, Type: "web", State: "final", Limit: searchRows}
	address := a.endpoints.Search + "/sites/" + url.PathEscape(property) + "/searchAnalytics/query"
	var all []SearchRow
	for {
		var answer struct {
			Rows []struct {
				Keys        []string `json:"keys"`
				Clicks      float64  `json:"clicks"`
				Impressions float64  `json:"impressions"`
				Position    float64  `json:"position"`
			} `json:"rows"`
		}
		if err := a.ask(ctx, http.MethodPost, address, question, &answer); err != nil {
			return nil, err
		}
		for _, row := range answer.Rows {
			if len(row.Keys) != len(dimensions) {
				return nil, &Error{Kind: Answer, Message: "a row without its keys"}
			}
			all = append(all, SearchRow{row.Keys, whole(row.Clicks), whole(row.Impressions), float32(row.Position)})
		}
		if len(answer.Rows) < searchRows {
			return all, nil
		}
		question.Start += searchRows
	}
}

func whole(number float64) int32 {
	return int32(min(max(math.Round(number), 0), math.MaxInt32))
}

// SearchDays gives the totals of every final day. The last two or three days
// are not final yet, so they are missing.
func (a *Account) SearchDays(ctx context.Context, property string, from, to time.Time) ([]SearchRow, error) {
	return a.search(ctx, property, from, to, "date")
}

// SearchPages gives every page of one day.
func (a *Account) SearchPages(ctx context.Context, property string, day time.Time) ([]SearchRow, error) {
	return a.search(ctx, property, day, day, "page")
}

// BrandClicks gives the clicks that came with the name of the company, by
// page. Google decides which searches are about the brand.
func (a *Account) BrandClicks(ctx context.Context, property string, day time.Time) (map[string]int32, error) {
	rows, err := a.search(ctx, property, day, day, "page", "brandedClassification")
	if err != nil {
		return nil, err
	}
	brand := map[string]int32{}
	for _, row := range rows {
		if row.Keys[1] == "BRANDED" {
			brand[row.Keys[0]] += row.Clicks
		} else if _, there := brand[row.Keys[0]]; !there {
			brand[row.Keys[0]] = 0
		}
	}
	return brand, nil
}

// SplitsBrand says whether Google tells brand clicks apart for this property.
// It does so only for sites with enough searches.
func (a *Account) SplitsBrand(ctx context.Context, property string, from, to time.Time) (bool, error) {
	if from.Before(BrandSince) {
		from = BrandSince
	}
	if to.Before(from) {
		return false, nil
	}
	rows, err := a.search(ctx, property, from, to, "brandedClassification")
	if err != nil {
		if kind := KindOf(err); kind == Answer {
			return false, nil // a property without this dimension answers with an error
		}
		return false, err
	}
	return slices.ContainsFunc(rows, func(row SearchRow) bool { return row.Keys[0] == "BRANDED" || row.Keys[0] == "NON_BRANDED" }), nil
}
