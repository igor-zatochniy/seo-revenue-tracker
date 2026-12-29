package web

import (
	"math"
	"strconv"
)

// Column is one month on a chart.
type Column struct {
	Label string // under the axis
	Year  string // under the label, where a year begins
	Name  string // in the tooltip and in the table
	Value float64
	Text  string   // the value in words
	Lines []string // more numbers for the tooltip and the table
	Part  bool     // the month is not full

	X, Middle, Width string // percent of the width
	Y, Height, Above string // pixels
}

// Chart is a row of columns. Widths are in percent, so that it fits any screen
// and the letters keep their size.
type Chart struct {
	ID      string
	Title   string
	Heads   []string // columns of the table after the month and the value
	Head    string
	Columns []Column
	Ticks   []Tick
	Best    int // the highest column gets its number
	Plot    int // height in pixels
	Labels  int // where the names of months stand
	Years   int
	Total   int
}

// Tick is a line of the grid.
type Tick struct {
	Y    string
	Text string
}

const (
	plotHeight = 180
	plotTop    = 22 // room for the number above the highest column
	axisHeight = 40
	cornerRoom = 6 // the lower corners are round, too, and hide under the axis
)

func draw(id, title, head string, heads []string, columns []Column, text func(float64) string) *Chart {
	c := &Chart{ID: id, Title: title, Head: head, Heads: heads, Columns: columns, Plot: plotHeight + plotTop, Labels: plotHeight + plotTop + 17, Years: plotHeight + plotTop + 33, Total: plotHeight + plotTop + axisHeight}
	top := 0.0
	for i, column := range columns {
		if column.Value > top {
			top, c.Best = column.Value, i
		}
	}
	if top == 0 {
		return nil
	}
	step := niceStep(top)
	ceiling := math.Ceil(top/step) * step
	for value := 0.0; value <= ceiling+step/2; value += step {
		c.Ticks = append(c.Ticks, Tick{Y: pixels(plotTop + plotHeight*(1-value/ceiling)), Text: text(value)})
	}
	width := 100 / float64(len(columns))
	for i := range columns {
		height := plotHeight * max(0, columns[i].Value) / ceiling
		if columns[i].Value > 0 {
			height = max(height, 2) // a small month is not an empty one
		}
		columns[i].X, columns[i].Width = share(width*float64(i)), share(width)
		columns[i].Middle = share(width * (float64(i) + 0.5))
		columns[i].Y, columns[i].Height, columns[i].Above = pixels(plotTop+plotHeight-height), pixels(height+cornerRoom), pixels(plotTop+plotHeight-height-7)
	}
	return c
}

// niceStep gives a round distance between three to five lines.
func niceStep(top float64) float64 {
	rough := top / 4
	power := math.Pow(10, math.Floor(math.Log10(rough)))
	for _, n := range []float64{1, 2, 2.5, 5, 10} {
		if step := n * power; step >= rough {
			return step
		}
	}
	return 10 * power
}

func share(value float64) string  { return strconv.FormatFloat(value, 'f', 2, 64) + "%" }
func pixels(value float64) string { return strconv.FormatFloat(value, 'f', 1, 64) }
