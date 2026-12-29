package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Audit is the latest audit of a site from SEO Auditor.
type Audit struct {
	ID         int32
	AuditID    string
	Audited    time.Time
	Loaded     time.Time
	Score      *float32
	Pages      int32
	ClicksSent int32
}

// Issue is a problem that the audit found.
type Issue struct {
	ID        int32
	Code      string // noindex or noindex-medium
	Kind      string // noindex
	Priority  string
	Title     string
	Action    string
	Reason    string
	Fix       string
	Weight    float32
	Points    float32
	Pages     int32
	WholeSite bool
	Review    bool
	Affected  []int32     // pages that have data
	Addresses []IssuePage // only when an audit is saved
}

// IssuePage is an address with a problem.
type IssuePage struct {
	Key     string
	URL     string
	Details string
	Page    int32 // 0: no data about this address
}

// SaveAudit puts a new audit in place of the previous one.
func (s *Store) SaveAudit(ctx context.Context, site int32, audit Audit, issues []Issue) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM audits WHERE site_id=$1", site); err != nil {
			return err
		}
		var id int32
		if err := tx.QueryRow(ctx, `INSERT INTO audits (site_id, audit_id, audited_at, score, pages, clicks_sent) VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
			site, audit.AuditID, audit.Audited, audit.Score, audit.Pages, audit.ClicksSent).Scan(&id); err != nil {
			return err
		}
		for _, issue := range issues {
			var number int32
			if err := tx.QueryRow(ctx, `INSERT INTO audit_issues (audit_id, code, kind, priority, title, action, reason, fix, weight, points, pages, whole_site, review)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`, id, issue.Code, issue.Kind, issue.Priority, issue.Title, issue.Action, issue.Reason, issue.Fix,
				issue.Weight, issue.Points, issue.Pages, issue.WholeSite, issue.Review).Scan(&number); err != nil {
				return err
			}
			if _, err := tx.CopyFrom(ctx, pgx.Identifier{"audit_issue_pages"}, []string{"issue_id", "key", "url", "details"}, pgx.CopyFromSlice(len(issue.Addresses), func(i int) ([]any, error) {
				p := issue.Addresses[i]
				return []any{number, p.Key, p.URL, p.Details}, nil
			})); err != nil {
				return err
			}
		}
		return nil
	})
}

// Audit reads the latest audit with its problems. Without one, the first
// result is nil.
func (s *Store) Audit(ctx context.Context, site int32) (*Audit, []Issue, error) {
	rows, _ := s.pool.Query(ctx, "SELECT id, audit_id::text, audited_at, loaded_at, score, pages, clicks_sent FROM audits WHERE site_id=$1", site)
	audit, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Audit])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	rows, _ = s.pool.Query(ctx, `SELECT i.id, i.code, i.kind, i.priority, i.title, i.action, i.reason, i.fix, i.weight, i.points, i.pages, i.whole_site, i.review,
			coalesce(array_agg(DISTINCT p.id) FILTER (WHERE p.id IS NOT NULL), '{}')
		FROM audit_issues i LEFT JOIN audit_issue_pages a ON a.issue_id=i.id LEFT JOIN pages p ON p.site_id=$1 AND md5(p.key)=md5(a.key)
		WHERE i.audit_id=$2 GROUP BY i.id ORDER BY i.id`, site, audit.ID)
	issues, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Issue, error) {
		var i Issue
		err := row.Scan(&i.ID, &i.Code, &i.Kind, &i.Priority, &i.Title, &i.Action, &i.Reason, &i.Fix, &i.Weight, &i.Points, &i.Pages, &i.WholeSite, &i.Review, &i.Affected)
		return i, err
	})
	return &audit, issues, err
}

// IssuePages lists the addresses of one problem.
func (s *Store) IssuePages(ctx context.Context, site int32, code string) ([]IssuePage, error) {
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT ON (a.key) a.key, a.url, a.details, coalesce(p.id, 0) FROM audits t JOIN audit_issues i ON i.audit_id=t.id
		JOIN audit_issue_pages a ON a.issue_id=i.id LEFT JOIN pages p ON p.site_id=$1 AND md5(p.key)=md5(a.key)
		WHERE t.site_id=$1 AND i.code=$2 ORDER BY a.key`, site, code)
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IssuePage])
}

// PageIssues lists the problems of one page.
func (s *Store) PageIssues(ctx context.Context, site, page int32) ([]string, error) {
	rows, _ := s.pool.Query(ctx, `SELECT DISTINCT i.code FROM audits t JOIN audit_issues i ON i.audit_id=t.id JOIN audit_issue_pages a ON a.issue_id=i.id
		JOIN pages p ON p.site_id=$1 AND md5(p.key)=md5(a.key) WHERE t.site_id=$1 AND p.id=$2 ORDER BY 1`, site, page)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
