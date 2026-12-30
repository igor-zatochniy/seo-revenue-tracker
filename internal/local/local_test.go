package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSettingsStay(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Ігор Їжак", folder)
	h, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	password := h.Settings().DatabasePassword
	listener, err := h.Listen()
	if err != nil {
		t.Fatal(err)
	}
	port := h.Settings().Port
	other, err := h.Listen() // the first port is taken now
	if err != nil {
		t.Fatal(err)
	}
	if h.Settings().Port == port {
		t.Error("two listeners on one port")
	}
	_, _ = listener.Close(), other.Close()
	if second, err := Open(dir); !errors.Is(err, ErrRunning) || second.Settings().Port != h.Settings().Port {
		t.Errorf("a second copy started: %v", err)
	}
	h.Close()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if s := again.Settings(); s.DatabasePassword != password || len(password) != 64 || s.Port == 0 {
		t.Errorf("%+v", s)
	}
}

func TestBrokenSettingsAreNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(file, []byte(`{"database_pass`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("a new password would lock the old database")
	}
	if raw, _ := os.ReadFile(file); string(raw) != `{"database_pass` {
		t.Errorf("%s", raw)
	}
}

// TestDatabaseSurvivesACrash needs PostgreSQL on the computer.
func TestDatabaseSurvivesACrash(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("PostgreSQL does not run as root")
	}
	// Most people in Ukraine have a space or Cyrillic letters in this path.
	h, err := Open(filepath.Join(t.TempDir(), "Ігор Їжак", folder))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx := t.Context()
	first, err := h.Database(ctx)
	if errors.Is(err, ErrNoPostgres) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	address, err := first.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Stop(context.Background()) })
	db, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "CREATE TABLE kept AS SELECT 'звіт' AS name"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close(ctx)
	// The program was killed, and the database was not.
	second, err := h.Database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := second.Start(ctx); err != nil || again != address {
		t.Fatalf("%s, %v", again, err)
	}
	if err := second.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Stop(ctx); err != nil {
		t.Errorf("stopped twice: %v", err)
	}
	third, err := h.Database(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if address, err = third.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if db, err = pgx.Connect(ctx, address); err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var name string
	if err := db.QueryRow(ctx, "SELECT name FROM kept").Scan(&name); err != nil || name != "звіт" {
		t.Errorf("%q, %v", name, err)
	}
	if left, _ := filepath.Glob(h.Path("database.*")); len(left) != 0 {
		t.Errorf("the password or a draft is left: %v", left)
	}
}

// The program was unpacked in the folder of a user with a Cyrillic name. Then
// initdb used to say: invalid byte sequence for encoding "UTF8".
func TestProgramInACyrillicFolder(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows has a language of paths")
	}
	h, err := Open(filepath.Join(t.TempDir(), "Пользователь 2", folder))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	d, err := h.Database(t.Context())
	if errors.Is(err, ErrNoPostgres) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "Пользователь 2", "Downloads", folder, "pgsql")
	// A system installation can also have a live database in a sibling data folder.
	for _, name := range []string{"bin", "lib", "share"} {
		if err := os.CopyFS(filepath.Join(program, name), os.DirFS(filepath.Join(filepath.Dir(d.bin), name))); err != nil {
			t.Fatal(err)
		}
	}
	d.bin = filepath.Join(program, "bin")
	if _, err := d.Start(t.Context()); err != nil {
		log, _ := os.ReadFile(d.log)
		t.Fatalf("%v\n%s", err, log)
	}
	if err := d.Stop(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
}

func TestPlainShare(t *testing.T) {
	plain, national := t.TempDir(), filepath.Join(t.TempDir(), "Ігор", "share")
	for _, dir := range []string{filepath.Join(plain, "share", "timezone"), filepath.Join(national, "timezone")} {
		if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "Kyiv"), []byte("зона"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{filepath.Join(plain, "share"), filepath.Join(plain, "nothing")} {
		if share, _, err := plainShare(source, []string{plain}); share != "" || err != nil {
			t.Errorf("%s needs no copy, but got %q, %v", source, share, err)
		}
	}
	if isPlain(systemPath(national)) {
		t.Skip("Windows gave the folder a short name, so no copy is needed")
	}
	missing := filepath.Join(plain, "missing")
	share, remove, err := plainShare(national, []string{"", national, missing, plain})
	if err != nil || !isPlain(share) || filepath.Dir(filepath.Dir(share)) != plain {
		t.Fatalf("%q, %v", share, err)
	}
	if raw, err := os.ReadFile(filepath.Join(share, "timezone", "Kyiv")); err != nil || string(raw) != "зона" {
		t.Fatalf("%q, %v", raw, err)
	}
	remove()
	if left, _ := filepath.Glob(filepath.Join(plain, folder+"*")); len(left) != 0 {
		t.Errorf("the copy is left: %v", left)
	}
	if _, _, err = plainShare(national, []string{missing}); err == nil {
		t.Error("there is no folder for the copy, and nobody says so")
	}
}
