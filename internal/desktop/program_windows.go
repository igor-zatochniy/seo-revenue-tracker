package desktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"golang.org/x/sys/windows"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/app"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/local"
	"github.com/igor-zatochniy/seo-revenue-tracker/internal/web"
)

const stopTimeout = 90 * time.Second

// ErrShown means that the person has seen the error in a window already.
var ErrShown = errors.New("the program did not start")

type program struct {
	home    *local.Home
	isDemo  bool
	address string // http://127.0.0.1:port
	// failed gets the error if the program stops before its window is closed.
	failed chan error
	// finish stops the pages and the database and waits for them.
	finish func()
}

// Run opens the window and comes back when the person has closed it and
// everything has stopped.
func Run(isDemo bool) error {
	runtime.LockOSThread() // a window lives in one thread of the system
	home, err := claim(isDemo)
	if err != nil {
		showError(err.Error())
		return ErrShown
	}
	if home == nil { // the window is open already and came to the front
		return nil
	}
	defer home.Close()
	journal, err := home.Log()
	if err != nil {
		showError(err.Error())
		return ErrShown
	}
	defer journal.Close()
	slog.SetDefault(slog.New(slog.NewTextHandler(journal, nil)))
	_ = debug.SetCrashOutput(journal, debug.CrashOptions{})

	p := &program{home: home, isDemo: isDemo, failed: make(chan error, 1)}
	listener, err := home.Listen()
	if err != nil {
		showError(p.explain(err))
		return ErrShown
	}
	p.address = "http://" + listener.Addr().String()
	door := web.OpenDoorway(listener)
	ctx, stop := context.WithCancel(context.Background())
	finished := make(chan struct{})
	p.finish = func() { stop(); <-finished }
	defer p.finish()
	go func() {
		defer close(finished)
		err := app.Run(ctx, home, isDemo, app.Host{Say: door.Say, Listen: door.HandOver, Ready: func(address string) { slog.Info("Ready", "address", address) }})
		if err != nil && ctx.Err() == nil {
			slog.Error("The program has stopped", "error", err)
			p.failed <- err
		}
	}()
	failure := p.showWindow()
	p.finish()
	if failure != nil {
		showError(p.explain(failure))
		return ErrShown
	}
	return nil
}

// claim takes the data folder for this copy of the program. If another copy has
// it, its window comes to the front, and there is nothing more to do. A copy
// that is closing right now gets the time to do it.
func claim(isDemo bool) (*local.Home, error) {
	dir, err := app.Dir(isDemo)
	if err != nil {
		return nil, err
	}
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		home, err := local.Open(dir)
		if err == nil || !errors.Is(err, local.ErrRunning) {
			return home, err
		}
		if send(dir, wmShowAgain) {
			return nil, nil
		}
		waited := time.Since(start)
		if waited > 3*time.Second && home.Settings().Port != 0 { // a copy without a window, from a terminal
			if address := fmt.Sprintf("http://127.0.0.1:%d", home.Settings().Port); answers(address) {
				openFile(address)
				return nil, nil
			}
		}
		if waited > stopTimeout {
			return nil, errors.New(say("The program is running already, but it does not answer. End it in the Task Manager and try again.",
				"Програму вже запущено, але вона не відповідає. Завершіть її в диспетчері завдань і спробуйте ще раз."))
		}
	}
}

func answers(address string) bool {
	client := &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, DisableKeepAlives: true}, Timeout: 2 * time.Second}
	response, err := client.Get(address + "/ready")
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	return response.StatusCode == http.StatusOK
}

// Quit closes the program and its demo, before their files are replaced or
// deleted.
func Quit() error {
	var problems []error
	for _, isDemo := range []bool{true, false} {
		dir, err := app.Dir(isDemo)
		if err != nil {
			return err
		}
		if _, err := os.Stat(dir); err == nil {
			problems = append(problems, quit(dir))
		}
	}
	return errors.Join(problems...)
}

func quit(dir string) error {
	asked := false
	for deadline := time.Now().Add(stopTimeout); ; time.Sleep(200 * time.Millisecond) {
		home, err := local.Open(dir)
		if err == nil {
			defer home.Close()
			return stopAbandoned(home)
		}
		if !errors.Is(err, local.ErrRunning) || time.Now().After(deadline) {
			return err
		}
		if !asked {
			asked = send(dir, wmClose)
		}
	}
}

// stopAbandoned stops a database that outlived a crash of the program: it would
// keep its files busy.
func stopAbandoned(home *local.Home) error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	database, err := home.Database(ctx)
	if errors.Is(err, local.ErrNoPostgres) {
		return nil
	}
	if err != nil {
		return err
	}
	return database.Stop(ctx)
}

func (p *program) title() string {
	if p.isDemo {
		return programTitle + say(" (demo)", " (демо)")
	}
	return programTitle
}

func (p *program) explain(err error) string {
	return fmt.Sprintf(say("SEO Revenue Tracker did not start.\n\n%v\n\nThe details are in the folder\n%s", "SEO Revenue Tracker не запустився.\n\n%v\n\nПодробиці записано в теці\n%s"), err, p.home.Path("logs"))
}

// say chooses the language of Windows. The pages do it by themselves.
func say(english, ukrainian string) string {
	id, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	if language := id & 0x3FF; language == 0x22 || language == 0x19 { // Ukrainian; for Russian it is closer than English
		return ukrainian
	}
	return english
}
