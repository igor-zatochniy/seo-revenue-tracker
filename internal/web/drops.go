package web

import (
	"math"
	"net/url"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

// The methods below serve the pages that lost clicks.

const (
	firstDrops = 5
	mostDrops  = 50
)

type dropRows struct {
	numbers
	Rows []*report.ClickDrop
}

// DropRows gives the most expensive drops or, for a list that opens, the rest.
func (n numbers) DropRows(rest bool) *dropRows {
	edge := min(firstDrops, len(n.Drops))
	if !rest {
		return &dropRows{n, n.Drops[:edge]}
	}
	if edge == len(n.Drops) {
		return nil
	}
	return &dropRows{n, n.Drops[edge:min(mostDrops, len(n.Drops))]}
}

// ClicksDates are the four weeks in which clicks are compared.
func (n numbers) ClicksDates() string { return n.Between(n.ClicksPeriod) }

func (v view) round(share float64) string { return v.Num(math.Round(100*share)) + "%" }

// Change is how much the clicks of a page fell: −48%.
func (v view) Change(d *report.ClickDrop) string { return "−" + v.round(d.Share()) }

// Hatches are the fills of what is missing or not over yet.
func (v view) Hatches() []string { return []string{"gone", "part", "band"} }

// Swing is the usual change of clicks: 12%.
func (v view) Swing(share float64) string { return v.round(share) }

// WholeSite says that all pages together lost clicks.
func (n numbers) WholeSite(d *value.ClickDrop) string {
	return n.T("site dropped", n.N(d.Now, "click"), n.Num(d.Expected), n.Swing(d.Swing))
}

type look struct{ Text, Link string }

// Look says where to look first: at a problem from the audit that closes the
// page, or at what Google itself shows.
func (n numbers) Look(d *report.ClickDrop) look {
	if d.Fix != nil {
		return look{n.T("source auditor") + ": " + n.Kind(d.Fix.Kind, d.Fix.Title), at(n.Site, "fixes") + "#" + url.PathEscape(d.Fix.Code)}
	}
	if d.Why == report.Lower {
		return look{n.T("why lower", n.One(*d.Usual.Position), n.One(*d.Now.Position)), ""}
	}
	return look{n.T("why " + string(d.Why)), ""}
}

type dropWeeks struct {
	Dates string
	Note  string
	store.ClickPeriod
}

// DropWeeks are the usual four weeks of a page and the latest ones.
func (n numbers) DropWeeks(d *report.ClickDrop) []dropWeeks {
	usual, back := n.ClicksPeriod, -n.ClicksPeriod.Days()*d.ClickDrop.Usual
	usual.From, usual.To = usual.From.AddDate(0, 0, back), usual.To.AddDate(0, 0, back)
	return []dropWeeks{{n.Between(usual), n.T("drop usual"), d.Usual}, {n.ClicksDates(), "", d.Now}}
}
