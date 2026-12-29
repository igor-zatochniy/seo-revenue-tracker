package value

import (
	"cmp"
	"maps"
	"math"
	"slices"
)

// Search Console keeps 16 months, and 17 periods of four weeks fit into them.
// Every period has each day of the week four times.
const (
	Periods = 17
	yearAgo = 13 // periods in 52 weeks
	// LeastClicks is what a page should get in four weeks to be judged at all.
	LeastClicks = 50
)

// The rule was chosen in a simulation of shops with 300 and 2,000 pages, whose
// clicks usually change by 8–15% between periods. It raises a false alarm once
// in four months or less often, also after New Year and when the whole market
// falls. Of valuable pages, it finds nearly all that lose 95% of clicks, three
// out of four or more that lose 60%, and one out of three or more that lose 40%.
const (
	leastDrop  = 0.2    // a smaller fall is not worth a look, even if it is real
	leastValue = 0.0025 // of the value of the site
	certainty  = 2.6    // how many usual changes away from the expected

	unknownSwing = 0.02 // the square of 14%, while too few pages have a history
)

// History is the clicks of one page by periods of four weeks, the latest first.
type History struct {
	Page     int32
	PerClick float64 // in cents
	Clicks   [Periods]int64
}

// ClickDrop is a page that got fewer clicks than it was to expect.
type ClickDrop struct {
	Page     int32
	Now      int64   // in the last four weeks
	Expected float64 // as many as usual, with the rest of the site in mind
	Usual    int     // the earlier period that the expectation comes from
	Swing    float64 // how much the clicks usually change: 0.12 is 12%
	Lost     float64 // what the missing clicks usually bring, in cents
}

// Share is the missing part of the expected clicks.
func (d ClickDrop) Share() float64 { return 1 - float64(d.Now)/d.Expected }

// ClickDrops compares the last four weeks of every page with what was to be
// expected, and does the same with the whole site. Clicks change all the time,
// so a fall has to be larger than the usual changes of that very page. Site has
// the clicks of all pages together, full tells which periods have all days, and
// month is the value of the site. The most expensive drops come first.
func ClickDrops(pages []History, site [Periods]int64, full [Periods]bool, month float64) ([]ClickDrop, *ClickDrop) {
	if !full[0] || !full[1] {
		return nil, nil
	}
	own := make([]swing, len(pages))
	var known []float64
	for i, p := range pages {
		own[i] = usualSwing(p.Clicks, without(site, p.Clicks), full)
		if own[i].periods >= 6 {
			known = append(known, own[i].square)
		}
	}
	typical := unknownSwing
	if len(known) >= 10 {
		slices.Sort(known)
		typical = known[len(known)/2]
	}
	// The rest of the site is the measure for a page. Pages that fell leave it,
	// or two large ones would excuse each other.
	fallen := map[int32]ClickDrop{}
	for found := -1; found < len(fallen); {
		found = len(fallen)
		calm := site
		for _, p := range pages {
			if _, fell := fallen[p.Page]; fell {
				calm = without(calm, p.Clicks)
			}
		}
		for i, p := range pages {
			rest := calm
			if _, fell := fallen[p.Page]; !fell {
				rest = without(calm, p.Clicks)
			}
			if d, fell := drop(p, rest, full, own[i], typical); fell && d.Lost > 0 && d.Lost >= leastValue*month {
				fallen[p.Page] = d
			}
		}
	}
	drops := slices.SortedFunc(maps.Values(fallen), func(a, b ClickDrop) int {
		return cmp.Or(cmp.Compare(b.Lost, a.Lost), cmp.Compare(a.Page, b.Page))
	})
	var alone [Periods]int64 // nothing explains a change of the whole site
	if d, fell := drop(History{Clicks: site}, alone, full, usualSwing(site, alone, full), unknownSwing); fell {
		return drops, &d
	}
	return drops, nil
}

func without(site, page [Periods]int64) [Periods]int64 {
	for period := range site {
		site[period] -= page[period]
	}
	return site
}

func drop(p History, rest [Periods]int64, full [Periods]bool, own swing, typical float64) (ClickDrop, bool) {
	expected, usual := expect(p.Clicks, rest, full, 0)
	d := ClickDrop{Page: p.Page, Now: p.Clicks[0], Expected: expected, Usual: usual}
	if usual == 0 || expected < LeastClicks || float64(d.Now) > expected*(1-leastDrop) {
		return d, false
	}
	// A few periods say little about a page, so it leans on the other ones.
	const lean = 4
	n := float64(own.periods)
	square := max((own.square*n+typical*lean)/(n+lean), 0.0025)
	d.Swing = math.Expm1(math.Sqrt(square))
	d.Lost = (expected - float64(d.Now)) * p.PerClick
	change := math.Log(expected / max(float64(d.Now), 0.5))
	return d, change >= certainty*math.Sqrt(square+chance(float64(d.Now), expected))
}

// expect says how many clicks a period should have had by the three periods
// before it, and which of them gave the answer: the middle one, so that a
// single unusual month does not decide. The result is 0 without such periods.
func expect(clicks, rest [Periods]int64, full [Periods]bool, period int) (float64, int) {
	type guess struct {
		clicks float64
		period int
	}
	var guesses []guess
	for before := period + 1; before <= period+3 && before < Periods; before++ {
		if !full[before] {
			continue
		}
		// The rest of the site shows the season and the updates of Google. A
		// hundred clicks on top keep a tiny rest from deciding anything.
		change := float64(rest[period]+100) / float64(rest[before]+100)
		if period == 0 {
			change = min(change, 1) // the growth of others is not a duty
			// Some pages have a season of their own: sandals, gifts.
			if last := yearAgo + before; last < Periods && full[yearAgo] && full[last] && clicks[last] >= 100 {
				change = min(change, float64(clicks[yearAgo])/float64(clicks[last]))
			}
		}
		guesses = append(guesses, guess{float64(clicks[before]) * change, before})
	}
	if len(guesses) == 0 {
		return 0, 0
	}
	slices.SortStableFunc(guesses, func(a, b guess) int { return cmp.Compare(a.clicks, b.clicks) })
	middle := guesses[(len(guesses)-1)/2]
	return middle.clicks, middle.period
}

// swing is how much clicks change from period to period beyond pure chance: the
// square of the standard deviation of the logarithm.
type swing struct {
	square  float64
	periods int // that it was measured on
}

func usualSwing(clicks, rest [Periods]int64, full [Periods]bool) swing {
	var changes []float64
	noise := 0.0
	for period := 1; period <= yearAgo; period++ {
		expected, usual := expect(clicks, rest, full, period)
		if usual == 0 || !full[period] || expected < 20 {
			continue
		}
		now := float64(clicks[period])
		changes = append(changes, math.Abs(math.Log((now+0.5)/(expected+0.5))))
		noise += chance(now, expected)
	}
	if len(changes) == 0 {
		return swing{}
	}
	slices.Sort(changes)
	// The middle change does not notice one or two real falls in the past.
	middle := (changes[(len(changes)-1)/2] + changes[len(changes)/2]) / 2 * 1.4826
	return swing{max(middle*middle-noise/float64(len(changes)), 0), len(changes)}
}

// chance is the part of a change that comes from counting single clicks. The
// middle of three periods is about twice as steady as one of them.
func chance(now, expected float64) float64 { return 1/max(now, 5) + 0.5/expected }
