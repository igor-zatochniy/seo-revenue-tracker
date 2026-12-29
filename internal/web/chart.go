package web

import "strconv"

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
	BarX, BarWidth   string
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
	Best    int // the highest column gets its number
	Floor   int // where the columns stand
	Labels  int // where the names of months stand
	Years   int
	Total   int
}

const (
	plotHeight = 240
	plotTop    = 26 // room for the number above the highest column
	axisHeight = 42
	columnPart = 0.8 // of the place that a month has
)

func draw(id, title, head string, heads []string, columns []Column) *Chart {
	floor := plotHeight + plotTop
	c := &Chart{ID: id, Title: title, Head: head, Heads: heads, Columns: columns, Floor: floor, Labels: floor + 20, Years: floor + 37, Total: floor + axisHeight}
	top := 0.0
	for i, column := range columns {
		if column.Value > top {
			top, c.Best = column.Value, i
		}
	}
	if top == 0 {
		return nil
	}
	width := 100 / float64(len(columns))
	for i := range columns {
		height := plotHeight * max(0, columns[i].Value) / top
		if columns[i].Value > 0 {
			height = max(height, 2) // a small month is not an empty one
		}
		columns[i].X, columns[i].Width = share(width*float64(i)), share(width)
		columns[i].Middle = share(width * (float64(i) + 0.5))
		columns[i].BarX, columns[i].BarWidth = share(width*(float64(i)+(1-columnPart)/2)), share(width*columnPart)
		columns[i].Y, columns[i].Height, columns[i].Above = pixels(float64(floor)-height), pixels(height), pixels(float64(floor)-height-9)
	}
	return c
}

// Anchor keeps the number of the last columns inside the chart.
func (c *Chart) Anchor(i int) string {
	switch {
	case i == 0:
		return "start"
	case i == len(c.Columns)-1:
		return "end"
	}
	return "middle"
}

func share(value float64) string  { return strconv.FormatFloat(value, 'f', 2, 64) + "%" }
func pixels(value float64) string { return strconv.FormatFloat(value, 'f', 1, 64) }
