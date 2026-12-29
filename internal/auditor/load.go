package auditor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/pages"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// ErrNoAudit means that SEO Auditor has not checked this site yet.
var ErrNoAudit = errors.New("SEO Auditor has no finished audit of this site")

// newID makes a random UUID.
func newID() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	raw[6], raw[8] = raw[6]&0x0f|0x40, raw[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
}

// Load takes the latest audit of a site. An audit that is here already is read
// again only when asked to, because its plan can change after a recheck. With
// clicks, SEO Auditor first learns which pages had visitors.
func Load(ctx context.Context, s *store.Store, c *Client, site store.Site, clicks []Clicks, again bool) (loaded bool, err error) {
	sites, err := c.Sites(ctx)
	if err != nil {
		return false, err
	}
	home, _ := pages.Parse(site.Origin)
	latest, found := Latest(sites, home.Host)
	if !found {
		return false, ErrNoAudit
	}
	old, _, err := s.Audit(ctx, site.ID)
	if err != nil {
		return false, err
	}
	if old != nil && old.AuditID == latest.Latest.ID && !again {
		return false, nil
	}
	run, err := s.StartRun(ctx, site.ID, store.Auditor)
	if err != nil {
		return false, err
	}
	var sent int32
	if len(clicks) > 0 {
		// Without the clicks, the audit is still useful, so a refusal is not the end.
		if sent, err = c.Send(ctx, latest.Latest.ID, clicks); errors.Is(err, ErrOff) || errors.Is(err, ErrToken) {
			return false, errors.Join(err, s.FinishRun(ctx, store.Run{ID: run, Problem: "answer", Details: err.Error()}))
		}
	}
	audit, issues, err := c.Read(ctx, latest.Latest.ID)
	if err != nil {
		return false, errors.Join(err, s.FinishRun(ctx, store.Run{ID: run, Problem: "answer", Details: err.Error()}))
	}
	audit.ClicksSent = sent
	if err := s.SaveAudit(ctx, site.ID, audit, issues); err != nil {
		return false, err
	}
	rows := 0
	for _, issue := range issues {
		rows += len(issue.Addresses)
	}
	return true, s.FinishRun(ctx, store.Run{ID: run, Rows: int32(rows)})
}
