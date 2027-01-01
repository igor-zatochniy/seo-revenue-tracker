package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/crm"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/report"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

const (
	maxUpload  = 100 << 20
	uploadLife = 30 * time.Minute
)

type leadsPage struct {
	numbers
	Groups  *report.Groups
	Later   string
	Verdict string
	Window  int
	Windows []int
	Until   string
	UpTo    string // no payment can be from tomorrow
}

func (s *server) leads(w http.ResponseWriter, r *http.Request, v view) error {
	n, err := s.numbers(r, v, "leads")
	if err != nil {
		return err
	}
	p := leadsPage{numbers: n, Window: v.Site.WindowDays, Windows: []int{30, 60, 90}, UpTo: s.now().In(v.Site.Location()).Format(time.DateOnly)}
	if window, _ := strconv.Atoi(r.URL.Query().Get("window")); window == 30 || window == 60 || window == 90 {
		p.Window = window
	}
	if v.Site.PaymentsUntil != nil {
		p.Until = v.Site.PaymentsUntil.Format(time.DateOnly)
	}
	groups, ready, err := report.LastGroups(r.Context(), s.Store, v.Site, p.Window, nil)
	if err != nil {
		return err
	}
	if p.Groups = groups; groups == nil {
		p.Site.WindowDays = p.Window
		p.Later = p.groupsWait(ready)
	} else {
		p.Verdict = p.dealsVerdict(groups.Total.Before.Sales, groups.Total.Now.Sales)
	}
	s.show(w, r, http.StatusOK, "leads", p)
	return nil
}

// upload waits between the preview and the decision of the person.
type upload struct {
	site    store.Site
	files   []*crm.File
	preview []store.Imported
	at      time.Time
}

type previewFile struct {
	*crm.File
	Name   string
	Done   store.Imported
	Failed string
}

type previewPage struct {
	numbers
	Files     []previewFile
	Token     string
	Good      bool // there is something to save
	Conflicts bool
}

func (s *server) takeFiles(w http.ResponseWriter, r *http.Request, v view) error {
	zone := v.Site.Location()
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		back(w, r, at(v.Site, "leads"), "failed", "file large")
		return nil
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	n, err := s.numbers(r, v, "leads")
	if err != nil {
		return err
	}
	p := previewPage{numbers: n}
	u := upload{site: v.Site, at: s.now()}
	for _, header := range r.MultipartForm.File["files"] {
		if header.Filename == "" {
			continue
		}
		next := previewFile{Name: header.Filename}
		file, err := header.Open()
		if err != nil {
			return err
		}
		next.File, err = crm.Read(file, zone)
		_ = file.Close()
		switch {
		case errors.Is(err, crm.ErrUnknown):
			next.Failed = v.T("file unknown")
		case errors.Is(err, crm.ErrDuplicateColumn):
			next.Failed = v.T("file duplicate")
		case errors.Is(err, crm.ErrEncoding):
			next.Failed = v.T("file encoding")
		case errors.Is(err, crm.ErrTooLarge):
			next.Failed = v.T("file large")
		case err != nil:
			next.Failed = v.T("file broken", err)
		default:
			u.files = append(u.files, next.File)
		}
		p.Files = append(p.Files, next)
	}
	if len(p.Files) == 0 {
		back(w, r, at(v.Site, "leads"), "failed", "file none")
		return nil
	}
	done, err := s.Store.Import(r.Context(), v.Site, u.files, false, false)
	if err != nil {
		return err
	}
	for i, k := 0, 0; i < len(p.Files); i++ {
		if p.Files[i].Failed == "" {
			p.Files[i].Done = done[k]
			p.Good = p.Good || done[k].New+done[k].Changed+len(done[k].Conflicts) > 0
			p.Conflicts = p.Conflicts || len(done[k].Conflicts) > 0
			k++
		}
	}
	if p.Good {
		u.preview = done
		p.Token = s.keep(u)
	}
	s.show(w, r, http.StatusOK, "preview", p)
	return nil
}

func (s *server) keep(u upload) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, old := range s.uploads {
		if u.at.Sub(old.at) > uploadLife {
			delete(s.uploads, token)
		}
	}
	token := rand.Text()
	s.uploads[token] = u
	return token
}

func (s *server) saveFiles(w http.ResponseWriter, r *http.Request, v view) error {
	token := r.FormValue("token")
	s.mu.Lock()
	u, there := s.uploads[token]
	delete(s.uploads, token)
	s.mu.Unlock()
	if !there || u.site.ID != v.Site.ID || s.now().Sub(u.at) > uploadLife {
		back(w, r, at(v.Site, "leads"), "failed", "file expired")
		return nil
	}
	err := s.Store.SavePreview(r.Context(), u.site, u.files, u.preview, r.FormValue("overwrite") != "")
	if errors.Is(err, store.ErrPreviewChanged) {
		back(w, r, at(v.Site, "leads"), "failed", "file changed")
		return nil
	}
	if err != nil {
		return err
	}
	back(w, r, at(v.Site, "leads"), "done", "file saved")
	return nil
}

func (s *server) saveUntil(w http.ResponseWriter, r *http.Request, v view) error {
	day, err := time.Parse(time.DateOnly, r.FormValue("until"))
	if err != nil {
		back(w, r, at(v.Site, "leads"), "", "")
		return nil
	}
	if today := store.Day(s.now().In(v.Site.Location())); day.After(today) {
		day = today
	}
	if err := s.Store.SetPaymentsUntil(r.Context(), v.Site.ID, day); err != nil {
		return err
	}
	back(w, r, at(v.Site, "leads"), "done", "saved")
	return nil
}
