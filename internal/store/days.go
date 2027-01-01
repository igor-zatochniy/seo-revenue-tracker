package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
)

// Index gives pages their numbers. One load asks for the same pages again and
// again, so the answers stay in memory.
type Index struct {
	db   database
	site int32
	ids  map[string]int32
}

// database is the pool or a transaction.
type database interface {
	Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
}

// Index reads the pages of a site that are known already.
func (s *Store) Index(ctx context.Context, site int32) (*Index, error) {
	return index(ctx, s.pool, site)
}

func index(ctx context.Context, db database, site int32) (*Index, error) {
	i := &Index{db: db, site: site, ids: map[string]int32{}}
	return i, i.read(ctx, "SELECT key, id FROM pages WHERE site_id=$1", site)
}

func (i *Index) read(ctx context.Context, query string, args ...any) error {
	rows, _ := i.db.Query(ctx, query, args...)
	var key string
	var id int32
	_, err := pgx.ForEachRow(rows, []any{&key, &id}, func() error {
		i.ids[key] = id
		return nil
	})
	return err
}

// Add makes sure that every address has a number. The first spelling of an
// address stays, so the most visited ones should come first.
func (i *Index) Add(ctx context.Context, addresses []pages.Address) error {
	var keys, paths, urls, sections []string
	fresh := map[string]bool{}
	for _, a := range addresses {
		if _, known := i.ids[a.Key]; known || fresh[a.Key] {
			continue
		}
		fresh[a.Key] = true
		keys, paths = append(keys, a.Key), append(paths, a.Path)
		urls, sections = append(urls, a.URL), append(sections, a.Section)
	}
	if len(keys) == 0 {
		return nil
	}
	_, err := i.db.Exec(ctx, `INSERT INTO pages (site_id, key, path, url, section)
		SELECT $1, * FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) ON CONFLICT (site_id, md5(key)) DO NOTHING`, i.site, keys, paths, urls, sections)
	if err != nil {
		return err
	}
	return i.read(ctx, "SELECT p.key, p.id FROM unnest($2::text[]) k JOIN pages p ON p.site_id=$1 AND md5(p.key)=md5(k)", i.site, keys)
}

// ID is the number of a page, or 0 if the site has no such page.
func (i *Index) ID(key string) int32 { return i.ids[key] }

// SearchRow is a page on one day in Search Console.
type SearchRow struct {
	Page        int32
	Clicks      int32
	Impressions int32
	Position    float32
	Brand       *int32
}

// SearchTotal is the whole property on one day.
type SearchTotal struct{ Clicks, Impressions int32 }

// SaveSearchDay replaces a day from Search Console. Either the whole day is
// new, or the old one stays.
func (s *Store) SaveSearchDay(ctx context.Context, site int32, day time.Time, total SearchTotal, rows []SearchRow) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM search_days WHERE site_id=$1 AND day=$2", site, day); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"search_days"}, []string{"site_id", "day", "page_id", "clicks", "impressions", "position", "brand_clicks"},
			pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
				r := rows[i]
				return []any{site, day, r.Page, r.Clicks, r.Impressions, r.Position, r.Brand}, nil
			})); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO site_days (site_id, day, clicks, impressions) VALUES ($1,$2,$3,$4)
			ON CONFLICT (site_id, day) DO UPDATE SET clicks=excluded.clicks, impressions=excluded.impressions`, site, day, total.Clicks, total.Impressions)
		return err
	})
}

// LandingRow is a landing page on one day in GA4. Page 0 collects the money
// that GA4 gave without a page.
type LandingRow struct {
	Day      time.Time
	Page     int32
	Sessions int32
	Orders   int32
	Cents    int64
}

// LandingTotal is the whole property on one day: from Google and from all channels.
type LandingTotal struct {
	Day         time.Time
	Sessions    int32
	Orders      int32
	Cents       int64
	AllSessions int32
	AllOrders   int32
	AllCents    int64
}

// SaveLandingDays replaces a span of days from GA4. A day without visits is
// loaded, too, so it gets zeros.
func (s *Store) SaveLandingDays(ctx context.Context, source Site, from, to time.Time, totals []LandingTotal, rows []LandingRow) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockAnalytics(ctx, tx, source); err != nil {
			return err
		}
		site := source.ID
		if _, err := tx.Exec(ctx, "DELETE FROM landing_days WHERE site_id=$1 AND day BETWEEN $2 AND $3", site, from, to); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"landing_days"}, []string{"site_id", "day", "page_id", "sessions", "orders", "cents"},
			pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
				r := rows[i]
				var page *int32
				if r.Page != 0 {
					page = &r.Page
				}
				return []any{site, r.Day, page, r.Sessions, r.Orders, r.Cents}, nil
			})); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO site_days (site_id, day, sessions, orders, cents, all_sessions, all_orders, all_cents)
			SELECT $1, d::date, 0, 0, 0, 0, 0, 0 FROM generate_series($2::date, $3::date, interval '1 day') d
			ON CONFLICT (site_id, day) DO UPDATE SET sessions=0, orders=0, cents=0, all_sessions=0, all_orders=0, all_cents=0`, site, from, to); err != nil {
			return err
		}
		batch := &pgx.Batch{}
		for _, t := range totals {
			batch.Queue(`UPDATE site_days SET sessions=$3, orders=$4, cents=$5, all_sessions=$6, all_orders=$7, all_cents=$8 WHERE site_id=$1 AND day=$2`,
				site, t.Day, t.Sessions, t.Orders, t.Cents, t.AllSessions, t.AllOrders, t.AllCents)
		}
		return tx.SendBatch(ctx, batch).Close()
	})
}

// LoadedDays are the days that a source has given already.
func (s *Store) LoadedDays(ctx context.Context, site int32, source string) (map[time.Time]bool, error) {
	column := map[string]string{SearchConsole: "clicks", Analytics: "sessions"}[source]
	rows, _ := s.pool.Query(ctx, "SELECT day FROM site_days WHERE site_id=$1 AND "+column+" IS NOT NULL", site)
	days := map[time.Time]bool{}
	var day time.Time
	_, err := pgx.ForEachRow(rows, []any{&day}, func() error {
		days[day] = true
		return nil
	})
	return days, err
}

// QueryShare is the part of clicks that goes to addresses with parameters. In
// an old shop, every product may be /product?id=5.
func (s *Store) QueryShare(ctx context.Context, site int32) (float64, error) {
	var share float64
	err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(d.clicks) FILTER (WHERE p.key LIKE '%?%')::float8 / nullif(sum(d.clicks), 0), 0)
		FROM search_days d JOIN pages p ON p.id=d.page_id WHERE d.site_id=$1`, site).Scan(&share)
	return share, err
}

// Landings lists the pages of a site by path, which is what follows the host in
// a key: empty for the home page. GA4 gives only the path, and a domain with a
// blog on a subdomain can have the same one twice. The page with the most
// clicks gets it.
func (s *Store) Landings(ctx context.Context, site int32) (map[string]int32, error) {
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT ON (path) path, id FROM (
			SELECT regexp_replace(p.key, '^[^/?]+', '') AS path, p.id, coalesce(c.clicks, 0) AS clicks
			FROM pages p LEFT JOIN (SELECT page_id, sum(clicks) AS clicks FROM search_days WHERE site_id=$1 GROUP BY 1) c ON c.page_id=p.id
			WHERE p.site_id=$1) t ORDER BY path, clicks DESC, id`, site)
	found := map[string]int32{}
	var path string
	var id int32
	_, err := pgx.ForEachRow(rows, []any{&path, &id}, func() error {
		found[path] = id
		return nil
	})
	return found, err
}
