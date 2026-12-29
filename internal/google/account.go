// Package google signs in to Google and reads Search Console and GA4. It asks
// only for permission to read.
package google

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Permissions that the program asks for.
const (
	ScopeSearch    = "https://www.googleapis.com/auth/webmasters.readonly"
	ScopeAnalytics = "https://www.googleapis.com/auth/analytics.readonly"
)

const (
	signInPatience = 15 * time.Minute // how long a started sign-in waits for the person
	early          = time.Minute      // a token is renewed a little before it expires
	maxAnswer      = 64 << 20
)

// Endpoints are the addresses of Google. Tests put their own server here.
type Endpoints struct{ Auth, Token, Revoke, Search, Reports, Admin string }

// Public is the real Google.
var Public = Endpoints{
	Auth:    "https://accounts.google.com/o/oauth2/v2/auth",
	Token:   "https://oauth2.googleapis.com/token",
	Revoke:  "https://oauth2.googleapis.com/revoke",
	Search:  "https://searchconsole.googleapis.com/webmasters/v3",
	Reports: "https://analyticsdata.googleapis.com/v1beta",
	Admin:   "https://analyticsadmin.googleapis.com/v1beta",
}

// Account is the Google account of the person, with the OAuth client that they
// made for themselves. Both stay in one file on this computer.
type Account struct {
	file      string
	endpoints Endpoints
	http      *http.Client
	pause     func(context.Context, time.Duration) error

	mu      sync.Mutex
	saved   saved
	pending map[string]signIn // started sign-ins by state
}

type saved struct {
	Client client `json:"client"`
	Token  token  `json:"token"`
	// Lost says that Google has stopped accepting the refresh token.
	Lost bool `json:"lost,omitempty"`
}

type client struct {
	ID      string `json:"client_id"`
	Secret  string `json:"client_secret"`
	Project string `json:"project_id,omitempty"`
}

type token struct {
	Access  string    `json:"access,omitempty"`
	Refresh string    `json:"refresh,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	Scopes  []string  `json:"scopes,omitempty"`
	Since   time.Time `json:"since,omitzero"`
}

type signIn struct {
	verifier string
	redirect string
	started  time.Time
}

// State is what the interface shows about the account.
type State struct {
	HasClient bool
	Project   string // the Google Cloud project of the client
	Connected bool
	Lost      bool // was connected, and has to sign in again
	Search    bool // may read Search Console
	Analytics bool // may read GA4
	Since     time.Time
}

// Open reads the account from its file. A missing file is a new account.
func Open(file string, endpoints Endpoints) (*Account, error) {
	a := &Account{file: file, endpoints: endpoints, http: &http.Client{Timeout: 3 * time.Minute}, pending: map[string]signIn{}, pause: sleep}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &a.saved); err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	return a, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// State says what is connected.
func (a *Account) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := State{HasClient: a.saved.Client.ID != "", Project: a.saved.Client.Project, Connected: a.saved.Token.Refresh != "", Lost: a.saved.Lost, Since: a.saved.Token.Since}
	for _, scope := range a.saved.Token.Scopes {
		s.Search = s.Search || scope == ScopeSearch
		s.Analytics = s.Analytics || scope == ScopeAnalytics
	}
	return s
}

// ErrWebClient means that the file belongs to a web application. Google lets
// only a desktop client come back to a program on this computer.
var ErrWebClient = errors.New("the client is for a web application, and a desktop app is needed")

// ErrNoClient means that the file is something else.
var ErrNoClient = errors.New("the file is not an OAuth client from Google Cloud")

// SetClient takes the JSON file that Google Cloud gives for a desktop app.
func (a *Account) SetClient(raw []byte) error {
	var file struct {
		Installed *client          `json:"installed"`
		Web       *json.RawMessage `json:"web"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\ufeff")), &file); err != nil {
		return ErrNoClient
	}
	if file.Installed == nil && file.Web != nil {
		return ErrWebClient
	}
	if file.Installed == nil || !strings.HasSuffix(file.Installed.ID, ".apps.googleusercontent.com") {
		return ErrNoClient
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.saved.Client.ID != file.Installed.ID {
		a.saved.Token, a.saved.Lost = token{}, false // a token belongs to its client
	}
	a.saved.Client = *file.Installed
	return a.save()
}

// save must be called with the lock held. The file appears at once, so a power
// cut cannot leave half of it.
func (a *Account) save() error {
	raw, err := json.MarshalIndent(a.saved, "", "  ")
	if err != nil {
		return err
	}
	draft := a.file + ".new"
	if err := os.WriteFile(draft, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(draft, a.file)
}

func secret() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // crypto/rand never fails
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Begin gives the address where the person signs in. Google then sends them
// back to redirect, which is this program.
func (a *Account) Begin(redirect string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.saved.Client.ID == "" {
		return "", ErrNoClient
	}
	for state, s := range a.pending {
		if time.Since(s.started) > signInPatience {
			delete(a.pending, state)
		}
	}
	state, s := secret(), signIn{verifier: secret(), redirect: redirect, started: time.Now()}
	a.pending[state] = s
	challenge := sha256.Sum256([]byte(s.verifier))
	return a.endpoints.Auth + "?" + url.Values{
		"client_id":             {a.saved.Client.ID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {ScopeSearch + " " + ScopeAnalytics},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
	}.Encode(), nil
}

// ErrStranger means that nobody here started this sign-in.
var ErrStranger = errors.New("this sign-in was not started here, or it took too long")

// ErrDeclined means that the person pressed Cancel.
var ErrDeclined = errors.New("access was not given")

// Finish takes the answer that Google sent with the person.
func (a *Account) Finish(ctx context.Context, answer url.Values) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var s signIn
	for state, waiting := range a.pending {
		if subtle.ConstantTimeCompare([]byte(state), []byte(answer.Get("state"))) == 1 && time.Since(waiting.started) <= signInPatience {
			s = waiting
			delete(a.pending, state)
		}
	}
	switch {
	case s.verifier == "":
		return ErrStranger
	case answer.Get("code") == "":
		return ErrDeclined
	}
	fresh, err := a.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {answer.Get("code")}, "code_verifier": {s.verifier}, "redirect_uri": {s.redirect}})
	if err != nil {
		return err
	}
	if fresh.Refresh == "" {
		return &Error{Kind: Answer, Message: "Google gave no refresh token"}
	}
	fresh.Since = time.Now().UTC()
	a.saved.Token, a.saved.Lost = fresh, false
	return a.save()
}

// exchange asks for a token. It must be called with the lock held.
func (a *Account) exchange(ctx context.Context, form url.Values) (token, error) {
	form.Set("client_id", a.saved.Client.ID)
	form.Set("client_secret", a.saved.Client.Secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := a.http.Do(req)
	if err != nil {
		return token{}, &Error{Kind: Network, Message: err.Error()}
	}
	defer res.Body.Close()
	var answer struct {
		Access      string `json:"access_token"`
		Refresh     string `json:"refresh_token"`
		Expires     int    `json:"expires_in"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return token{}, &Error{Kind: Network, Message: err.Error()}
	}
	if err := json.Unmarshal(raw, &answer); err != nil || res.StatusCode != http.StatusOK || answer.Access == "" {
		failure := &Error{Kind: Answer, Status: res.StatusCode, Reason: answer.Error, Message: answer.Description}
		if res.StatusCode >= 500 {
			failure.Kind = Network
		} else if answer.Error != "" {
			failure.Kind = Access
		}
		return token{}, failure
	}
	return token{Access: answer.Access, Refresh: answer.Refresh, Expires: time.Now().Add(time.Duration(answer.Expires) * time.Second).UTC(), Scopes: strings.Fields(answer.Scope)}, nil
}

// access gives a token that still works. A token that Google has just refused
// is not good enough.
func (a *Account) access(ctx context.Context, refused string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.saved.Token
	if t.Refresh == "" {
		return "", &Error{Kind: Access, Message: "not signed in"}
	}
	if t.Access != "" && t.Access != refused && time.Until(t.Expires) > early {
		return t.Access, nil
	}
	fresh, err := a.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}})
	if err != nil {
		var failure *Error
		if errors.As(err, &failure) && failure.Reason == "invalid_grant" {
			a.saved.Token.Refresh, a.saved.Token.Access, a.saved.Lost = "", "", true
			return "", errors.Join(err, a.save())
		}
		return "", err
	}
	if fresh.Refresh == "" {
		fresh.Refresh = t.Refresh
	}
	if len(fresh.Scopes) == 0 {
		fresh.Scopes = t.Scopes
	}
	fresh.Since = t.Since
	a.saved.Token = fresh
	return fresh.Access, a.save()
}

// Disconnect tells Google to forget the program and removes the token here.
func (a *Account) Disconnect(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if refresh := a.saved.Token.Refresh; refresh != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoints.Revoke, strings.NewReader(url.Values{"token": {refresh}}.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if res, err := a.http.Do(req); err == nil {
			_ = res.Body.Close()
		}
	}
	a.saved.Token, a.saved.Lost = token{}, false
	return a.save()
}
