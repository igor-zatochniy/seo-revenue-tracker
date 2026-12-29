package web

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/demo"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store/storetest"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/value"
)

func part100(t *testing.T, text string) float64 {
	t.Helper()
	n, err := strconv.ParseFloat(strings.TrimSuffix(text, "%"), 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSplit(t *testing.T) {
	for sum, want := range map[string][]sumPart{
		"$12,800":                {{true, "$"}, {false, "12,800"}},
		"12\u00a0800\u00a0₴":     {{false, "12\u00a0800"}, {true, "\u00a0₴"}},
		"−3000\u00a0$":           {{true, "−"}, {false, "3000"}, {true, "\u00a0$"}},
		"32\u00a0048":            {{false, "32\u00a0048"}},
		"—":                      {{false, "—"}},
		"CHF\u00a01,234,567.80 ": {{true, "CHF\u00a0"}, {false, "1,234,567.80"}, {true, " "}},
	} {
		got := view{}.Split(sum)
		if len(got) != len(want) {
			t.Errorf("%q: %v", sum, got)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: %v, want %v", sum, got, want)
			}
		}
	}
}

func TestGauge(t *testing.T) {
	money := func(cents int64) string { return "$" + strconv.FormatInt(cents/100, 10) }
	g := view{}.gauge(20000, 15000, money, 100, true, "before")
	if g.Now != "75.00%" || g.Gone != "25.00%" || g.Bad != "−$50" || g.Text != "before" || g.From != 200 || g.To != 150 || g.More {
		t.Errorf("a fall: %+v", g)
	}
	g = view{}.gauge(10000, 40000, money, 100, false, "before")
	if g.Now != "25.00%" || g.Gone != "75.00%" || g.Bad != "" || g.Text != "+$300 before" || !g.More {
		t.Errorf("a rise: %+v", g)
	}
	if (view{}).gauge(0, 100, money, 100, false, "") != nil || (view{}).gauge(100, -5, money, 100, false, "") != nil {
		t.Error("nothing to compare with")
	}
}

func TestSpectrum(t *testing.T) {
	page := func(id int32, path string, month float64, drop *report.ClickDrop) *report.Page {
		return &report.Page{PageTotal: store.PageTotal{ID: id, Path: path}, Worth: value.Worth{Month: month}, Drop: drop}
	}
	dark, half := &report.ClickDrop{ClickDrop: value.ClickDrop{Expected: 100}}, &report.ClickDrop{ClickDrop: value.ClickDrop{Expected: 100, Now: 50}}
	half.Now.Clicks = 50
	r := &report.Report{Pages: []*report.Page{page(1, "/", 40000, nil), page(2, "/shoes/leather-ankle-boots/", 30000, dark), page(3, "/shoes/p7/", 20000, half), page(4, "/bags/", 9990, nil), page(5, "/x/", 10, nil)}}
	r.Value.Month, r.Value.ByMoney = 100000, true
	n := numbers{Report: r}
	n.Site.Currency = "USD"
	s := n.Spectrum()
	if s == nil || len(s.Beams) != 4 || len(s.Rows) != 4 {
		t.Fatalf("%+v", s)
	}
	sum := part100(t, s.Tail)
	x := 0.0
	for _, b := range s.Beams {
		if math.Abs(part100(t, b.X)-x) > 0.02 {
			t.Errorf("%s starts at %s, want %.2f", b.Path, b.X, x)
		}
		x += part100(t, b.Width)
	}
	if math.Abs(part100(t, s.TailX)-x) > 0.02 || math.Abs(x+sum-100) > 0.03 {
		t.Errorf("the tail: %s %s", s.TailX, s.Tail)
	}
	front, out, lost := s.Beams[0], s.Beams[1], s.Beams[2]
	if front.Fell || !front.Lit || front.Light != "340.0" || front.Lines[0] != "Front page" {
		t.Errorf("%+v", front)
	}
	if !out.Fell || out.Lit || out.Light != "0.0" || out.Dark != "340.0" || out.LightWidth != "0.00%" || out.RowLit || strings.Join(out.Lines, "|") != "leather-|ankle-boots" && strings.Join(out.Lines, "|") != "leather-ankle-|boots" {
		t.Errorf("%+v", out)
	}
	if !lost.Fell || lost.Light != "170.0" || lost.LightWidth != "50.00%" || !lost.RowLit || lost.Lines[0] != "shoes/p7" {
		t.Errorf("%+v", lost)
	}
	n.Pages = nil
	if n.Spectrum() != nil {
		t.Error("a site without pages has a spectrum")
	}
}

func TestCurve(t *testing.T) {
	var months []store.PageMonth
	for i, position := range []float64{4, 4, 5, 12} {
		months = append(months, store.PageMonth{Start: time.Date(2026, time.Month(i+1), 1, 0, 0, 0, 0, time.UTC), Position: &position})
	}
	months = append(months, store.PageMonth{Start: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)})
	c := numbers{}.curve(months, true)
	if c == nil || c.First != "4.0" || c.Last != "12.0" || c.Bottom != "12" || len(c.Names) != 5 || strings.Count(c.Line, "L") != 1 || strings.Count(c.Fall, "L") != 2 {
		t.Fatalf("%+v", c)
	}
	if calm := (numbers{}).curve(months, false); calm.Fall != "" || strings.Count(calm.Line, "L") != 3 {
		t.Errorf("%+v", calm)
	}
	if (numbers{}).curve(months[4:], false) != nil {
		t.Error("one month is not a line")
	}
}

// The security policy lets no styles into attributes, and a picture must not
// refer to a pattern that is not on the page.
func TestPicturesFitThePolicy(t *testing.T) {
	s := storetest.Open(t)
	if err := demo.Fill(t.Context(), s, time.Now()); err != nil {
		t.Fatal(err)
	}
	p := visit(t, New(Config{Store: s, Demo: true}))
	css := p.open("/static/tracker.css")
	page := p.open("/sites/1")
	for _, id := range regexp.MustCompile(`url\(#([\w-]+)\)`).FindAllStringSubmatch(css, -1) {
		p.sees(page, `id="`+id[1]+`"`)
	}
	for _, address := range []string{"/sites/1", "/sites/1/pages", "/sites/1/pages/2", "/sites/1/pages/3", "/sites/1/fixes", "/sites/1/fixes?by=pages", "/sites/1/check", "/sites/2"} {
		text := p.open(address)
		if found := regexp.MustCompile(`\sstyle=|\son\w+=|<style|NaN|%!`).FindString(text); found != "" {
			t.Errorf("%s has %q", address, found)
		}
	}
	p.sees(page, `class="hero-value`, `data-from="`, `class="beam b2 fell wide"`, `class="gauge alarm"`)
	p.sees(p.open("/sites/1/fixes"), "The first fix weighs more than all the others together", `class="piece s0 broad"`)
	if text := p.open("/sites/1/fixes?by=pages"); strings.Contains(text, "weighs more") || !strings.Contains(text, `class="fix hot"`) {
		t.Error("the order by pages")
	}
}
