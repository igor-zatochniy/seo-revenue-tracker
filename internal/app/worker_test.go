package app

import (
	"testing"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/collect"
)

func TestSettingsChangeQueuesOneMoreLoad(t *testing.T) {
	w := newWorker(nil, collect.New(nil, nil), nil)
	const site = 1
	w.Start(site)
	w.Start(site)
	if len(w.queue) != 1 {
		t.Fatal("duplicate request before the load")
	}
	w.setActive(<-w.queue)
	if _, busy := w.Progress(site); !busy {
		t.Error("active load is invisible")
	}
	w.Start(site)
	w.Start(site)
	w.setActive(0)
	if _, busy := w.Progress(site); !busy || len(w.queue) != 1 {
		t.Fatal("expected one pending reload")
	}
	w.setActive(<-w.queue)
	w.setActive(0)
	if _, busy := w.Progress(site); busy {
		t.Error("site still busy after the reload")
	}
}
