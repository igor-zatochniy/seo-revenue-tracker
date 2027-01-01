// Package local lets the program live on an ordinary computer: it keeps the
// settings in a folder of the user and runs a PostgreSQL of its own, so there
// is nothing to install or to configure.
package local

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	folder      = "SEO Revenue Tracker"
	firstPort   = 8090
	maxLogBytes = 5 << 20
)

// ErrRunning means that another copy of the program uses the same folder.
var ErrRunning = errors.New("the program is running already")

// Settings of the program. Settings of a site are in the database.
type Settings struct {
	DatabasePassword string `json:"database_password"`
	Port             int    `json:"web_port"`
	// Empty fields mean that SEO Auditor is looked for on this computer.
	AuditorAddress string `json:"auditor_address,omitempty"`
	AuditorToken   string `json:"auditor_token,omitempty"`
	// KeepClicks stops the program from giving clicks and values to SEO Auditor.
	KeepClicks bool `json:"keep_clicks,omitempty"`
	// Author signs the reports for clients.
	Author Author `json:"author,omitzero"`
	// Window is where the window of the program stood the last time.
	Window *Placement `json:"window,omitempty"`
}

// Author is the person whom the client writes to.
type Author struct {
	Name    string `json:"name,omitempty"`
	Contact string `json:"contact,omitempty"`
}

// Placement is a place on the screen, in pixels.
type Placement struct {
	Left, Top, Right, Bottom int32
	Maximized                bool
}

// Home is the folder with everything that belongs to the user.
type Home struct {
	Dir string

	mu       sync.Mutex
	settings Settings
	unlock   func()
}

// Dir chooses the folder. A folder "data" next to the program makes it
// portable, for example on a USB stick.
func Dir() (string, error) {
	if dir := os.Getenv("TRACKER_HOME"); dir != "" {
		return filepath.Abs(dir)
	}
	if program, err := os.Executable(); err == nil {
		portable := filepath.Join(filepath.Dir(program), "data")
		if info, err := os.Stat(portable); err == nil && info.IsDir() {
			return portable, nil
		}
	}
	var base string
	var err error
	switch runtime.GOOS {
	case "windows": // the local profile, because a database must not travel over the network
		base, err = os.UserCacheDir()
	case "darwin":
		base, err = os.UserConfigDir()
	default:
		if base = os.Getenv("XDG_DATA_HOME"); base == "" {
			base, err = os.UserHomeDir()
			base = filepath.Join(base, ".local", "share")
		}
	}
	if err != nil {
		return "", fmt.Errorf("find the folder of the user: %w", err)
	}
	return filepath.Join(base, folder), nil
}

// Open prepares the folder and takes it for this copy of the program.
func Open(dir string) (*Home, error) {
	_, missing := os.Stat(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create the data folder: %w", err)
	}
	if errors.Is(missing, fs.ErrNotExist) {
		_ = protect(dir) // a USB stick may not know about permissions
	}
	h := &Home{Dir: dir}
	unlock, err := lockFile(h.Path("running.lock"))
	if err != nil {
		if errors.Is(err, ErrRunning) {
			_ = h.read() // to say where the other copy answers
			return h, err
		}
		return nil, err
	}
	h.unlock = unlock
	if err := h.read(); err != nil {
		unlock()
		return nil, fmt.Errorf("read settings.json: %w", err)
	}
	if h.settings.DatabasePassword == "" {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw)
		h.settings.DatabasePassword = hex.EncodeToString(raw)
		if err := h.save(); err != nil {
			unlock()
			return nil, err
		}
	}
	return h, nil
}

func (h *Home) read() error {
	raw, err := os.ReadFile(h.Path("settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &h.settings)
}

// save must be called with the lock held or before anybody else can write. The
// file appears at once, so a power cut cannot leave half of it.
func (h *Home) save() error {
	raw, err := json.MarshalIndent(h.settings, "", "  ")
	if err != nil {
		return err
	}
	draft := h.Path("settings.json.new")
	if err := os.WriteFile(draft, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(draft, h.Path("settings.json"))
}

// Close lets another copy of the program take the folder.
func (h *Home) Close() {
	if h.unlock != nil {
		h.unlock()
	}
}

// Path is a place in the folder.
func (h *Home) Path(name ...string) string {
	return filepath.Join(append([]string{h.Dir}, name...)...)
}

// Settings gives a copy of the settings.
func (h *Home) Settings() Settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.settings
}

// Change writes new settings.
func (h *Home) Change(change func(*Settings)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	change(&h.settings)
	return h.save()
}

// Listen takes the same port as the last time, so that bookmarks work, or the
// next one that is free.
func (h *Home) Listen() (net.Listener, error) {
	first := h.Settings().Port
	if first == 0 {
		first = firstPort
	}
	for port := first; port < first+20; port++ {
		listener, err := net.Listen("tcp4", address(port))
		if err != nil {
			continue
		}
		return listener, h.Change(func(s *Settings) { s.Port = port })
	}
	return nil, fmt.Errorf("ports %d to %d are all taken", first, first+19)
}

// Log opens the journal of the program.
func (h *Home) Log() (*os.File, error) { return openLog(h.Path("logs", "program.log")) }

func address(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func openLog(name string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(name); err == nil && info.Size() > maxLogBytes {
		_ = os.Rename(name, strings.TrimSuffix(name, ".log")+".old.log")
	}
	return os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}
