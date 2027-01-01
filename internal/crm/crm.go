// Package crm reads leads, deals, and payments from CSV files. The format is
// in docs/crm-files.md.
package crm

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Kinds of files.
const (
	Leads    = "leads"
	Deals    = "deals"
	Payments = "payments"
)

// MaxBytes is the largest file that Read accepts.
const MaxBytes = 32 << 20

// Lead is a request from the site. Source and landing belong to the visit that
// the lead came from. Empty means unknown.
type Lead struct {
	Key       string
	Created   time.Time
	Source    string
	Medium    string
	Landing   string
	Form      string
	Qualified *time.Time
	Updated   time.Time
}

// Deal belongs to one lead. A lead can have several deals.
type Deal struct {
	Key      string
	Lead     string
	Status   string
	Won      *time.Time
	Cents    *int64
	Currency string
	Updated  time.Time
}

// Payment is money that has moved. A refund is negative.
type Payment struct {
	Key      string
	Deal     string
	Posted   time.Time
	Cents    int64
	Currency string
}

// Why a row was not accepted.
const (
	ReasonEmpty    = "empty"    // a field that must be there is empty
	ReasonDate     = "date"     // not a date like 2026-09-01T10:00:00Z
	ReasonAmount   = "amount"   // not a whole positive number of cents
	ReasonKind     = "kind"     // neither payment nor refund
	ReasonCurrency = "currency" // not a code like USD
	ReasonRow      = "row"      // another number of cells than in the first row
	ReasonNUL      = "nul"      // PostgreSQL text cannot contain a zero byte
	ReasonTwice    = "twice"    // the same payment with another amount in the same file
)

// Rejected is a row that needs a look.
type Rejected struct {
	Line   int
	Column string
	Reason string
	Value  string
}

// File is what a CSV file holds. Only one of the three lists is filled.
type File struct {
	Kind     string
	Leads    []Lead
	Deals    []Deal
	Payments []Payment
	Rejected []Rejected
	Ignored  []string // columns that the program does not know and does not keep
	Repeated int      // rows that are in the file more than once
	NoZone   int      // dates without a time zone, read in the zone of the site
}

// Len is the number of accepted rows.
func (f *File) Len() int { return len(f.Leads) + len(f.Deals) + len(f.Payments) }

// ErrUnknown means that the first row does not name the columns of any known file.
var ErrUnknown = errors.New("the first row does not look like leads, deals, or payments")

// ErrDuplicateColumn means that two cells could supply the same saved field.
var ErrDuplicateColumn = errors.New("a column used by the import appears twice")

// ErrEncoding means that the file is not in UTF-8.
var ErrEncoding = errors.New("the file is not in UTF-8")

// ErrTooLarge means that the file is larger than MaxBytes.
var ErrTooLarge = errors.New("the file is too large")

var columns = map[string][]string{
	Leads:    {"lead_key", "created_at", "source", "medium", "landing_url", "form_path", "qualified_at", "updated_at"},
	Deals:    {"deal_key", "lead_key", "status", "won_at", "amount_minor", "currency", "updated_at"},
	Payments: {"event_key", "deal_key", "kind", "posted_at", "amount_minor", "currency"},
}

// Columns that a file cannot do without. The others may be missing.
var required = map[string][]string{
	Leads:    {"lead_key", "created_at", "source", "medium", "landing_url", "updated_at"},
	Deals:    {"deal_key", "lead_key", "updated_at"},
	Payments: {"event_key", "deal_key", "kind", "posted_at", "amount_minor", "currency"},
}

// Read takes a CSV file and finds out itself what is in it.
func Read(r io.Reader, zone *time.Location) (*File, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	switch {
	case err != nil:
		return nil, err
	case len(raw) > MaxBytes:
		return nil, ErrTooLarge
	}
	raw = bytes.TrimPrefix(raw, []byte("\ufeff"))
	if !utf8.Valid(raw) {
		return nil, ErrEncoding
	}
	reader := csv.NewReader(bufio.NewReader(bytes.NewReader(raw)))
	reader.Comma = separator(raw)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = reader.Comma != '\t' // trimming tabs would swallow empty cells
	header, err := reader.Read()
	if err != nil {
		return nil, ErrUnknown
	}
	t := &table{zone: zone, place: map[string]int{}}
	for i, name := range header {
		header[i] = strings.ToLower(strings.TrimSpace(name))
		t.place[header[i]] = i
	}
	for _, kind := range []string{Payments, Deals, Leads} {
		if !slices.ContainsFunc(required[kind], func(name string) bool { _, there := t.place[name]; return !there }) {
			t.file.Kind = kind
			break
		}
	}
	if t.file.Kind == "" {
		return nil, ErrUnknown
	}
	for i, name := range header {
		if slices.Contains(columns[t.file.Kind], name) {
			if t.place[name] != i {
				return nil, ErrDuplicateColumn
			}
		} else if name != "" {
			t.file.Ignored = append(t.file.Ignored, name)
		}
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read CSV: %w", err)
		}
		t.line, _ = reader.FieldPos(0)
		if len(row) == 1 && strings.TrimSpace(row[0]) == "" {
			continue
		}
		if len(row) != len(header) {
			t.file.Rejected = append(t.file.Rejected, Rejected{Line: t.line, Reason: ReasonRow, Value: strconv.Itoa(len(row))})
			continue
		}
		t.row, t.bad = row, false
		t.read()
	}
	return &t.file, nil
}

// separator guesses between a comma, a semicolon, and a tab. Excel saves with a
// semicolon where a comma stands in numbers.
func separator(raw []byte) rune {
	// Ignore the same leading blank lines that csv.Reader skips.
	first, _, _ := bytes.Cut(bytes.TrimLeft(raw, "\r\n"), []byte("\n"))
	best, most := ',', bytes.Count(first, []byte(","))
	for _, r := range []rune{';', '\t'} {
		if n := bytes.Count(first, []byte(string(r))); n > most {
			best, most = r, n
		}
	}
	return best
}

type table struct {
	file  File
	zone  *time.Location
	place map[string]int
	line  int
	row   []string
	bad   bool

	seen map[string]int // where a key stands in its list
}

func (t *table) read() {
	if t.seen == nil {
		t.seen = map[string]int{}
	}
	f := &t.file
	for _, name := range columns[f.Kind] {
		if strings.IndexByte(t.text(name), 0) >= 0 {
			f.Rejected = append(f.Rejected, Rejected{Line: t.line, Column: name, Reason: ReasonNUL})
			return
		}
	}
	switch f.Kind {
	case Leads:
		lead := Lead{Key: t.must("lead_key"), Created: t.date("created_at"), Source: strings.ToLower(t.text("source")), Medium: strings.ToLower(t.text("medium")),
			Landing: t.text("landing_url"), Form: t.text("form_path"), Qualified: t.dateOrNil("qualified_at"), Updated: t.date("updated_at")}
		if t.bad {
			return
		}
		keep(t, lead.Key, lead, &f.Leads, func(old Lead) bool { return lead.Updated.After(old.Updated) })
	case Deals:
		deal := Deal{Key: t.must("deal_key"), Lead: t.must("lead_key"), Status: strings.ToLower(t.text("status")), Won: t.dateOrNil("won_at"), Updated: t.date("updated_at")}
		if raw := t.text("amount_minor"); raw != "" {
			cents := t.cents("amount_minor")
			deal.Cents, deal.Currency = &cents, t.currency()
		}
		if t.bad {
			return
		}
		keep(t, deal.Key, deal, &f.Deals, func(old Deal) bool { return deal.Updated.After(old.Updated) })
	case Payments:
		p := Payment{Key: t.must("event_key"), Deal: t.must("deal_key"), Posted: t.date("posted_at"), Cents: t.cents("amount_minor"), Currency: t.currency()}
		switch kind := strings.ToLower(t.text("kind")); kind {
		case "payment":
		case "refund":
			p.Cents = -p.Cents
		default:
			t.reject("kind", ReasonKind)
		}
		if t.bad {
			return
		}
		if at, there := t.seen[p.Key]; there && !p.same(f.Payments[at]) {
			t.reject("event_key", ReasonTwice)
			return
		}
		keep(t, p.Key, p, &f.Payments, func(Payment) bool { return false })
	}
}

func (p Payment) same(o Payment) bool {
	return p.Deal == o.Deal && p.Cents == o.Cents && p.Currency == o.Currency && p.Posted.Equal(o.Posted)
}

// keep adds a row, or lets it take the place of an earlier one with the same key.
func keep[T any](t *table, key string, row T, rows *[]T, newer func(T) bool) {
	at, there := t.seen[key]
	switch {
	case !there:
		t.seen[key] = len(*rows)
		*rows = append(*rows, row)
	case newer((*rows)[at]):
		(*rows)[at] = row
		t.file.Repeated++
	default:
		t.file.Repeated++
	}
}

func (t *table) reject(column, reason string) {
	if !t.bad { // one reason for a row is enough
		value := t.text(column)
		if r := []rune(value); len(r) > 60 {
			value = string(r[:60]) + "…"
		}
		t.file.Rejected = append(t.file.Rejected, Rejected{Line: t.line, Column: column, Reason: reason, Value: value})
	}
	t.bad = true
}

func (t *table) text(column string) string {
	if at, there := t.place[column]; there {
		return strings.TrimSpace(t.row[at])
	}
	return ""
}

func (t *table) must(column string) string {
	text := t.text(column)
	if text == "" {
		t.reject(column, ReasonEmpty)
	}
	return text
}

var utcOffset = regexp.MustCompile(`^[+-]([01][0-9]|2[0-3]):?[0-5][0-9]$`)

func (t *table) date(column string) time.Time {
	raw := t.must(column)
	if raw == "" {
		return time.Time{}
	}
	normal := strings.Replace(raw, " ", "T", 1)
	// time.Parse accepts offsets like +24:00 and +02:60 and normalizes them.
	if i := strings.LastIndexAny(normal, "+-"); i > len(time.DateOnly) && !utcOffset.MatchString(normal[i:]) {
		t.reject(column, ReasonDate)
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05Z0700"} {
		if at, err := time.Parse(layout, normal); err == nil {
			return at.UTC()
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if wall, err := time.Parse(layout, normal); err == nil {
			// During a clock change Go silently moves a nonexistent local
			// time into a neighbouring hour. Check it against the input.
			year, month, day := wall.Date()
			hour, minute, second := wall.Clock()
			at := time.Date(year, month, day, hour, minute, second, wall.Nanosecond(), t.zone)
			_, offset := at.Zone()
			if !at.Add(time.Duration(offset) * time.Second).Equal(wall) {
				break
			}
			t.file.NoZone++
			return at.UTC()
		}
	}
	t.reject(column, ReasonDate)
	return time.Time{}
}

func (t *table) dateOrNil(column string) *time.Time {
	if t.text(column) == "" {
		return nil
	}
	at := t.date(column)
	return &at
}

func (t *table) cents(column string) int64 {
	raw := t.must(column)
	cents, err := strconv.ParseInt(raw, 10, 64)
	if raw != "" && (err != nil || cents <= 0) {
		t.reject(column, ReasonAmount)
	}
	return cents
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (t *table) currency() string {
	code := strings.ToUpper(t.must("currency"))
	if code != "" && !currencyCode.MatchString(code) {
		t.reject("currency", ReasonCurrency)
	}
	return code
}
