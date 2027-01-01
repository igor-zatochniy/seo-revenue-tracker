package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Period is a span of days, both ends included.
type Period struct{ From, To time.Time }

// Days is the length of the period.
func (p Period) Days() int {
	if p.To.Before(p.From) {
		return 0
	}
	return int(p.To.Sub(p.From).Hours()/24) + 1
}

// Empty is true when there is nothing to count yet.
func (p Period) Empty() bool { return p.From.IsZero() || p.Days() == 0 }

// Before is the period of the same length right before this one.
func (p Period) Before() Period {
	return Period{p.From.AddDate(0, 0, -p.Days()), p.From.AddDate(0, 0, -1)}
}

// YearAgo is the same weeks of the previous year: 52 weeks keep Mondays on Mondays.
func (p Period) YearAgo() Period {
	return Period{p.From.AddDate(0, 0, -364), p.To.AddDate(0, 0, -364)}
}

// Span says which days a site has from every source.
type Span struct {
	FirstSearch    *time.Time // the first day with impressions in Google
	LastSearch     *time.Time
	FirstAnalytics *time.Time
	LastAnalytics  *time.Time
	FirstOrder     *time.Time // the first purchase in GA4 from any channel
	FirstLead      *time.Time // the first lead from Google
}

// Span reads the edges of the data.
func (s *Store) Span(ctx context.Context, site Site) (Span, error) {
	var x Span
	err := s.pool.QueryRow(ctx, `SELECT min(day) FILTER (WHERE impressions > 0), max(day) FILTER (WHERE clicks IS NOT NULL),
			min(day) FILTER (WHERE all_sessions > 0), max(day) FILTER (WHERE sessions IS NOT NULL), min(day) FILTER (WHERE all_orders > 0),
			(SELECT min(created_at AT TIME ZONE $2)::date FROM leads WHERE site_id=$1 AND source='google' AND medium='organic')
		FROM site_days WHERE site_id=$1`, site.ID, site.TimeZone).
		Scan(&x.FirstSearch, &x.LastSearch, &x.FirstAnalytics, &x.LastAnalytics, &x.FirstOrder, &x.FirstLead)
	return x, err
}

// Dates in the store are calendar labels at midnight UTC. The register
// covers the entire last day in the site's time zone.
func (site Site) nextMidnight(day time.Time) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, site.Location())
}

// LastClosedDay is the last full day of leads whose payment window has
// elapsed. Match the 24-hour intervals in crmMoney across clock changes.
func (site Site) LastClosedDay(window int) time.Time {
	if site.PaymentsUntil == nil {
		return time.Time{}
	}
	end := site.nextMidnight(*site.PaymentsUntil).Add(-time.Duration(window) * 24 * time.Hour)
	return Day(end).AddDate(0, 0, -1)
}

// PaymentsNeeded is the last register date needed to close a group of leads.
func (site Site) PaymentsNeeded(lastLeadDay time.Time, window int) time.Time {
	end := site.nextMidnight(lastLeadDay).Add(time.Duration(window) * 24 * time.Hour)
	return Day(end.Add(-time.Nanosecond))
}

// ValuePeriod is the last year, or less if clicks or money began later. Clicks
// from before the first purchase would make every page look poorer than it is.
func (x Span) ValuePeriod(site Site) Period {
	if x.FirstSearch == nil || x.LastSearch == nil {
		return Period{}
	}
	from, to := *x.FirstSearch, *x.LastSearch
	later := func(day *time.Time) {
		if day != nil && day.After(from) {
			from = *day
		}
	}
	switch {
	case site.Money == MoneyCRM && x.FirstLead != nil && site.PaymentsUntil != nil:
		later(x.FirstLead)
		// Leads of the last days still have time to pay.
		if closed := site.LastClosedDay(site.WindowDays); closed.Before(to) {
			to = closed
		}
	case site.Money == MoneyGA4 && x.LastAnalytics != nil:
		later(x.FirstOrder)
		if x.LastAnalytics.Before(to) {
			to = *x.LastAnalytics
		}
	}
	if year := to.AddDate(0, 0, -364); year.After(from) {
		from = year
	}
	if to.Before(from) {
		return Period{}
	}
	return Period{from, to}
}

// PageTotal is what a page did in a period.
type PageTotal struct {
	ID          int32
	Path        string
	URL         string
	Section     string
	Clicks      int64
	Recent      int64 // clicks in the last 30 days of the period
	Impressions int64
	Brand       *int64 // nil: Google did not tell
	Known       int64  // clicks of the days when Google told brand clicks apart
	Sessions    int64
	Leads       int64
	Orders      int64
	Cents       int64
}

// crmMoney follows the money from a lead to its payments. A deal is first
// summed up by itself, then the deals of one lead, so nothing counts twice.
// Arguments: $1 site, $2 from, $3 to, $4 time zone, $5 window in days, $6 currency.
const crmMoney = `
	lead AS (
		SELECT lead_key, page_id, created_at, created_at + $5 * interval '24 hours' AS cutoff, qualified_at
		FROM leads WHERE site_id=$1 AND source='google' AND medium='organic'
			AND created_at >= ($2::date)::timestamp AT TIME ZONE $4 AND created_at < ($3::date + 1)::timestamp AT TIME ZONE $4),
	deal AS (
		SELECT l.lead_key, d.deal_key, coalesce(sum(p.cents), 0) AS cents
		FROM lead l JOIN deals d ON d.site_id=$1 AND d.lead_key=l.lead_key
		LEFT JOIN payments p ON p.site_id=$1 AND p.deal_key=d.deal_key AND p.currency=$6 AND p.posted_at >= l.created_at AND p.posted_at < l.cutoff
		GROUP BY 1, 2),
	paid AS (
		SELECT l.lead_key, l.page_id, coalesce(l.qualified_at < l.cutoff, false) AS qualified,
			count(d.deal_key) FILTER (WHERE d.cents > 0) AS sales, coalesce(sum(d.cents), 0) AS cents
		FROM lead l LEFT JOIN deal d USING (lead_key) GROUP BY l.lead_key, l.page_id, l.qualified_at, l.cutoff)`

// PageTotals adds up every page of a site over a period. Every source is summed
// on its own before they meet.
func (s *Store) PageTotals(ctx context.Context, site Site, p Period) ([]PageTotal, error) {
	args := []any{site.ID, p.From, p.To}
	money := `money AS (SELECT page_id, sum(sessions) AS sessions, 0 AS leads, sum(orders) AS orders, sum(cents) AS cents
		FROM landing_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 AND page_id IS NOT NULL GROUP BY page_id)`
	if site.Money == MoneyCRM {
		args = append(args, site.TimeZone, site.WindowDays, site.Currency)
		money = crmMoney + `, visits AS (SELECT page_id, sum(sessions) AS sessions FROM landing_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 AND page_id IS NOT NULL GROUP BY page_id),
			sold AS (SELECT page_id, count(*) AS leads, sum(sales) AS orders, sum(cents) AS cents FROM paid WHERE page_id IS NOT NULL GROUP BY page_id),
			money AS (SELECT page_id, coalesce(v.sessions, 0) AS sessions, coalesce(s.leads, 0) AS leads, coalesce(s.orders, 0) AS orders, coalesce(s.cents, 0) AS cents
				FROM visits v FULL JOIN sold s USING (page_id))`
	}
	rows, _ := s.pool.Query(ctx, `WITH `+money+`,
		clicks AS (SELECT page_id, sum(clicks) AS clicks, coalesce(sum(clicks) FILTER (WHERE day > $3::date - 30), 0) AS recent, sum(impressions) AS impressions,
				sum(brand_clicks) AS brand, coalesce(sum(clicks) FILTER (WHERE brand_clicks IS NOT NULL), 0) AS known
			FROM search_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 GROUP BY page_id)
		SELECT p.id, p.path, p.url, p.section, coalesce(c.clicks, 0), coalesce(c.recent, 0), coalesce(c.impressions, 0), c.brand, coalesce(c.known, 0),
			coalesce(m.sessions, 0), coalesce(m.leads, 0), coalesce(m.orders, 0), coalesce(m.cents, 0)::bigint
		FROM clicks c FULL JOIN money m USING (page_id) JOIN pages p ON p.id=page_id ORDER BY p.id`, args...)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PageTotal])
}

// Sums are the totals of a site over a period.
type Sums struct {
	Clicks      int64
	Impressions int64
	Sessions    int64
	Orders      int64
	Cents       int64
	AllSessions int64
	AllOrders   int64
	AllCents    int64
	Days        int64 // loaded days in the period
}

const sumColumns = `coalesce(sum(clicks), 0), coalesce(sum(impressions), 0), coalesce(sum(sessions), 0), coalesce(sum(orders), 0), coalesce(sum(cents), 0)::bigint,
	coalesce(sum(all_sessions), 0), coalesce(sum(all_orders), 0), coalesce(sum(all_cents), 0)::bigint`

// Sums adds up the totals of a period.
func (s *Store) Sums(ctx context.Context, site int32, p Period) (Sums, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+sumColumns+", count(*) FILTER (WHERE clicks IS NOT NULL AND sessions IS NOT NULL) FROM site_days WHERE site_id=$1 AND day BETWEEN $2 AND $3", site, p.From, p.To)
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Sums])
}

// Month is one calendar month of a site or of a page.
type Month struct {
	Start time.Time
	Sums
	SearchDays, AnalyticsDays int
}

// Months counts loaded days separately. A gap in one source can be hidden
// by a full month in the other.
func (s *Store) Months(ctx context.Context, site int32, from, to time.Time) ([]Month, error) {
	rows, _ := s.pool.Query(ctx, `SELECT date_trunc('month', day)::date, `+sumColumns+`,
		count(*) FILTER (WHERE clicks IS NOT NULL AND sessions IS NOT NULL), count(clicks), count(sessions)
		FROM site_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 GROUP BY 1 ORDER BY 1`, site, from, to)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Month, error) {
		var m Month
		err := row.Scan(&m.Start, &m.Clicks, &m.Impressions, &m.Sessions, &m.Orders, &m.Cents, &m.AllSessions, &m.AllOrders, &m.AllCents, &m.Days, &m.SearchDays, &m.AnalyticsDays)
		return m, err
	})
}

// SectionOrders counts orders by section, to see which of them fell.
func (s *Store) SectionOrders(ctx context.Context, site int32, p Period) (map[string]int64, error) {
	rows, _ := s.pool.Query(ctx, `SELECT p.section, sum(d.orders) FROM landing_days d JOIN pages p ON p.id=d.page_id
		WHERE d.site_id=$1 AND d.day BETWEEN $2 AND $3 GROUP BY 1`, site, p.From, p.To)
	found := map[string]int64{}
	var section string
	var orders int64
	_, err := pgx.ForEachRow(rows, []any{&section, &orders}, func() error {
		found[section] = orders
		return nil
	})
	return found, err
}

// ClickPeriod is what Google gave a page in four weeks.
type ClickPeriod struct {
	Page        int32 // 0 is the whole site
	Period      int   // 0 is the latest one
	Clicks      int64
	Impressions int64
	Position    *float64
}

// ClickPeriods adds up clicks by periods of four weeks back from the given day.
// Every period has the total of the site, and pages with at least the given
// clicks in one of the three periods before the latest have their own rows. The
// second result tells how many days of each period are loaded.
func (s *Store) ClickPeriods(ctx context.Context, site int32, last time.Time, periods int, least float64) ([]ClickPeriod, []int, error) {
	days := make([]int, periods)
	rows, _ := s.pool.Query(ctx, `SELECT ($2::date - day) / 28, count(*) FROM site_days
		WHERE site_id=$1 AND clicks IS NOT NULL AND day <= $2 AND day > $2::date - 28 * $3::integer GROUP BY 1`, site, last, periods)
	var period, loaded int
	if _, err := pgx.ForEachRow(rows, []any{&period, &loaded}, func() error { days[period] = loaded; return nil }); err != nil {
		return nil, nil, err
	}
	rows, _ = s.pool.Query(ctx, `WITH periods AS MATERIALIZED (
			SELECT page_id, ($2::date - day) / 28 AS period, sum(clicks) AS clicks, sum(impressions) AS impressions,
				(sum(position::float8 * impressions) / nullif(sum(impressions), 0))::float8 AS position
			FROM search_days WHERE site_id=$1 AND day <= $2 AND day > $2::date - 28 * $3::integer GROUP BY 1, 2)
		SELECT 0, period, sum(clicks)::bigint, sum(impressions)::bigint, NULL::float8 FROM periods GROUP BY period
		UNION ALL
		SELECT * FROM periods WHERE page_id IN (SELECT page_id FROM periods WHERE period BETWEEN 1 AND 3 AND clicks >= $4)
		ORDER BY 1, 2`, site, last, periods, least)
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ClickPeriod])
	return list, days, err
}

// Unlinked is the money that GA4 gave without a page.
func (s *Store) Unlinked(ctx context.Context, site int32, p Period) (Sums, error) {
	var x Sums
	err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(sessions), 0), coalesce(sum(orders), 0), coalesce(sum(cents), 0)::bigint
		FROM landing_days WHERE site_id=$1 AND day BETWEEN $2 AND $3 AND page_id IS NULL`, site, p.From, p.To).Scan(&x.Sessions, &x.Orders, &x.Cents)
	return x, err
}

// Page is one page of a site.
type Page struct {
	ID      int32
	Path    string
	URL     string
	Section string
}

// Page finds a page of a site.
func (s *Store) Page(ctx context.Context, site, id int32) (Page, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id, path, url, section FROM pages WHERE site_id=$1 AND id=$2", site, id)
	return one(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Page]))
}

// PageMonth is one calendar month of a page.
type PageMonth struct {
	Start       time.Time
	Clicks      int64
	Impressions int64
	Position    *float64
	Sessions    int64
	Orders      int64
	Cents       int64
}

// PageMonths gives the history of one page.
func (s *Store) PageMonths(ctx context.Context, site, page int32, from, to time.Time) ([]PageMonth, error) {
	rows, _ := s.pool.Query(ctx, `WITH clicks AS (
			SELECT date_trunc('month', day)::date AS month, sum(clicks) AS clicks, sum(impressions) AS impressions,
				(sum(position::float8 * impressions) / nullif(sum(impressions), 0))::float8 AS position
			FROM search_days WHERE site_id=$1 AND page_id=$2 AND day BETWEEN $3 AND $4 GROUP BY 1),
		money AS (SELECT date_trunc('month', day)::date AS month, sum(sessions) AS sessions, sum(orders) AS orders, sum(cents) AS cents
			FROM landing_days WHERE site_id=$1 AND page_id=$2 AND day BETWEEN $3 AND $4 GROUP BY 1)
		SELECT m::date, coalesce(c.clicks, 0), coalesce(c.impressions, 0), c.position, coalesce(s.sessions, 0), coalesce(s.orders, 0), coalesce(s.cents, 0)::bigint
		FROM generate_series(date_trunc('month', $3::date), $4::date, interval '1 month') m LEFT JOIN clicks c ON c.month=m LEFT JOIN money s ON s.month=m ORDER BY 1`, site, page, from, to)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PageMonth])
}

// ShopMonth is what the shop itself counted.
type ShopMonth struct {
	Month  time.Time
	Orders int32
	Cents  int64
}

// ShopMonths lists what a person typed in.
func (s *Store) ShopMonths(ctx context.Context, site int32) ([]ShopMonth, error) {
	rows, _ := s.pool.Query(ctx, "SELECT month, orders, cents FROM shop_months WHERE site_id=$1 ORDER BY month", site)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ShopMonth])
}

// SaveShopMonths applies the entire form together, including cleared months.
func (s *Store) SaveShopMonths(ctx context.Context, site int32, months []ShopMonth, clear []time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if len(clear) > 0 {
			if _, err := tx.Exec(ctx, "DELETE FROM shop_months WHERE site_id=$1 AND month=ANY($2::date[])", site, clear); err != nil {
				return err
			}
		}
		for _, m := range months {
			if _, err := tx.Exec(ctx, `INSERT INTO shop_months (site_id, month, orders, cents) VALUES ($1,$2,$3,$4)
				ON CONFLICT (site_id, month) DO UPDATE SET orders=excluded.orders, cents=excluded.cents`, site, m.Month, m.Orders, m.Cents); err != nil {
				return err
			}
		}
		return nil
	})
}
