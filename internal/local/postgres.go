package local

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const (
	databaseUser = "tracker"
	databaseName = "seo_revenue_tracker"
	oldest       = 15 // the first version with NULLS NOT DISTINCT
	newest       = 18
)

// ErrNoPostgres means that there is no PostgreSQL to run.
var ErrNoPostgres = errors.New("PostgreSQL 15 or newer was not found")

// Database is a PostgreSQL that belongs to the program. It listens only on this
// computer and on a port of its own, so it is in nobody's way.
type Database struct {
	bin      string // the folder with initdb, pg_ctl, and postgres
	data     string
	log      string
	password string
	port     int
}

// Database finds PostgreSQL for the data in the folder. Data of one version
// opens only with the same version.
func (h *Home) Database(ctx context.Context) (*Database, error) {
	d := &Database{data: h.Path("database"), log: h.Path("logs", "database.log"), password: h.Settings().DatabasePassword}
	want := 0
	if raw, err := os.ReadFile(filepath.Join(d.data, "PG_VERSION")); err == nil {
		want, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	for _, bin := range places() {
		if version := versionOf(ctx, bin); version >= oldest && (want == 0 || version == want) {
			d.bin = bin
			return d, nil
		}
	}
	if want != 0 {
		return nil, fmt.Errorf("%w: the data in %s needs version %d", ErrNoPostgres, d.data, want)
	}
	return nil, ErrNoPostgres
}

// places lists folders where PostgreSQL usually is, the best first.
func places() []string {
	if bin := os.Getenv("TRACKER_PGSQL"); bin != "" {
		return []string{bin}
	}
	var found []string
	if program, err := os.Executable(); err == nil {
		found = append(found, filepath.Join(filepath.Dir(program), "pgsql", "bin"))
	}
	for version := newest; version >= oldest; version-- {
		v := strconv.Itoa(version)
		switch runtime.GOOS {
		case "windows":
			found = append(found, filepath.Join(os.Getenv("ProgramFiles"), "PostgreSQL", v, "bin"))
		case "darwin":
			found = append(found, "/opt/homebrew/opt/postgresql@"+v+"/bin", "/usr/local/opt/postgresql@"+v+"/bin", "/Applications/Postgres.app/Contents/Versions/"+v+"/bin")
		default:
			found = append(found, "/usr/lib/postgresql/"+v+"/bin", "/usr/pgsql-"+v+"/bin")
		}
	}
	if path, err := exec.LookPath("pg_ctl"); err == nil {
		found = append(found, filepath.Dir(path))
	}
	return slices.DeleteFunc(found, func(bin string) bool {
		_, err := os.Stat(filepath.Join(bin, program("initdb")))
		return err != nil
	})
}

func program(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// versionOf reads "postgres (PostgreSQL) 16.10".
func versionOf(ctx context.Context, bin string) int {
	command := exec.CommandContext(ctx, systemPath(filepath.Join(bin, program("postgres"))), "--version")
	hideConsole(command)
	raw, err := command.Output()
	if err != nil {
		return 0
	}
	_, text, _ := strings.Cut(string(raw), "(PostgreSQL) ")
	digits := strings.IndexFunc(text, func(r rune) bool { return r < '0' || r > '9' })
	version, _ := strconv.Atoi(text[:max(digits, 0)])
	return version
}

// IsNew says that the first start still has to make the database.
func (d *Database) IsNew() bool {
	_, err := os.Stat(filepath.Join(d.data, "PG_VERSION"))
	return errors.Is(err, fs.ErrNotExist)
}

// Start runs the database and gives its address.
func (d *Database) Start(ctx context.Context) (string, error) {
	if d.IsNew() {
		if err := d.create(ctx); err != nil {
			return "", fmt.Errorf("create the database: %w", err)
		}
	}
	// If the program was killed, its database still runs: only the port is needed.
	if d.run(ctx, "pg_ctl", "status", "--pgdata="+systemPath(d.data)) == nil {
		d.port = d.lastPort()
	}
	if d.port == 0 {
		if err := d.launch(ctx); err != nil {
			return "", fmt.Errorf("start the database: %w", err)
		}
	}
	return d.address(databaseName), d.prepare(ctx)
}

func (d *Database) address(name string) string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(databaseUser, d.password), Host: address(d.port), Path: "/" + name, RawQuery: "sslmode=disable"}
	return u.String()
}

// create prepares the database under another name, so an interrupted first start
// does not leave half of it.
func (d *Database) create(ctx context.Context) error {
	draft, secret := d.data+".new", d.data+".password"
	if err := errors.Join(os.RemoveAll(draft), os.MkdirAll(draft, 0o700), os.WriteFile(secret, []byte(d.password), 0o600)); err != nil {
		return err
	}
	defer os.Remove(secret)
	if err := readablePath(draft, d.bin); err != nil {
		return err
	}
	args := []string{"--pgdata=" + systemPath(draft), "--username=" + databaseUser, "--pwfile=" + systemPath(secret), "--auth=scram-sha-256", "--encoding=UTF8", "--locale=C"}
	share, remove, err := plainShare(filepath.Join(filepath.Dir(d.bin), "share"), plainFolders())
	if err != nil {
		return err
	}
	defer remove()
	if share != "" {
		args = append(args, "-L", share)
	}
	if err = d.run(ctx, "initdb", args...); err != nil {
		return err
	}
	// An antivirus can hold new files for a moment.
	for range 20 {
		if err = os.Rename(draft, d.data); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// plainShare gives initdb its files in a folder with a name of plain letters.
// initdb puts the path into an SQL command in the language of Windows, but the
// database expects UTF-8, so for "C:\Users\Ігор" it would fail. The short name of
// the folder does not always help: Windows can be set not to make them. An empty
// path means that no copy is needed.
func plainShare(source string, folders []string) (share string, remove func(), err error) {
	remove = func() {}
	if _, err = os.Stat(source); err != nil || isPlain(systemPath(source)) {
		return "", remove, nil
	}
	for _, folder := range folders {
		if folder == "" || !isPlain(folder) {
			continue
		}
		var temporary string
		if temporary, err = os.MkdirTemp(folder, "SEO Revenue Tracker "); err != nil {
			continue
		}
		clean := func() { _ = os.RemoveAll(temporary) }
		// The database is made from these files, so other users must not change them.
		if err = protect(temporary); err == nil {
			if err = os.CopyFS(filepath.Join(temporary, "share"), os.DirFS(source)); err == nil {
				return filepath.Join(temporary, "share"), clean, nil
			}
		}
		clean()
	}
	return "", remove, fmt.Errorf("copy the files of the database to a folder with a name of Latin letters: %w", cmp.Or(err, fs.ErrNotExist))
}

func isPlain(path string) bool {
	return !strings.ContainsFunc(path, func(r rune) bool { return r > unicode.MaxASCII })
}

func (d *Database) launch(ctx context.Context) error {
	listener, err := net.Listen("tcp4", address(0))
	if err != nil {
		return err
	}
	d.port = listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	options := []string{"-p " + strconv.Itoa(d.port)}
	for _, option := range []string{"listen_addresses=127.0.0.1", "unix_socket_directories=", "max_connections=20", "shared_buffers=128MB", "work_mem=32MB",
		"wal_level=minimal", "max_wal_senders=0", "log_min_messages=warning"} {
		options = append(options, "-c "+option)
	}
	return d.run(ctx, "pg_ctl", "start", "--wait", "--timeout=90", "--pgdata="+systemPath(d.data), "--options="+strings.Join(options, " "))
}

// Stop closes the database. The data stays.
func (d *Database) Stop(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(d.data, "postmaster.pid")); err != nil {
		return nil
	}
	return d.run(ctx, "pg_ctl", "stop", "--wait", "--timeout=60", "--mode=fast", "--pgdata="+systemPath(d.data))
}

// lastPort is in the fourth line of postmaster.pid.
func (d *Database) lastPort() int {
	raw, err := os.ReadFile(filepath.Join(d.data, "postmaster.pid"))
	lines := strings.Split(string(raw), "\n")
	if err != nil || len(lines) < 4 {
		return 0
	}
	port, _ := strconv.Atoi(strings.TrimSpace(lines[3]))
	return port
}

func (d *Database) prepare(ctx context.Context) error {
	// After a power cut, PostgreSQL first repairs itself and answers later.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var db *pgx.Conn
	for {
		var err error
		if db, err = pgx.Connect(ctx, d.address("postgres")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the database does not answer: %w", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
	defer db.Close(context.WithoutCancel(ctx))
	var there bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname=$1)", databaseName).Scan(&there); err != nil || there {
		return err
	}
	_, err := db.Exec(ctx, "CREATE DATABASE "+databaseName)
	return err
}

// run writes the output into a file: with a pipe, pg_ctl would not end while
// the database itself runs.
func (d *Database) run(ctx context.Context, name string, args ...string) error {
	log, err := openLog(d.log)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.CommandContext(ctx, systemPath(filepath.Join(d.bin, program(name))), args...)
	command.Env = append(os.Environ(), "LC_ALL=C", "LC_MESSAGES=C")
	command.Stdout, command.Stderr = log, log
	hideConsole(command)
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s: %w, see %s", name, err, d.log)
	}
	return nil
}
