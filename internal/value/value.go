// Package value turns clicks and orders into two answers: how much a page
// brings from Google in an ordinary month, and which fix comes first.
package value

import (
	"cmp"
	"math"
	"slices"
)

// PriorOrders is how many average orders of its section a page gets on top of
// its own data. Without them, one lucky order on 12 clicks would make a page
// look like the best one of the shop. In a simulation of a shop with 2,000
// pages and 600 orders a year, three orders gave the smallest error.
const PriorOrders = 3

// DaysInMonth keeps months of any length comparable.
const DaysInMonth = 30

// Total is what one page did in the period.
type Total struct {
	Page    int32
	Section string
	Clicks  int64 // clicks from Google in the period
	Recent  int64 // clicks in the last 30 days of the period
	Orders  int64
	Cents   int64
}

// Worth is a page with its value.
type Worth struct {
	Total
	SectionOrder  float64 // A: the average order of the section, in cents
	SectionClicks float64 // K: how many clicks one order takes there
	PerClick      float64 // smoothed revenue of one click, in cents
	UsualMonth    float64 // clicks in an ordinary month
	Month         float64 // value of the page in a month, in cents
}

// Result is the value of all pages of a site, the most valuable first.
type Result struct {
	Pages []Worth
	Month float64 // of all pages together, in cents
	// ByMoney is false while there is not a single order. Then every click
	// counts the same, and Month is a number of clicks.
	ByMoney        bool
	AverageOrder   float64 // of the whole site, in cents
	ClicksPerOrder float64
}

type sums struct{ clicks, orders, cents float64 }

func (s *sums) add(t Total) {
	s.clicks += float64(t.Clicks)
	s.orders += float64(t.Orders)
	s.cents += float64(t.Cents)
}

// Pages finds the value of every page over a period of the given length:
//
//	value = (R + 3A) / (C + 3K) × M
//
// R and C are the revenue and the clicks of the page. A is the average order of
// its section, and K is how many clicks one order takes there. A section leans
// on the whole site in the same way. M is an ordinary month in clicks: the last
// month or the average one, whichever is larger, so that a page which fell out
// of Google keeps the value it had before.
func Pages(totals []Total, days int) Result {
	var site sums
	sections := map[string]*sums{}
	for _, t := range totals {
		site.add(t)
		if sections[t.Section] == nil {
			sections[t.Section] = &sums{}
		}
		sections[t.Section].add(t)
	}
	r := Result{Pages: make([]Worth, 0, len(totals)), ByMoney: site.orders > 0 && site.cents > 0}
	if r.ByMoney {
		r.AverageOrder, r.ClicksPerOrder = site.cents/site.orders, site.clicks/site.orders
	}
	for _, t := range totals {
		w := Worth{Total: t, PerClick: 1, UsualMonth: usualMonth(t, days)}
		if r.ByMoney {
			s := sections[t.Section]
			w.SectionOrder = (s.cents + PriorOrders*r.AverageOrder) / (s.orders + PriorOrders)
			w.SectionClicks = (s.clicks + PriorOrders*r.ClicksPerOrder) / (s.orders + PriorOrders)
			w.PerClick = 0
			if all := float64(t.Clicks) + PriorOrders*w.SectionClicks; all > 0 {
				// Refunds can exceed the sales of a page, but a click is never worth less than nothing.
				w.PerClick = max(0, (float64(t.Cents)+PriorOrders*w.SectionOrder)/all)
			}
		}
		w.Month = w.PerClick * w.UsualMonth
		r.Month += w.Month
		r.Pages = append(r.Pages, w)
	}
	slices.SortStableFunc(r.Pages, func(a, b Worth) int {
		return cmp.Or(cmp.Compare(b.Month, a.Month), cmp.Compare(b.Clicks, a.Clicks), cmp.Compare(a.Page, b.Page))
	})
	return r
}

func usualMonth(t Total, days int) float64 {
	if days < DaysInMonth {
		// A few days are all there is, so they stand for the month.
		return float64(t.Clicks) / float64(max(days, 1)) * DaysInMonth
	}
	return max(float64(t.Recent), float64(t.Clicks)/float64(days)*DaysInMonth)
}

// Fix is a problem from SEO Auditor with the money behind it.
type Fix struct {
	Weight    float64 // how bad the problem is, by SEO Auditor
	Points    float64 // what SEO Auditor gives: the weight × the share of pages
	WholeSite bool    // the problem has no pages of its own, such as a missing robots.txt
	Affected  []int32 // pages with the problem that have data

	Month        float64 // value of the affected pages in a month
	UsualMonth   float64 // their clicks in an ordinary month
	Share        float64 // their share of the value of the site
	MoneyPoints  float64 // the weight × the share of money
	PlaceByMoney int
	PlaceByPages int
}

// Rank gives every fix its points by money and both places. SEO Auditor counts
// the share of pages, so a page with half of the sales weighs there as much as
// an empty one. Here the share of money takes that place.
func Rank(fixes []*Fix, r Result) {
	pages := make(map[int32]*Worth, len(r.Pages))
	for i := range r.Pages {
		pages[r.Pages[i].Page] = &r.Pages[i]
	}
	for _, f := range fixes {
		f.Month, f.UsualMonth = 0, 0
		seen := map[int32]bool{}
		for _, id := range f.Affected {
			if w := pages[id]; w != nil && !seen[id] {
				seen[id] = true
				f.Month += w.Month
				f.UsualMonth += w.UsualMonth
			}
		}
		f.Share = 0
		if r.Month > 0 {
			f.Share = f.Month / r.Month
		}
		f.MoneyPoints = f.Weight * f.Share
		if f.WholeSite {
			f.MoneyPoints = f.Points
		}
	}
	places := func(points func(*Fix) float64, set func(*Fix, int)) {
		sorted := slices.Clone(fixes)
		slices.SortStableFunc(sorted, func(a, b *Fix) int {
			return cmp.Or(cmp.Compare(points(b), points(a)), cmp.Compare(b.Weight, a.Weight), cmp.Compare(b.Points, a.Points))
		})
		for i, f := range sorted {
			set(f, i+1)
		}
	}
	places(func(f *Fix) float64 { return f.Points }, func(f *Fix, place int) { f.PlaceByPages = place })
	places(func(f *Fix) float64 { return f.MoneyPoints }, func(f *Fix, place int) { f.PlaceByMoney = place })
}

// Drop says whether orders fell more than chance explains. Both periods must
// have the same length. If nothing changed, each order is as likely to land in
// one period as in the other, so the answer is yes when such a split or a worse
// one happens in less than 1% of comparisons: 20 orders have to become 7.
func Drop(before, after int64) bool {
	if before <= after || before <= 0 || after < 0 {
		return false
	}
	return halves(before+after, after) < 0.01
}

// NoticeableFrom is the largest number of orders that would count as a drop
// after the given one, or -1 if even zero would not.
func NoticeableFrom(before int64) int64 {
	low, high := int64(-1), before
	for high-low > 1 {
		middle := (low + high) / 2
		if Drop(before, middle) {
			low = middle
		} else {
			high = middle
		}
	}
	return low
}

// halves is the probability that at most k of n coins show heads.
func halves(n, k int64) float64 {
	gamma := func(x int64) float64 { v, _ := math.Lgamma(float64(x) + 1); return v }
	term := math.Exp(gamma(n) - gamma(k) - gamma(n-k) - float64(n)*math.Ln2)
	sum := term
	for i := k; i > 0 && term > sum*1e-12; i-- {
		term *= float64(i) / float64(n-i+1)
		sum += term
	}
	return sum
}
