package web

import (
	"encoding/json"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// What happens before the pages can open.
const (
	StepStart    = "start"
	StepFirst    = "start first"
	StepDatabase = "start database"
	StepDemo     = "start demo"
)

const readyPath = "/ready"

// StepText is a step in English, for a terminal.
func StepText(step string) string { return say(english, step) }

// Doorway shows that the program is starting while the database gets ready, and
// then gives its port to the program itself. So a window can open at once and
// never sees an error.
type Doorway struct {
	listener *net.TCPListener
	step     atomic.Pointer[string]
	leaving  atomic.Bool
	stopped  chan struct{}
}

// OpenDoorway answers on the port.
func OpenDoorway(listener net.Listener) *Doorway {
	d := &Doorway{listener: listener.(*net.TCPListener), stopped: make(chan struct{})}
	d.Say(StepStart)
	page := template.Must(template.ParseFS(files, "templates/start.html"))
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = page.Execute(w, struct {
			view
			Step  string
			Beams []struct{}
		}{view{Lang: languageOf(r)}, *d.step.Load(), make([]struct{}, 24)})
	})
	// The page asks here until the program itself answers.
	mux.HandleFunc("GET "+readyPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"step": say(languageOf(r), *d.step.Load())})
	})
	server := &http.Server{Handler: guard(mux), ReadHeaderTimeout: 5 * time.Second}
	// An open connection would stay with this server after the port is given away.
	server.SetKeepAlivesEnabled(false)
	go func() {
		defer close(d.stopped)
		_ = server.Serve(sharedListener{d})
	}()
	return d
}

// Say changes the text on the page.
func (d *Doorway) Say(step string) { d.step.Store(&step) }

// HandOver stops the page and gives the port back. New connections wait meanwhile.
func (d *Doorway) HandOver() (net.Listener, error) {
	d.leaving.Store(true)
	if err := d.listener.SetDeadline(time.Now()); err != nil {
		return nil, err
	}
	<-d.stopped
	return d.listener, d.listener.SetDeadline(time.Time{})
}

// sharedListener does not let the server close the port that is still needed.
type sharedListener struct{ *Doorway }

func (l sharedListener) Accept() (net.Conn, error) {
	connection, err := l.listener.Accept()
	if err != nil && l.leaving.Load() {
		return nil, net.ErrClosed
	}
	return connection, err
}

func (l sharedListener) Addr() net.Addr { return l.listener.Addr() }
func (sharedListener) Close() error     { return nil }
