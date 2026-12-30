package web

import (
	"strconv"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// The methods below serve single templates.

type chartTable struct {
	Page  summaryPage
	Chart *Chart
}

// With gives the table of a chart the words of the page.
func (p summaryPage) With(c *Chart) chartTable { return chartTable{p, c} }

// Width is a share as a width.
func (n numbers) Width(part float64) string { return share(100 * max(0, min(1, part))) }

// OfTop is a value against the most valuable page.
func (n numbers) OfTop(month float64) string {
	if len(n.Pages) == 0 || n.Pages[0].Month <= 0 {
		return "0%"
	}
	return n.Width(month / n.Pages[0].Month)
}

// Units is a value in whole units of money or in clicks, for the moving number.
func (n numbers) Units(month float64) int64 {
	if n.Value.ByMoney {
		month /= 100
	}
	return whole(month)
}

// OfFirst is the weight of a fix against the first one.
func (p fixesPage) OfFirst(f fixLine) string {
	first := p.PointsOf(p.List[0])
	if first <= 0 {
		return "0%"
	}
	return p.Width(max(0.01, p.PointsOf(f)/first))
}

// Hot marks the fix that is the first by money, in either order.
func (f fixLine) Hot(byPages bool) bool {
	if byPages {
		return f.Other == 1
	}
	return f.Place == 1
}

// ScoreText writes the score of an audit: 94.6.
func (n numbers) ScoreText(score *float32) string { return decimal(n.Lang, float64(*score), 1) }

// PointsOf are the points in the chosen order.
func (p fixesPage) PointsOf(f fixLine) float64 {
	if p.ByPages {
		return f.Fix.Fix.Points
	}
	return f.MoneyPoints
}

// PageShare is the share of pages that SEO Auditor multiplies the weight by.
func (p fixesPage) PageShare(f fixLine) float64 {
	if f.Fix.Fix.Weight == 0 {
		return 0
	}
	return f.Fix.Fix.Points / f.Fix.Fix.Weight
}

// Plain is a sum for an input field.
func (p checkPage) Plain(cents int64) string {
	if cents%100 == 0 {
		return strconv.FormatInt(cents/100, 10)
	}
	return strconv.FormatFloat(float64(cents)/100, 'f', 2, 64)
}

// ClicksTotal are the clicks of the whole property in Search Console. For a
// company, the total by days is not read, so the pages stand for it.
func (p checkPage) ClicksTotal() int64 {
	if p.Total.Clicks > 0 {
		return p.Total.Clicks
	}
	return p.WithClicks.Clicks
}

// Moment is a day with the time on the clock of this computer.
func (v view) Moment(t *time.Time) string {
	if t == nil {
		return "—"
	}
	return day(v.Lang, t.Local(), false) + ", " + t.Local().Format("15:04")
}

// Both are the two groups of the table: the earlier and the later one.
func (p leadsPage) Both() []bool { return []bool{false, true} }

const fewRows = 20

// Few keeps a long list of bad rows short.
func (p previewPage) Few(rows []crm.Rejected) []crm.Rejected { return rows[:min(fewRows, len(rows))] }

// First keeps a long list of conflicts short.
func (p previewPage) First(rows []store.Conflict) []store.Conflict {
	return rows[:min(fewRows, len(rows))]
}

// List joins names of columns.
func (p previewPage) List(names []string) string { return strings.Join(names, ", ") }

// In writes a sum in the currency of the payment.
func (p previewPage) In(currency string, cents int64) string {
	if cents%100 != 0 {
		return money(p.Lang, currency, float64(cents), 2)
	}
	return money(p.Lang, currency, float64(cents), 0)
}

// Windows are the choices of the time to pay.
func (p settingsPage) Windows() []int { return []int{30, 60, 90} }
