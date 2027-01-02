package web

import (
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// The report for a client: what Google brings, what to fix in the order of
// revenue, and who wrote it. The browser saves it as a PDF.

const (
	clientFixes = 10
	clientPages = 3
	longestName = 120
)

type clientPage struct {
	summaryPage
	Author  local.Author
	CanSign bool
	Date    string
	Lines   []clientLine
	Total   float64 // of the lines together, every page once
	Rest    int     // fixes that weigh less and are not in the report
}

// clientLine is a fix with the money that the fixes above it have not named.
// A client adds the sums up, and a page with two problems must not pay twice.
type clientLine struct {
	fixLine
	report.Own
}

// New is the number of pages that the fixes above have not named.
func (l clientLine) New() int { return max(0, l.Of()-l.Named) }

// Counted says that the money of the fix is in the lines above. Its other pages,
// if there are any, have no visitors from Google and bring nothing.
func (l clientLine) Counted() bool { return l.Named > 0 && (l.New() == 0 || l.Own.Month == 0) }

func (s *server) client(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "client")
	if err != nil {
		return err
	}
	p := clientPage{summaryPage: summaryPage{numbers: n, Client: true}, Date: n.Day(s.now())}
	if s.Settings != nil {
		p.Author, p.CanSign = s.Settings.Settings().Author, true
	}
	switch {
	case n.CRM():
		err = s.companySummary(r, &p.summaryPage)
	case !n.Period.Empty():
		s.shopSummary(&p.summaryPage)
	}
	if err != nil {
		return err
	}
	// Nobody comes from Google to the pages of the fixes without points.
	fixes := slices.DeleteFunc(slices.Clone(n.Fixes), func(fix *report.Fix) bool { return fix.MoneyPoints <= 0 })
	shown := fixes[:min(clientFixes, len(fixes))]
	p.Rest = len(fixes) - len(shown)
	unit := 1.0 // the sums are shown in whole clicks or in whole money, and the total has to agree with them
	if n.Value.ByMoney {
		unit = 100
	}
	for i, own := range n.Owns(shown) {
		own.Month = math.Round(own.Month/unit) * unit
		p.Lines = append(p.Lines, clientLine{n.line(shown[i], clientPages), own})
		p.Total += own.Month
	}
	s.show(w, r, http.StatusOK, "client", p)
	return nil
}

// sign keeps the name and the contact for all reports.
func (s *server) sign(w http.ResponseWriter, r *http.Request, v view) error {
	if s.Settings == nil {
		return store.ErrNotFound
	}
	field := func(name string) string {
		text := []rune(strings.Join(strings.Fields(r.FormValue(name)), " "))
		return string(text[:min(longestName, len(text))])
	}
	author := local.Author{Name: field("name"), Contact: field("contact")}
	if err := s.Settings.Change(func(settings *local.Settings) { settings.Author = author }); err != nil {
		return err
	}
	back(w, r, at(v.Site, "report"), "done", "saved")
	return nil
}

// Title is the name of the report.
func (p clientPage) Title() string {
	switch {
	case len(p.Lines) == 0:
		return p.T("paper title plain")
	case p.Value.ByMoney:
		return p.T("paper title", p.N(len(p.Lines), "fix"))
	}
	return p.T("paper title clicks", p.N(len(p.Lines), "fix"))
}

// Signed says whether there is somebody to write to.
func (p clientPage) Signed() bool { return p.Author != local.Author{} }

// Contacts are the last line of the report.
func (p clientPage) Contacts() string {
	return strings.Trim(p.Author.Name+", "+p.Author.Contact, ", ")
}

// Happened says what Google shows about a page that lost clicks, without the
// advice where to look.
func (p clientPage) Happened(d *report.ClickDrop) string {
	switch {
	case d.Fix != nil:
		return p.Kind(d.Fix.Kind, d.Fix.Title)
	case d.Why == report.Lower:
		return p.T("paper lower", p.One(*d.Usual.Position), p.One(*d.Now.Position))
	}
	return p.T("paper " + string(d.Why))
}

// Sentence ends a short advice with a full stop.
func (v view) Sentence(text string) string {
	if text == "" || strings.HasSuffix(text, ".") {
		return text
	}
	return text + "."
}

// Sources are where the numbers come from.
func (p clientPage) Sources() string {
	sources := []string{p.T("source search_console")}
	switch {
	case p.CRM():
		sources = append(sources, p.T("source crm"))
	case p.Site.Analytics != "":
		sources = append(sources, p.T("source analytics"))
	}
	if p.Audit != nil {
		sources = append(sources, p.T("paper audit", p.Day(p.Audit.Audited)))
	}
	return strings.Join(sources, ", ")
}

// Advice is what to do about a problem and why. The audit brings its own words,
// but only in Ukrainian, so a problem that is not here goes without advice in
// English.
func (v view) Advice(f *report.Fix) [2]string {
	if v.Lang == ukrainian {
		return [2]string{f.Action, f.Reason}
	}
	return advice[f.Kind]
}
