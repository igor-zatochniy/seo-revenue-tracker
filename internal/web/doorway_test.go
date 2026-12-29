package web

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDoorway(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	door := OpenDoorway(listener)
	ask := func(path, language string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		req.Header.Set("Accept-Language", language)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	door.Say(StepFirst)
	if status, page := ask("/", "uk"); status != http.StatusOK || !strings.Contains(page, `lang="uk"`) || !strings.Contains(page, "Перший запуск") {
		t.Errorf("%d %s", status, page)
	}
	if status, _ := ask("/static/start.js", "uk"); status != http.StatusOK {
		t.Errorf("the script of the page: %d", status)
	}
	var state struct{ Step string }
	if status, raw := ask(readyPath, "en"); status != http.StatusServiceUnavailable || json.Unmarshal([]byte(raw), &state) != nil || state.Step != StepText(StepFirst) {
		t.Errorf("%d %s", status, raw)
	}

	// The port changes hands, and nobody who asks meanwhile sees an error.
	var wait sync.WaitGroup
	stop := make(chan struct{})
	seen := make(chan int, 10000)
	for range 4 {
		wait.Go(func() {
			client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
			for {
				select {
				case <-stop:
					return
				default:
				}
				res, err := client.Get(base + readyPath)
				if err != nil {
					t.Error(err)
					return
				}
				_ = res.Body.Close()
				seen <- res.StatusCode
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	same, err := door.HandOver()
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})}
	go func() { _ = server.Serve(same) }()
	defer server.Close()
	time.Sleep(100 * time.Millisecond)
	close(stop)
	wait.Wait()
	close(seen)
	last := 0
	for status := range seen {
		if status != http.StatusServiceUnavailable && status != http.StatusOK {
			t.Errorf("status %d", status)
		}
		last = status
	}
	if last != http.StatusOK {
		t.Errorf("the program does not answer after the start: %d", last)
	}
}
