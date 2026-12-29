package google

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Kinds of failures. The interface explains each in plain words.
const (
	Access   = "access"   // the account may not read this, or has to sign in again
	Disabled = "disabled" // the API is not turned on in the Google Cloud project
	Quota    = "quota"    // too many questions for now
	Network  = "network"  // no answer
	Answer   = "answer"   // an answer that the program does not understand
)

// Error is a failure of a request to Google.
type Error struct {
	Kind    string
	Status  int
	Reason  string // Google's own word for it
	Message string
}

func (e *Error) Error() string {
	text := "Google: " + e.Kind
	if e.Status != 0 {
		text += " " + strconv.Itoa(e.Status)
	}
	if e.Reason != "" {
		text += " " + e.Reason
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

// KindOf sorts an error. Anything unexpected counts as an answer that the
// program does not understand.
func KindOf(err error) string {
	var failure *Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &failure):
		return failure.Kind
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return Network
	}
	return Answer
}

const attempts = 5

// ask sends one question and reads the JSON answer. Short troubles pass by
// themselves, so it tries again after 1, 2, 4, and 8 seconds.
func (a *Account) ask(ctx context.Context, method, address string, question, answer any) error {
	var body []byte
	if question != nil {
		var err error
		if body, err = json.Marshal(question); err != nil {
			return err
		}
	}
	var refused string
	for attempt := 1; ; attempt++ {
		access, err := a.access(ctx, refused)
		if err != nil {
			return err
		}
		wait, err := a.once(ctx, method, address, access, body, answer)
		if err == nil {
			return nil
		}
		var failure *Error
		if !errors.As(err, &failure) || ctx.Err() != nil {
			return err
		}
		switch {
		case failure.Status == http.StatusUnauthorized && refused == "":
			refused = access
			continue
		case failure.Kind != Quota && failure.Kind != Network || attempt == attempts:
			return err
		}
		if wait == 0 {
			wait = time.Second << (attempt - 1)
			wait += rand.N(wait / 2)
		}
		if err := a.pause(ctx, min(wait, time.Minute)); err != nil {
			return err
		}
	}
}

func (a *Account) once(ctx context.Context, method, address, access string, body []byte, answer any) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.http.Do(req)
	if err != nil {
		return 0, &Error{Kind: Network, Message: err.Error()}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return 0, &Error{Kind: Network, Message: err.Error()}
	}
	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, answer); err != nil {
			return 0, &Error{Kind: Answer, Status: res.StatusCode, Message: err.Error()}
		}
		return 0, nil
	}
	wait, _ := strconv.Atoi(res.Header.Get("Retry-After"))
	return time.Duration(wait) * time.Second, refusal(res.StatusCode, raw)
}

// refusal reads the two shapes of errors that Google has: the older one of
// Search Console with "errors", and the newer one with "details".
func refusal(status int, raw []byte) *Error {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	failure := &Error{Kind: Answer, Status: status, Reason: body.Error.Status, Message: body.Error.Message}
	reasons := failure.Reason
	for _, e := range body.Error.Errors {
		reasons += " " + e.Reason
	}
	for _, d := range body.Error.Details {
		reasons += " " + d.Reason
	}
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(strings.ToLower(reasons), strings.ToLower(word)) {
				return true
			}
		}
		return false
	}
	switch {
	case has("SERVICE_DISABLED", "accessNotConfigured"):
		failure.Kind, failure.Reason = Disabled, "SERVICE_DISABLED"
	case status == http.StatusTooManyRequests, has("quotaExceeded", "rateLimitExceeded", "RESOURCE_EXHAUSTED"):
		failure.Kind = Quota
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusNotFound:
		failure.Kind = Access
	case status >= 500:
		failure.Kind = Network
	}
	if failure.Message == "" {
		failure.Message = fmt.Sprintf("%.200s", raw)
	}
	return failure
}
