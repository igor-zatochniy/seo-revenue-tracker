package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Where the money of a site comes from.
const (
	MoneyGA4 = "ga4" // purchases in GA4
	MoneyCRM = "crm" // payments of deals that began with a lead from the site
)

// Site is one website with its Google resources. Empty fields are not connected.
type Site struct {
	ID            int32
	Name          string
	Origin        string
	SearchConsole string
	Analytics     string
	AnalyticsName string
	AnalyticsHost string
	QueryPages    bool
	BrandSplit    bool
	Currency      string
	TimeZone      string
	Money         string
	WindowDays    int
	PaymentsUntil *time.Time
}

// Location is the clock used for report dates and CRM timestamps without an offset.
func (site Site) Location() *time.Location {
	zone, err := time.LoadLocation(site.TimeZone)
	if err != nil {
		return time.UTC
	}
	return zone
}

const siteColumns = `id, name, origin, coalesce(search_console,'') AS search_console, coalesce(analytics,'') AS analytics,
	coalesce(analytics_name,'') AS analytics_name, coalesce(analytics_host,'') AS analytics_host, query_pages, brand_split,
	currency, time_zone, money, window_days, payments_until`

// Sites lists all sites by name.
func (s *Store) Sites(ctx context.Context) ([]Site, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+siteColumns+" FROM sites ORDER BY name, id")
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Site])
}

// Site finds one site.
func (s *Store) Site(ctx context.Context, id int32) (Site, error) {
	rows, _ := s.pool.Query(ctx, "SELECT "+siteColumns+" FROM sites WHERE id=$1", id)
	return one(pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Site]))
}

func one[T any](value T, err error) (T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return value, err
}

// AddSite keeps a new site and gives its number.
func (s *Store) AddSite(ctx context.Context, site Site) (int32, error) {
	var id int32
	err := s.pool.QueryRow(ctx, `INSERT INTO sites (name, origin, search_console, analytics, analytics_name, analytics_host, query_pages, brand_split, currency, time_zone, money, window_days, payments_until)
		VALUES ($1, $2, nullif($3,''), nullif($4,''), nullif($5,''), nullif($6,''), $7, $8, $9, $10, $11, $12, $13) RETURNING id`,
		site.Name, site.Origin, site.SearchConsole, site.Analytics, site.AnalyticsName, site.AnalyticsHost, site.QueryPages, site.BrandSplit,
		site.Currency, site.TimeZone, site.Money, site.WindowDays, site.PaymentsUntil).Scan(&id)
	return id, err
}

// SaveSite updates the user settings. The collector and CRM import may have
// changed the origin, filters, brand coverage or payment date in the meantime.
func (s *Store) SaveSite(ctx context.Context, site Site) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var property, currency string
		err := tx.QueryRow(ctx, `SELECT coalesce(analytics,''), currency FROM sites WHERE id=$1 FOR UPDATE`, site.ID).Scan(&property, &currency)
		if err != nil {
			_, err = one(0, err)
			return err
		}
		if property != site.Analytics || site.Analytics != "" && currency != site.Currency {
			if err := forgetAnalytics(ctx, tx, site.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE sites SET name=$2, analytics=nullif($3,''), analytics_name=nullif($4,''),
			currency=$5, time_zone=$6, money=$7, window_days=$8,
			analytics_host=CASE WHEN $9 THEN NULL ELSE analytics_host END,
			query_pages=CASE WHEN $9 THEN false ELSE query_pages END WHERE id=$1`,
			site.ID, site.Name, site.Analytics, site.AnalyticsName, site.Currency, site.TimeZone, site.Money, site.WindowDays, property != site.Analytics)
		return err
	})
}

// SetOrigin records the web address discovered in Search Console.
func (s *Store) SetOrigin(ctx context.Context, id int32, origin string) error {
	_, err := s.pool.Exec(ctx, "UPDATE sites SET origin=$2 WHERE id=$1", id, origin)
	return err
}

// SetBrandSplit records whether the loaded history includes brand clicks.
func (s *Store) SetBrandSplit(ctx context.Context, id int32, split bool) error {
	_, err := s.pool.Exec(ctx, "UPDATE sites SET brand_split=$2 WHERE id=$1", id, split)
	return err
}

// ErrAnalyticsChanged means a report arrived after the settings had changed.
var ErrAnalyticsChanged = errors.New("GA4 settings changed during the load")

// Lock the site only while saving. SaveSite must either clear this report
// afterwards or finish first, in which case we discard the stale response.
func lockAnalytics(ctx context.Context, tx pgx.Tx, site Site) error {
	var same bool
	err := tx.QueryRow(ctx, `SELECT coalesce(analytics,'')=$2 AND currency=$3 AND coalesce(analytics_host,'')=$4 AND query_pages=$5
		FROM sites WHERE id=$1 FOR UPDATE`, site.ID, site.Analytics, site.Currency, site.AnalyticsHost, site.QueryPages).Scan(&same)
	if err != nil {
		_, err = one(0, err)
		return err
	}
	if !same {
		return ErrAnalyticsChanged
	}
	return nil
}

// SetAnalyticsFilters saves the filters discovered before the first report.
func (s *Store) SetAnalyticsFilters(ctx context.Context, before Site, host string, query bool) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockAnalytics(ctx, tx, before); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE sites SET analytics_host=nullif($2,''), query_pages=$3 WHERE id=$1`, before.ID, host, query)
		return err
	})
}

func forgetAnalytics(ctx context.Context, tx pgx.Tx, site int32) error {
	if _, err := tx.Exec(ctx, "DELETE FROM landing_days WHERE site_id=$1", site); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE site_days SET sessions=NULL, orders=NULL, cents=NULL, all_sessions=NULL, all_orders=NULL, all_cents=NULL WHERE site_id=$1`, site)
	return err
}

// DeleteSite removes a site with everything that belongs to it.
func (s *Store) DeleteSite(ctx context.Context, id int32) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM sites WHERE id=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}
