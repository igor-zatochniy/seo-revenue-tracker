package google

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Notes that GA4 adds to a report about the quality of its numbers.
const (
	Sampled    = "sampled"    // counted from a part of the visits
	Hidden     = "hidden"     // small numbers may be left out to protect visitors
	Other      = "other"      // rare pages are merged into "(other)"
	Restricted = "restricted" // this account may not see revenue
	Truncated  = "truncated"  // GA4 no longer has a part of the period
)

const reportRows = 100000

// AnalyticsProperty is a property in GA4.
type AnalyticsProperty struct {
	Name     string // properties/123456
	Title    string
	Account  string
	Currency string // only in AnalyticsDetails
	TimeZone string // only in AnalyticsDetails
}

// AnalyticsProperties lists the GA4 properties that the account may read.
func (a *Account) AnalyticsProperties(ctx context.Context) ([]AnalyticsProperty, error) {
	var found []AnalyticsProperty
	for page := ""; ; {
		var answer struct {
			Accounts []struct {
				Title      string `json:"displayName"`
				Properties []struct {
					Name  string `json:"property"`
					Title string `json:"displayName"`
				} `json:"propertySummaries"`
			} `json:"accountSummaries"`
			Next string `json:"nextPageToken"`
		}
		if err := a.ask(ctx, http.MethodGet, a.endpoints.Admin+"/accountSummaries?"+url.Values{"pageSize": {"200"}, "pageToken": {page}}.Encode(), nil, &answer); err != nil {
			return nil, err
		}
		for _, account := range answer.Accounts {
			for _, p := range account.Properties {
				found = append(found, AnalyticsProperty{Name: p.Name, Title: p.Title, Account: account.Title})
			}
		}
		if page = answer.Next; page == "" {
			return found, nil
		}
	}
}

// AnalyticsDetails gives the currency and the time zone of a property.
func (a *Account) AnalyticsDetails(ctx context.Context, property string) (AnalyticsProperty, error) {
	var answer struct {
		Title    string `json:"displayName"`
		Currency string `json:"currencyCode"`
		TimeZone string `json:"timeZone"`
	}
	if !propertyName.MatchString(property) {
		return AnalyticsProperty{}, &Error{Kind: Answer, Message: "not a GA4 property"}
	}
	err := a.ask(ctx, http.MethodGet, a.endpoints.Admin+"/"+property, nil, &answer)
	return AnalyticsProperty{Name: property, Title: answer.Title, Currency: answer.Currency, TimeZone: answer.TimeZone}, err
}

var propertyName = regexp.MustCompile(`^properties/[0-9]+$`)

type (
	named  map[string]string
	object map[string]any
)

func match(field, kind, value string) object {
	return object{"filter": object{"fieldName": field, "stringFilter": object{"matchType": kind, "value": value}}}
}

// report reads all rows of a GA4 report.
func (a *Account) report(ctx context.Context, property string, from, to time.Time, currency string, dimensions, metrics []string, filters []object) (rows [][]string, notes []string, err error) {
	if !propertyName.MatchString(property) {
		return nil, nil, &Error{Kind: Answer, Message: "not a GA4 property"}
	}
	list := func(names []string) (all []named) {
		for _, name := range names {
			all = append(all, named{"name": name})
		}
		return all
	}
	question := object{"dateRanges": []named{{"startDate": from.Format(time.DateOnly), "endDate": to.Format(time.DateOnly)}},
		"dimensions": list(dimensions), "metrics": list(metrics), "limit": strconv.Itoa(reportRows)}
	if currency != "" {
		question["currencyCode"] = currency
	}
	if len(filters) == 1 {
		question["dimensionFilter"] = filters[0]
	} else if len(filters) > 1 {
		question["dimensionFilter"] = object{"andGroup": object{"expressions": filters}}
	}
	// Without an order, the same row could be on two pages of the answer.
	var order []object
	for _, name := range dimensions {
		order = append(order, object{"dimension": named{"dimensionName": name}})
	}
	question["orderBys"] = order

	type cell struct {
		Value string `json:"value"`
	}
	var expected int
	for {
		var answer struct {
			Rows []struct {
				Dimensions []cell `json:"dimensionValues"`
				Metrics    []cell `json:"metricValues"`
			} `json:"rows"`
			Count    int `json:"rowCount"`
			Metadata struct {
				Other   bool              `json:"dataLossFromOtherRow"`
				Hidden  bool              `json:"subjectToThresholding"`
				Sampled []struct{}        `json:"samplingMetadatas"`
				Schema  schemaRestriction `json:"schemaRestrictionResponse"`
				Cut     []struct{}        `json:"dataTruncationReasons"`
			} `json:"metadata"`
		}
		question["offset"] = strconv.Itoa(len(rows))
		if err := a.ask(ctx, http.MethodPost, a.endpoints.Reports+"/"+property+":runReport", question, &answer); err != nil {
			return nil, nil, err
		}
		// Never replace saved days with part of a paginated report.
		if len(rows) == 0 {
			expected = answer.Count
		}
		if answer.Count != expected || len(rows)+len(answer.Rows) > expected || len(answer.Rows) == 0 && len(rows) < expected {
			return nil, nil, &Error{Kind: Answer, Message: "inconsistent GA4 row count"}
		}
		for name, there := range map[string]bool{Other: answer.Metadata.Other, Hidden: answer.Metadata.Hidden, Sampled: len(answer.Metadata.Sampled) > 0, Restricted: answer.Metadata.Schema.revenue(), Truncated: len(answer.Metadata.Cut) > 0} {
			if there && !slices.Contains(notes, name) {
				notes = append(notes, name)
			}
		}
		for _, row := range answer.Rows {
			if len(row.Dimensions) != len(dimensions) || len(row.Metrics) != len(metrics) {
				return nil, nil, &Error{Kind: Answer, Message: "a row with missing cells"}
			}
			cells := make([]string, 0, len(dimensions)+len(metrics))
			for _, c := range slices.Concat(row.Dimensions, row.Metrics) {
				cells = append(cells, c.Value)
			}
			rows = append(rows, cells)
		}
		if len(rows) == expected {
			slices.Sort(notes)
			return rows, notes, nil
		}
	}
}

type schemaRestriction struct {
	Active []struct {
		Types []string `json:"restrictedMetricTypes"`
	} `json:"activeMetricRestrictions"`
}

func (r schemaRestriction) revenue() bool {
	for _, metric := range r.Active {
		if slices.Contains(metric.Types, "REVENUE_DATA") {
			return true
		}
	}
	return false
}

// Visits is one line of a GA4 report.
type Visits struct {
	Day      time.Time
	Path     string // landing page, as GA4 writes it
	Host     string
	Sessions int32
	Orders   int32
	Cents    int64
}

// Landing says what to ask GA4 for.
type Landing struct {
	Property string
	Currency string
	Site     string // count only this host and its subdomains
	Query    bool   // pages differ by parameters
}

var visitMetrics = []string{"sessions", "ecommercePurchases", "purchaseRevenue"}

func (l Landing) filters(google bool) (all []object) {
	if google {
		all = append(all, match("sessionSourceMedium", "EXACT", "google / organic"))
	}
	if l.Site != "" {
		all = append(all, match("hostName", "FULL_REGEXP", `(.*\.)?`+regexp.QuoteMeta(l.Site)))
	}
	return all
}

// LandingDays gives sessions, purchases, and revenue from Google by day and
// landing page. GA4 counts a direct visit after a search as a search.
func (a *Account) LandingDays(ctx context.Context, l Landing, from, to time.Time) ([]Visits, []string, error) {
	page := "landingPage"
	if l.Query {
		page = "landingPagePlusQueryString"
	}
	rows, notes, err := a.report(ctx, l.Property, from, to, l.Currency, []string{"date", page}, visitMetrics, l.filters(true))
	if err != nil {
		return nil, nil, err
	}
	all := make([]Visits, len(rows))
	for i, row := range rows {
		if all[i], err = visits(row[0], row[2:]); err != nil {
			return nil, nil, err
		}
		all[i].Path = row[1]
	}
	return all, notes, nil
}

// DayTotals gives the same numbers without pages, from Google or from all channels.
func (a *Account) DayTotals(ctx context.Context, l Landing, google bool, from, to time.Time) ([]Visits, error) {
	rows, _, err := a.report(ctx, l.Property, from, to, l.Currency, []string{"date"}, visitMetrics, l.filters(google))
	if err != nil {
		return nil, err
	}
	all := make([]Visits, len(rows))
	for i, row := range rows {
		if all[i], err = visits(row[0], row[1:]); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// Hosts says which hosts a property measures, by sessions.
func (a *Account) Hosts(ctx context.Context, property string, from, to time.Time) ([]Visits, error) {
	rows, _, err := a.report(ctx, property, from, to, "", []string{"hostName"}, []string{"sessions"}, nil)
	if err != nil {
		return nil, err
	}
	var all []Visits
	for _, row := range rows {
		sessions, err := number(row[1])
		if err != nil {
			return nil, err
		}
		all = append(all, Visits{Host: strings.ToLower(row[0]), Sessions: whole(sessions)})
	}
	return all, nil
}

func visits(date string, metrics []string) (Visits, error) {
	day, err := time.Parse("20060102", date)
	if err != nil {
		return Visits{}, &Error{Kind: Answer, Message: "date " + strconv.Quote(date)}
	}
	var values [3]float64
	for i := range values {
		if values[i], err = number(metrics[i]); err != nil {
			return Visits{}, err
		}
	}
	return Visits{Day: day, Sessions: whole(values[0]), Orders: whole(values[1]), Cents: int64(math.Round(values[2] * 100))}, nil
}

func number(text string) (float64, error) {
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, &Error{Kind: Answer, Message: "number " + strconv.Quote(text)}
	}
	return value, nil
}
