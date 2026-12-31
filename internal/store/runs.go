package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Sources of data, as import_runs names them.
const (
	SearchConsole = "search_console"
	Analytics     = "analytics"
	Auditor       = "auditor"
	Leads         = "leads"
	Deals         = "deals"
	Payments      = "payments"
)

// Run is one load from a source.
type Run struct {
	ID        int32
	Source    string
	Started   time.Time
	Finished  *time.Time
	First     *time.Time
	Last      *time.Time
	Rows      int32
	Problem   string // what went wrong, as the google package names it
	Details   string
	Notes     []string // what the source says about the quality of its data
	SiteID    int32
	SiteTitle string
}

// StartRun writes down that a load has begun.
func (s *Store) StartRun(ctx context.Context, site int32, source string) (int32, error) {
	var id int32
	err := s.pool.QueryRow(ctx, "INSERT INTO import_runs (site_id, source) VALUES ($1, $2) RETURNING id", site, source).Scan(&id)
	return id, err
}

// FinishRun writes down how a load ended.
func (s *Store) FinishRun(ctx context.Context, run Run) error {
	if run.Notes == nil {
		run.Notes = []string{}
	}
	_, err := s.pool.Exec(ctx, `UPDATE import_runs SET finished_at=now(), first_day=$2, last_day=$3, rows=$4, problem=nullif($5,''), details=nullif($6,''), notes=$7 WHERE id=$1`,
		run.ID, run.First, run.Last, run.Rows, run.Problem, run.Details, run.Notes)
	return err
}

// LastRuns gives the latest finished load of every source of a site.
func (s *Store) LastRuns(ctx context.Context, site int32) (map[string]Run, error) {
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT ON (r.source) r.id, r.source, r.started_at, r.finished_at, r.first_day, r.last_day, r.rows, coalesce(r.problem,''), coalesce(r.details,''), r.notes, r.site_id, t.name
		FROM import_runs r JOIN sites t ON t.id=r.site_id WHERE r.site_id=$1 AND r.finished_at IS NOT NULL ORDER BY r.source, r.id DESC`, site)
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Run])
	found := map[string]Run{}
	for _, run := range runs {
		found[run.Source] = run
	}
	return found, err
}

// Version counts completed loads. A long load can finish after another one
// with a higher ID, and both must invalidate the cached report.
func (s *Store) Version(ctx context.Context, site int32) (int32, error) {
	var version int32
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM import_runs WHERE site_id=$1 AND finished_at IS NOT NULL", site).Scan(&version)
	return version, err
}
