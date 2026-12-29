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

// SaveSite changes the settings of a site. With another GA4 property, the days
// from the old one would be wrong, so they go away and load again.
func (s *Store) SaveSite(ctx context.Context, site Site) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var changed bool
		err := tx.QueryRow(ctx, `SELECT coalesce(analytics,'')<>$2 OR coalesce(analytics_host,'')<>$3 OR query_pages<>$4 OR currency<>$5 AND $2<>''
			FROM sites WHERE id=$1 FOR UPDATE`, site.ID, site.Analytics, site.AnalyticsHost, site.QueryPages, site.Currency).Scan(&changed)
		if err != nil {
			_, err = one(0, err)
			return err
		}
		if changed {
			if err := forgetAnalytics(ctx, tx, site.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE sites SET name=$2, origin=$3, search_console=nullif($4,''), analytics=nullif($5,''), analytics_name=nullif($6,''), analytics_host=nullif($7,''),
			query_pages=$8, brand_split=$9, currency=$10, time_zone=$11, money=$12, window_days=$13, payments_until=$14 WHERE id=$1`,
			site.ID, site.Name, site.Origin, site.SearchConsole, site.Analytics, site.AnalyticsName, site.AnalyticsHost, site.QueryPages, site.BrandSplit,
			site.Currency, site.TimeZone, site.Money, site.WindowDays, site.PaymentsUntil)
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
