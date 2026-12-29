package value

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func allFull() (full [Periods]bool) {
	for i := range full {
		full[i] = true
	}
	return full
}

// steady are pages with the same clicks in every period.
func steady(clicks ...int64) (pages []History, site [Periods]int64) {
	for i, n := range clicks {
		p := History{Page: int32(i + 1), PerClick: 10}
		for period := range p.Clicks {
			p.Clicks[period] = n
		}
		pages = append(pages, p)
	}
	return pages, total(pages)
}

func total(pages []History) (site [Periods]int64) {
	for _, p := range pages {
		for period, n := range p.Clicks {
			site[period] += n
		}
	}
	return site
}

func numbersOf(drops []ClickDrop) (list []int32) {
	for _, d := range drops {
		list = append(list, d.Page)
	}
	return list
}

func TestClickDrops(t *testing.T) {
	pages, _ := steady(1000, 1000, 1000, 1000, 60, 40)
	pages[1].Clicks[0] = 300 // a real fall
	pages[2].Clicks[0] = 850 // less than a fifth
	pages[3].Clicks[0] = 0   // gone
	pages[4].Clicks[0] = 40  // 40 after 60 is chance
	pages[5].Clicks[0] = 0   // too few clicks to judge
	drops, site := ClickDrops(pages, total(pages), allFull(), 40_000)
	if got := numbersOf(drops); !slices.Equal(got, []int32{4, 2}) {
		t.Fatalf("pages %v", got)
	}
	if d := drops[0]; d.Now != 0 || math.Abs(d.Expected-1000) > 100 || d.Share() != 1 || math.Abs(d.Lost-10*d.Expected) > 1e-6 || d.Usual == 0 {
		t.Errorf("%+v", d)
	}
	// Two large pages that fell do not excuse each other.
	if d := drops[1]; math.Abs(d.Expected-drops[0].Expected) > 1 {
		t.Errorf("%+v", d)
	}
	// Both pages take most of 1,900 missing clicks away from 4,100 of the site.
	if site == nil || site.Now != 2190 || site.Expected != 4100 {
		t.Errorf("site %+v", site)
	}
	// The same fall on a page worth nothing is not on the list.
	pages[3].PerClick = 0.01
	if drops, _ := ClickDrops(pages, total(pages), allFull(), 40_000); !slices.Equal(numbersOf(drops), []int32{2}) {
		t.Errorf("pages %v", numbersOf(drops))
	}
}

func TestFallOfTheWholeSiteIsNotAFallOfEveryPage(t *testing.T) {
	pages, _ := steady(1000, 800, 700, 600, 500)
	for i := range pages {
		pages[i].Clicks[0] = pages[i].Clicks[0] * 6 / 10
	}
	drops, site := ClickDrops(pages, total(pages), allFull(), 40_000)
	if len(drops) != 0 || site == nil || math.Abs(site.Share()-0.4) > 1e-9 {
		t.Errorf("%v, site %+v", numbersOf(drops), site)
	}
	// A year ago it was the same, so this is the season.
	for i := range pages {
		pages[i].Clicks[yearAgo] = pages[i].Clicks[0]
	}
	if drops, site := ClickDrops(pages, total(pages), allFull(), 40_000); len(drops) != 0 || site != nil {
		t.Errorf("%v, site %+v", numbersOf(drops), site)
	}
}

func TestSeasonOfOnePage(t *testing.T) {
	pages, _ := steady(1000, 3000)
	pages[0].Clicks[0], pages[0].Clicks[yearAgo] = 400, 420
	if drops, _ := ClickDrops(pages, total(pages), allFull(), 40_000); len(drops) != 0 {
		t.Errorf("sandals in autumn: %+v", drops)
	}
}

// A page whose clicks jump all the time has to fall further than a calm one.
func TestRestlessPage(t *testing.T) {
	pages, _ := steady(1000, 1000, 5000)
	for period := range pages[0].Clicks {
		pages[0].Clicks[period] = []int64{700, 1300, 1000, 1500}[period%4]
	}
	pages[0].Clicks[0], pages[1].Clicks[0] = 550, 550
	drops, _ := ClickDrops(pages, total(pages), allFull(), 40_000)
	if got := numbersOf(drops); !slices.Equal(got, []int32{2}) {
		t.Errorf("pages %v", got)
	}
}

func TestDropsNeedWholePeriods(t *testing.T) {
	pages, _ := steady(1000, 1000)
	pages[0].Clicks[0] = 100
	full := allFull()
	full[0] = false
	if drops, site := ClickDrops(pages, total(pages), full, 40_000); drops != nil || site != nil {
		t.Error("four weeks are not over yet")
	}
	// Eight weeks are enough to begin.
	full = [Periods]bool{true, true}
	if drops, _ := ClickDrops(pages, total(pages), full, 40_000); !slices.Equal(numbersOf(drops), []int32{1}) || drops[0].Usual != 1 {
		t.Errorf("%+v", drops)
	}
	if drops, site := ClickDrops(nil, [Periods]int64{}, allFull(), 0); drops != nil || site != nil {
		t.Error("a site without clicks")
	}
}

// The rule on made-up shops: how often it is wrong and how much it finds.
func TestClickDropsInASimulation(t *testing.T) {
	const pagesInShop, clicksInShop, shops, wobble = 300, 8000, 120, 0.15
	r := rand.New(rand.NewPCG(3, 14))
	poisson := func(mean float64) int64 {
		if mean > 50 {
			return max(0, int64(math.Round(mean+math.Sqrt(mean)*r.NormFloat64())))
		}
		n, limit, product := int64(0), math.Exp(-mean), r.Float64()
		for product > limit {
			product *= r.Float64()
			n++
		}
		return n
	}
	// The chosen pages lose a part of their clicks in the last period.
	shop := func(lost float64, season func(period int) float64) (list []History, month float64, hit map[int32]bool) {
		base := make([]float64, pagesInShop)
		sum := 0.0
		for i := range base {
			base[i] = math.Pow(r.Float64(), -1/1.1) - 0.98
			sum += base[i]
		}
		slices.SortFunc(base, func(a, b float64) int { return int(math.Copysign(1, b-a)) })
		hit = map[int32]bool{}
		for i := range base {
			p := History{Page: int32(i + 1), PerClick: math.Exp(r.NormFloat64() / 2)}
			if lost > 0 && i < 100 && r.Float64() < 0.06 {
				hit[p.Page] = true
			}
			level, restless := 0.0, wobble*math.Exp(0.4*r.NormFloat64())
			for period := Periods - 1; period >= 0; period-- {
				level = 0.8*level + restless*r.NormFloat64()
				mean := base[i] / sum * clicksInShop * math.Exp(level) * season(period)
				if period == 0 && hit[p.Page] {
					mean *= 1 - lost
				}
				p.Clicks[period] = poisson(mean)
				if period > 0 && period <= 13 {
					month += float64(p.Clicks[period]) * p.PerClick / 13
				}
			}
			list = append(list, p)
		}
		return list, month, hit
	}
	calm := func(int) float64 { return 1 }
	newYear := func(period int) float64 {
		if period == 0 || period == yearAgo {
			return 0.7
		}
		return 1
	}
	firstFall := func(period int) float64 {
		if period == 0 {
			return 0.7
		}
		return 1
	}
	for _, c := range []struct {
		name   string
		season func(int) float64
	}{{"calm", calm}, {"New Year", newYear}, {"the market fell", firstFall}} {
		wrong := 0
		for range shops {
			list, month, _ := shop(0, c.season)
			drops, _ := ClickDrops(list, total(list), allFull(), month)
			wrong += len(drops)
		}
		perMonth := float64(wrong) / shops
		t.Logf("%s: %.2f false alarms a month", c.name, perMonth)
		if perMonth > 0.35 {
			t.Errorf("%s: %.2f false alarms a month", c.name, perMonth)
		}
	}
	for _, c := range []struct{ lost, want float64 }{{0.4, 0.2}, {0.6, 0.65}, {0.95, 0.97}} {
		found, all := 0, 0
		for range shops {
			list, month, hit := shop(c.lost, calm)
			drops, _ := ClickDrops(list, total(list), allFull(), month)
			for _, p := range list {
				if hit[p.Page] && p.Clicks[2] >= 100 && float64(p.Clicks[2])*p.PerClick >= 0.01*month {
					if all++; slices.Contains(numbersOf(drops), p.Page) {
						found++
					}
				}
			}
		}
		share := float64(found) / float64(all)
		t.Logf("lost %.0f%% of clicks: found %.2f of %d", 100*c.lost, share, all)
		if share < c.want {
			t.Errorf("lost %.0f%% of clicks: found only %.2f", 100*c.lost, share)
		}
	}
}
