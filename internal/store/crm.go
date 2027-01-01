package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
)

// Imported says what a CSV file changes, or has changed.
type Imported struct {
	New       int
	Changed   int
	Same      int // known already, nothing to do
	Older     int // the database has a newer version
	Conflicts []Conflict
	Places    []Place // only for payments: where their money goes
}

// Conflict is a payment that is known with other details.
type Conflict struct {
	Key                      string
	OldCents, NewCents       int64
	OldPosted, NewPosted     time.Time
	OldDeal, NewDeal         string
	OldCurrency, NewCurrency string
}

// Where the money of a payment ends up.
const (
	PlacePage    = "page"    // a page that Google sent the visitor to
	PlaceNoPage  = "no_page" // from Google, but the page is unknown
	PlaceOther   = "other"   // another channel
	PlaceUnknown = "unknown" // the channel of the lead is unknown
	PlaceNoLead  = "no_lead" // the deal is here, and its lead is not
	PlaceNoDeal  = "no_deal" // the payment waits for its deal
)

// Place is a sum of payments with the same fate.
type Place struct {
	Name     string
	Currency string
	Events   int64
	Paid     int64
	Refunded int64 // negative
}

// Net is what is left after refunds.
func (p Place) Net() int64 { return p.Paid + p.Refunded }

var errPreview = errors.New("only a preview")

// ErrPreviewChanged means that saving would differ from the user's preview.
var ErrPreviewChanged = errors.New("CRM import preview has changed")

// SavePreview applies the decision to the records shown in the preview.
// Check the result inside the same transaction so a stale decision cannot
// overwrite a later correction or leave the other files partially saved.
func (s *Store) SavePreview(ctx context.Context, site Site, files []*crm.File, preview []Imported, overwrite bool) error {
	if len(preview) != len(files) {
		return ErrPreviewChanged
	}
	_, err := s.importFiles(ctx, site, files, true, overwrite, preview)
	return err
}

// Import adds files to the CRM data of a site, all of them or none. Without
// commit, nothing stays: the answer says what would happen. With overwrite,
// payments that are known with another amount take the new one.
func (s *Store) Import(ctx context.Context, site Site, files []*crm.File, commit, overwrite bool) ([]Imported, error) {
	return s.importFiles(ctx, site, files, commit, overwrite, nil)
}

func (s *Store) importFiles(ctx context.Context, site Site, files []*crm.File, commit, overwrite bool, preview []Imported) ([]Imported, error) {
	done := make([]Imported, len(files))
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var zone string
		if err := tx.QueryRow(ctx, "SELECT time_zone FROM sites WHERE id=$1 FOR UPDATE", site.ID).Scan(&zone); err != nil {
			return err
		}
		// Payments go last, when their deals and leads are there.
		for _, kind := range []string{crm.Leads, crm.Deals, crm.Payments} {
			for i, file := range files {
				if file.Kind != kind {
					continue
				}
				if preview != nil && file.NoZone > 0 && zone != site.TimeZone {
					return ErrPreviewChanged
				}
				var err error
				switch kind {
				case crm.Leads:
					done[i], err = importLeads(ctx, tx, site, file.Leads)
				case crm.Deals:
					done[i], err = importDeals(ctx, tx, site, file.Deals)
				case crm.Payments:
					done[i], err = importPayments(ctx, tx, site, file.Payments, overwrite)
				}
				if err != nil {
					return err
				}
				if preview != nil && !done[i].matches(preview[i], overwrite) {
					return ErrPreviewChanged
				}
				if _, err := tx.Exec(ctx, "DROP TABLE draft"); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO import_runs (site_id, source, finished_at, rows) VALUES ($1, $2, now(), $3)", site.ID, kind, done[i].New+done[i].Changed); err != nil {
					return err
				}
			}
		}
		if !commit {
			return errPreview
		}
		return nil
	})
	if errors.Is(err, errPreview) {
		err = nil
	}
	return done, err
}

func (d Imported) matches(preview Imported, overwrite bool) bool {
	changed := preview.Changed
	if overwrite {
		changed += len(preview.Conflicts)
	}
	return d.New == preview.New && d.Changed == changed && d.Same == preview.Same && d.Older == preview.Older &&
		slices.Equal(d.Conflicts, preview.Conflicts)
}

// count reads one row per accepted row of the file: what has happened to it.
func (d *Imported) count(ctx context.Context, tx pgx.Tx, query string, args ...any) error {
	rows, _ := tx.Query(ctx, query, args...)
	var state string
	_, err := pgx.ForEachRow(rows, []any{&state}, func() error {
		switch state {
		case "new":
			d.New++
		case "changed":
			d.Changed++
		case "older":
			d.Older++
		default:
			d.Same++
		}
		return nil
	})
	return err
}

func importLeads(ctx context.Context, tx pgx.Tx, site Site, leads []crm.Lead) (Imported, error) {
	var done Imported
	known, err := index(ctx, tx, site.ID)
	if err != nil {
		return done, err
	}
	var addresses []pages.Address
	keys, landings := make([]string, len(leads)), make([]string, len(leads))
	for i, lead := range leads {
		landings[i] = lead.Landing
		if a, ok := pages.Join(site.Origin, lead.Landing); ok {
			landings[i] = a.URL
			if pages.SameSite(a.Host, siteHost(site)) {
				keys[i] = a.Key
				addresses = append(addresses, a)
			}
		}
	}
	if err := known.Add(ctx, addresses); err != nil {
		return done, err
	}
	rows := make([][]any, len(leads))
	for i, l := range leads {
		var page *int32
		if id := known.ID(keys[i]); id != 0 {
			page = &id
		}
		rows[i] = []any{l.Key, l.Created, empty(l.Source), empty(l.Medium), empty(landings[i]), page, empty(l.Form), l.Qualified, l.Updated}
	}
	if err := draft(ctx, tx, "leads", []string{"lead_key", "created_at", "source", "medium", "landing_url", "page_id", "form_path", "qualified_at", "updated_at"}, rows); err != nil {
		return done, err
	}
	return done, done.count(ctx, tx, `WITH old AS (SELECT * FROM leads WHERE site_id=$1),
		saved AS (INSERT INTO leads (site_id, lead_key, created_at, source, medium, landing_url, page_id, form_path, qualified_at, updated_at)
			SELECT $1, n.* FROM draft n ON CONFLICT (site_id, lead_key) DO UPDATE SET created_at=excluded.created_at, source=excluded.source, medium=excluded.medium,
				landing_url=excluded.landing_url, page_id=excluded.page_id, form_path=excluded.form_path, qualified_at=excluded.qualified_at, updated_at=excluded.updated_at
			WHERE excluded.updated_at > leads.updated_at RETURNING lead_key)
		SELECT CASE WHEN o.lead_key IS NULL THEN 'new'
			WHEN s.lead_key IS NOT NULL THEN 'changed'
			WHEN (n.created_at, n.source, n.medium, n.landing_url, n.form_path, n.qualified_at) IS NOT DISTINCT FROM (o.created_at, o.source, o.medium, o.landing_url, o.form_path, o.qualified_at) THEN 'same'
			ELSE 'older' END
		FROM draft n LEFT JOIN old o USING (lead_key) LEFT JOIN saved s USING (lead_key)`, site.ID)
}

func importDeals(ctx context.Context, tx pgx.Tx, site Site, deals []crm.Deal) (Imported, error) {
	var done Imported
	rows := make([][]any, len(deals))
	for i, d := range deals {
		rows[i] = []any{d.Key, d.Lead, empty(d.Status), d.Won, d.Cents, empty(d.Currency), d.Updated}
	}
	if err := draft(ctx, tx, "deals", []string{"deal_key", "lead_key", "status", "won_at", "cents", "currency", "updated_at"}, rows); err != nil {
		return done, err
	}
	return done, done.count(ctx, tx, `WITH old AS (SELECT * FROM deals WHERE site_id=$1),
		saved AS (INSERT INTO deals (site_id, deal_key, lead_key, status, won_at, cents, currency, updated_at)
			SELECT $1, n.* FROM draft n ON CONFLICT (site_id, deal_key) DO UPDATE SET lead_key=excluded.lead_key, status=excluded.status, won_at=excluded.won_at,
				cents=excluded.cents, currency=excluded.currency, updated_at=excluded.updated_at
			WHERE excluded.updated_at > deals.updated_at RETURNING deal_key)
		SELECT CASE WHEN o.deal_key IS NULL THEN 'new'
			WHEN s.deal_key IS NOT NULL THEN 'changed'
			WHEN (n.lead_key, n.status, n.won_at, n.cents, n.currency) IS NOT DISTINCT FROM (o.lead_key, o.status, o.won_at, o.cents, o.currency) THEN 'same'
			ELSE 'older' END
		FROM draft n LEFT JOIN old o USING (deal_key) LEFT JOIN saved s USING (deal_key)`, site.ID)
}

func importPayments(ctx context.Context, tx pgx.Tx, site Site, payments []crm.Payment, overwrite bool) (Imported, error) {
	var done Imported
	rows := make([][]any, len(payments))
	for i, p := range payments {
		rows[i] = []any{p.Key, p.Deal, p.Posted, p.Cents, p.Currency}
	}
	if err := draft(ctx, tx, "payments", []string{"event_key", "deal_key", "posted_at", "cents", "currency"}, rows); err != nil {
		return done, err
	}
	found, _ := tx.Query(ctx, `SELECT n.event_key, o.cents, n.cents, o.posted_at, n.posted_at, o.deal_key, n.deal_key, o.currency, n.currency FROM draft n JOIN payments o ON o.site_id=$1 AND o.event_key=n.event_key
		WHERE (n.deal_key, n.posted_at, n.cents, n.currency) IS DISTINCT FROM (o.deal_key, o.posted_at, o.cents, o.currency) ORDER BY 1`, site.ID)
	var err error
	if done.Conflicts, err = pgx.CollectRows(found, pgx.RowToStructByPos[Conflict]); err != nil {
		return done, err
	}
	// A payment that has changed after the fact is a question to the register,
	// so it does not change here by itself.
	change := "DO NOTHING"
	if overwrite {
		change = `DO UPDATE SET deal_key=excluded.deal_key, posted_at=excluded.posted_at, cents=excluded.cents, currency=excluded.currency
			WHERE (excluded.deal_key, excluded.posted_at, excluded.cents, excluded.currency) IS DISTINCT FROM (payments.deal_key, payments.posted_at, payments.cents, payments.currency)`
	}
	if err := done.count(ctx, tx, `WITH old AS (SELECT * FROM payments WHERE site_id=$1),
		saved AS (INSERT INTO payments (site_id, event_key, deal_key, posted_at, cents, currency) SELECT $1, n.* FROM draft n ON CONFLICT (site_id, event_key) `+change+` RETURNING event_key)
		SELECT CASE WHEN o.event_key IS NULL THEN 'new' WHEN s.event_key IS NOT NULL THEN 'changed' ELSE 'same' END
		FROM draft n LEFT JOIN old o USING (event_key) LEFT JOIN saved s USING (event_key)`, site.ID); err != nil {
		return done, err
	}
	if !overwrite {
		done.Same -= len(done.Conflicts)
	}
	found, _ = tx.Query(ctx, "SELECT "+placeColumns+" FROM "+placeTables+" JOIN draft n ON n.event_key=p.event_key WHERE p.site_id=$1 GROUP BY 1, 2 ORDER BY 2, 1", site.ID)
	done.Places, err = pgx.CollectRows(found, pgx.RowToStructByPos[Place])
	return done, err
}

// draft copies rows into a temporary table with the columns of the real one.
func draft(ctx context.Context, tx pgx.Tx, table string, columns []string, rows [][]any) error {
	list := pgx.Identifier{columns[0]}.Sanitize()
	for _, name := range columns[1:] {
		list += ", " + pgx.Identifier{name}.Sanitize()
	}
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE draft ON COMMIT DROP AS SELECT "+list+" FROM "+table+" WITH NO DATA"); err != nil {
		return err
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"draft"}, columns, pgx.CopyFromRows(rows))
	return err
}

func empty(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func siteHost(site Site) string {
	a, _ := pages.Parse(site.Origin)
	return a.Host
}

// Every payment has exactly one place, so the places add up to the register.
const (
	placeColumns = `CASE WHEN d.deal_key IS NULL THEN 'no_deal' WHEN l.lead_key IS NULL THEN 'no_lead' WHEN l.source IS NULL OR l.medium IS NULL THEN 'unknown'
			WHEN l.source<>'google' OR l.medium<>'organic' THEN 'other' WHEN l.page_id IS NULL THEN 'no_page' ELSE 'page' END AS place, p.currency, count(*),
		coalesce(sum(p.cents) FILTER (WHERE p.cents > 0), 0)::bigint, coalesce(sum(p.cents) FILTER (WHERE p.cents < 0), 0)::bigint`
	placeTables = `payments p LEFT JOIN deals d ON d.site_id=p.site_id AND d.deal_key=p.deal_key LEFT JOIN leads l ON l.site_id=p.site_id AND l.lead_key=d.lead_key`
)

// RegisterMonth is the money that moved in one calendar month.
type RegisterMonth struct {
	Start time.Time
	Place
}

// Register sums up payments by the month when they were posted. These numbers
// must agree with the books, whatever the source of the lead is.
func (s *Store) Register(ctx context.Context, site Site) ([]RegisterMonth, error) {
	rows, _ := s.pool.Query(ctx, "SELECT date_trunc('month', p.posted_at AT TIME ZONE $2)::date, "+placeColumns+" FROM "+placeTables+
		" WHERE p.site_id=$1 GROUP BY 1, 2, 3 ORDER BY 1 DESC, 3, 2", site.ID, site.TimeZone)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RegisterMonth, error) {
		var m RegisterMonth
		err := row.Scan(&m.Start, &m.Name, &m.Currency, &m.Events, &m.Paid, &m.Refunded)
		return m, err
	})
}

// GroupRow is what the leads of one landing page brought. Page 0 stands for
// leads from Google whose page is unknown.
type GroupRow struct {
	Page      int32
	Path      string
	Clicks    int64
	Brand     *int64
	Known     int64
	Sessions  int64
	Leads     int64
	Qualified int64
	Payers    int64 // leads with at least one paid deal
	Sales     int64 // paid deals
	Cents     int64
}

// Group follows the leads from Google that came in the period. Each lead gets
// the same time to pay, counted from its own creation.
func (s *Store) Group(ctx context.Context, site Site, p Period, window int) ([]GroupRow, error) {
	rows, _ := s.pool.Query(ctx, `WITH `+crmMoney+`,
		sold AS (SELECT coalesce(page_id, 0) AS page_id, count(*) AS leads, count(*) FILTER (WHERE qualified) AS qualified, count(*) FILTER (WHERE sales > 0) AS payers,
			sum(sales) AS sales, sum(cents) AS cents FROM paid GROUP BY 1),
		clicks AS (SELECT page_id, sum(clicks) AS clicks, sum(brand_clicks) AS brand, coalesce(sum(clicks) FILTER (WHERE brand_clicks IS NOT NULL), 0) AS known
			FROM search_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 GROUP BY 1),
		visits AS (SELECT page_id, sum(sessions) AS sessions FROM landing_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 AND page_id IS NOT NULL GROUP BY 1)
		SELECT coalesce(s.page_id, c.page_id, v.page_id) AS page, coalesce(p.path, ''), coalesce(c.clicks, 0), c.brand, coalesce(c.known, 0), coalesce(v.sessions, 0),
			coalesce(s.leads, 0), coalesce(s.qualified, 0), coalesce(s.payers, 0), coalesce(s.sales, 0), coalesce(s.cents, 0)::bigint
		FROM sold s FULL JOIN clicks c USING (page_id) FULL JOIN visits v USING (page_id) LEFT JOIN pages p ON p.id=coalesce(s.page_id, c.page_id, v.page_id)
		ORDER BY 11 DESC, 7 DESC, 3 DESC, 1`, site.ID, p.From, p.To, site.TimeZone, window, site.Currency)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[GroupRow])
}

// LeadChannel counts leads of a period by channel.
type LeadChannel struct {
	Source string // "" is unknown
	Medium string
	Leads  int64
	NoPage int64
}

// LeadChannels shows how many leads have a known source and page.
func (s *Store) LeadChannels(ctx context.Context, site Site, p Period) ([]LeadChannel, error) {
	rows, _ := s.pool.Query(ctx, `SELECT coalesce(source, ''), coalesce(medium, ''), count(*), count(*) FILTER (WHERE page_id IS NULL) FROM leads
		WHERE site_id=$1 AND created_at >= ($2::date)::timestamp AT TIME ZONE $4 AND created_at < ($3::date + 1)::timestamp AT TIME ZONE $4
		GROUP BY 1, 2 ORDER BY 3 DESC, 1, 2`, site.ID, p.From, p.To, site.TimeZone)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LeadChannel])
}

// OtherCurrencies lists currencies of payments that the reports leave out.
func (s *Store) OtherCurrencies(ctx context.Context, site Site) ([]string, error) {
	rows, _ := s.pool.Query(ctx, "SELECT DISTINCT currency FROM payments WHERE site_id=$1 AND currency<>$2 ORDER BY 1", site.ID, site.Currency)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetPaymentsUntil says up to which day the register of payments is complete.
func (s *Store) SetPaymentsUntil(ctx context.Context, site int32, day time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE sites SET payments_until=$2 WHERE id=$1", site, Day(day))
	return err
}
