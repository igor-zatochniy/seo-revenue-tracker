package web

import (
	"slices"
	"strings"
	"unicode"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// The pictures below are SVG with widths in percent: they fit any screen, and
// the security policy of the pages lets no styles into attributes.

// sumPart is a piece of a sum: digits or the sign of the currency.
type sumPart struct {
	Sign bool
	Text string
}

// Split takes the sign of the currency away from the digits.
func (v view) Split(sum string) []sumPart {
	digit := func(r rune) bool { return unicode.IsDigit(r) }
	first, last := strings.IndexFunc(sum, digit), strings.LastIndexFunc(sum, digit)
	if first < 0 {
		return []sumPart{{Text: sum}}
	}
	var parts []sumPart
	add := func(sign bool, text string) {
		if text != "" {
			parts = append(parts, sumPart{sign, text})
		}
	}
	add(true, sum[:first])
	add(false, sum[first:last+1])
	add(true, sum[last+1:])
	return parts
}

// Size makes a long sum smaller.
func (v view) Size(sum string) string {
	switch letters := len([]rune(sum)); {
	case letters > 11:
		return "longest"
	case letters > 8:
		return "long"
	}
	return ""
}

// gauge compares a sum with the one before it.
type gauge struct {
	From, To    int64  // whole units, for the moving number
	Now, Gone   string // widths: what is there and what is missing
	Alarm, More bool   // the fall is real; there is more than before
	Text        string
	Bad         string // the first words of the text, if the fall is real
}

func (v view) gauge(before, now int64, write func(int64) string, unit int64, alarm bool, rest string) *gauge {
	if before <= 0 || now < 0 {
		return nil
	}
	g := &gauge{From: before / unit, To: now / unit, Alarm: alarm, More: now > before}
	change := write(max(now-before, before-now))
	if g.More {
		g.Now, g.Gone = share(100*float64(before)/float64(now)), share(100-100*float64(before)/float64(now))
		change = "+" + change
	} else {
		g.Now, g.Gone = share(100*float64(now)/float64(before)), share(100-100*float64(now)/float64(before))
		change = "−" + change
	}
	if alarm {
		g.Bad, g.Text = change, rest
	} else {
		g.Text = change + " " + rest
	}
	return g
}

// beam is a page on the spectrum: as wide as it is valuable, as high as the
// part of the expected clicks that came.
type beam struct {
	ID          int32
	Path        string
	Lines       []string // a short name, in one line or two
	Worth       string
	Note        string // what happened to the clicks
	Tone        int    // from the brightest to the palest
	Label       string // how the name fits: broad, wide, tall, or none
	LabelY      string // pixels: the name stands wholly in the dark or in the light
	Lit         bool   // the name is on the light
	Fell        bool
	X, Width    string
	Dark, Light string // pixels: what went out and what still shines
	Hatch       string // pixels: hatching under the name, if there is room

	RowY, RowHeight, RowText string // pixels, for a phone
	LightWidth               string
	RowLit                   bool // the name is on the light there too
}

type spectrum struct {
	Beams       []beam
	Rows        []beam
	RowsHeight  string
	TailX, Tail string // the pages that are too narrow for a beam
	Top, Rest   string
}

const (
	beamHeight = 340
	belowName  = 150 // where the hatching starts
	mostBeams  = 60
	leastBeam  = 0.22 // percent of the width
	rowsHeight = 330
	leastRow   = 46
	mostRows   = 5
)

// Spectrum draws where the value of the site is.
func (n numbers) Spectrum() *spectrum {
	total := 0.0
	for _, page := range n.Pages {
		total += page.Month
	}
	if total <= 0 || len(n.Pages) < 2 {
		return nil
	}
	s := &spectrum{}
	x := 0.0
	for i, page := range n.Pages {
		width := 100 * page.Month / total
		if i == mostBeams || width < leastBeam {
			break
		}
		b := beam{ID: page.ID, Path: page.Path, Lines: n.shortName(page.Path), Worth: n.Worth(page.Month), X: share(x), Width: share(width), Tone: min(i+1, 5)}
		switch {
		case i >= 26:
			b.Tone = 8
		case i >= 12:
			b.Tone = 7
		case i >= 5:
			b.Tone = 6
		}
		light, room, letters := 1.0, 130.0, float64(len([]rune(b.Worth)))
		switch {
		case i >= 8 || width < 3:
		case width >= max(20, 4.6+2.25*letters): // the sums are written in the same part of the screen
			b.Label = "broad"
		case width >= max(9, 1.8+1.2*letters):
			b.Label = "wide"
		default:
			b.Label, room = "tall", 20+8*(letters+float64(len([]rune(strings.Join(b.Lines, "")))))
		}
		if d := page.Drop; d != nil {
			light = min(1, float64(d.Now.Clicks)/d.Expected)
			b.Fell, b.Note = true, n.T("drops badge", n.Change(d))
		}
		dark := beamHeight * (1 - light)
		switch {
		case !b.Fell:
			b.Lit, b.LabelY = true, "0"
		case dark >= room:
			b.LabelY = "0"
			if dark > belowName+40 {
				b.Hatch = pixels(dark - belowName)
			}
		case beamHeight-dark >= room:
			b.Lit, b.LabelY = true, pixels(dark)
		default:
			b.Label = ""
		}
		b.Dark, b.Light = pixels(dark), pixels(beamHeight-dark)
		b.LightWidth, b.RowLit = share(100*light), light >= 0.45
		s.Beams = append(s.Beams, b)
		x += width
	}
	if len(s.Beams) == 0 {
		return nil
	}
	s.TailX, s.Tail = share(x), share(max(0, 100-x))
	half, sum := n.Half(), 0.0
	for _, page := range n.Pages[:half] {
		sum += page.Month
	}
	s.Top = n.T("beams top", n.N(half, "page"), n.Worth(sum))
	if rest := len(n.Pages) - half; rest > 0 {
		s.Rest = n.T("beams rest", n.N(rest, "page"), n.Worth(total-sum))
	}
	s.rows(n.Pages)
	return s
}

// rows turns the first beams on their side for a narrow screen.
func (s *spectrum) rows(pages []*report.Page) {
	s.Rows = slices.Clone(s.Beams[:min(mostRows, len(s.Beams))])
	free, sum := float64(rowsHeight-leastRow*len(s.Rows)), 0.0
	for i := range s.Rows {
		sum += pages[i].Month
	}
	y := 0.0
	for i := range s.Rows {
		height := leastRow + free*pages[i].Month/sum
		s.Rows[i].RowY, s.Rows[i].RowHeight, s.Rows[i].RowText = pixels(y), pixels(height-2), pixels(y+28)
		y += height
	}
	s.RowsHeight = pixels(y - 2)
}

// shortName is what fits on a beam: the last part of the address, in two lines
// if it is long.
func (n numbers) shortName(path string) []string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch name := parts[len(parts)-1]; {
	case name == "":
		return []string{n.T("front page")}
	case len(parts) == 1:
		return []string{path}
	default:
		letters := []rune(name)
		if len(letters) <= 3 { // a number says nothing without its section
			return []string{strings.Join(parts[len(parts)-2:], "/")}
		}
		if len(letters) <= 14 {
			return []string{name}
		}
		best := -1 // the dash that is the nearest to the middle
		for i, r := range letters {
			if r == '-' && (best < 0 || abs(i-len(letters)*2/3) < abs(best-len(letters)*2/3)) {
				best = i
			}
		}
		if best < 0 {
			return []string{name}
		}
		return []string{string(letters[:best+1]), string(letters[best+1:])}
	}
}

func abs(n int) int { return max(n, -n) }

// curve is the average position by months: the first place is at the top.
type curve struct {
	Line, Fall  string // paths in a box of 1000 × 240
	Names       []string
	Bottom      string
	First, Last string
	FirstY      string
	LastX       string
	LastY       string
}

const curveHeight = 240.0

func (n numbers) curve(months []store.PageMonth, fell bool) *curve {
	type point struct{ month, position float64 }
	var points []point
	deepest := 10.0
	c := &curve{}
	for i, m := range months {
		c.Names = append(c.Names, monthNames[n.Lang][m.Start.Month()-1])
		if m.Position != nil {
			points = append(points, point{float64(i), *m.Position})
			deepest = max(deepest, *m.Position)
		}
	}
	if len(points) < 2 {
		return nil
	}
	x := func(p point) string { return pixels(1000 * (p.month + 0.5) / float64(len(months))) }
	y := func(p point) float64 { return 8 + (curveHeight-16)*(p.position-1)/(deepest-1) }
	path := func(points []point) string {
		var b strings.Builder
		for i, p := range points {
			b.WriteString(map[bool]string{true: "M", false: "L"}[i == 0] + x(p) + " " + pixels(y(p)))
		}
		return b.String()
	}
	bend := len(points) - 1
	if fell && len(points) > 2 {
		bend = len(points) - 3 // the way down takes the last two months
		c.Fall = path(points[bend:])
	}
	c.Line = path(points[:bend+1])
	c.Bottom = n.Num(deepest)
	c.First, c.Last = n.One(points[0].position), n.One(points[len(points)-1].position)
	last := points[len(points)-1]
	c.FirstY, c.LastY = pixels(y(points[0])-14), pixels(y(last)-16)
	c.LastX = share(100 * (last.month + 0.5) / float64(len(months)))
	if c.Fall != "" { // the line comes from above, so the number stands before its end
		c.LastX, c.LastY = share(100*(last.month+0.1)/float64(len(months))), pixels(y(last)+4)
	}
	return c
}

// piece is a fix on the strip: as wide as its points.
type piece struct {
	Code, Title, Points string
	Tone                int
	X, Width            string
	Label, Broad, Slim  bool // the number fits; the name fits; no room for either on a phone
}

// Strip shows how much every fix weighs.
func (p fixesPage) Strip() []piece {
	total := 0.0
	for _, f := range p.List {
		total += p.PointsOf(f)
	}
	if total <= 0 || len(p.List) < 2 {
		return nil
	}
	var pieces []piece
	x := 0.0
	for i, f := range p.List {
		width, tone := 100*p.PointsOf(f)/total, i
		if p.ByPages {
			if tone = f.Other - 1; tone < 0 { // it has no place by money
				tone = 7
			}
		}
		pieces = append(pieces, piece{Code: f.Code, Title: p.Kind(f.Kind, f.Title), Points: p.Dec(p.PointsOf(f)), Tone: min(tone, 7), X: share(x), Width: share(width), Label: width >= 5, Broad: width >= 30, Slim: width < 13})
		x += width
	}
	return pieces
}

// Heavy says that the first fix weighs more than all the others together.
func (p fixesPage) Heavy() bool {
	rest := 0.0
	for _, f := range p.List[min(1, len(p.List)):] {
		rest += p.PointsOf(f)
	}
	return len(p.List) > 2 && p.PointsOf(p.List[0]) > rest
}
