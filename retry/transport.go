// Package retry provides an http.RoundTripper that repeats failed read requests.
package retry

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

const (
	defaultAttempts = 5
	defaultBackoff  = time.Second
	maxWait         = 2 * time.Minute
)

// Transport retries GET requests on network errors, server errors and rate limits.
type Transport struct {
	Base     http.RoundTripper
	Attempts int
	Backoff  time.Duration
}

// New returns a Transport with default settings.
func New() *Transport {
	return &Transport{Base: http.DefaultTransport, Attempts: defaultAttempts, Backoff: defaultBackoff}
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return t.Base.RoundTrip(req)
	}
	for attempt := 1; ; attempt++ {
		resp, err := t.Base.RoundTrip(req)
		if req.Context().Err() != nil || attempt >= t.Attempts {
			return resp, err
		}
		wait := t.Backoff << (attempt - 1)
		status := 0
		if err == nil {
			status = resp.StatusCode
			limited, after := rateLimit(resp, time.Now())
			if status < 500 && !limited {
				return resp, nil
			}
			if after > maxWait {
				// Waiting would take too long, so let the caller report the rate limit.
				return resp, nil
			}
			wait = max(wait, after)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
		}
		slog.WarnContext(req.Context(), "Retrying GitHub request", "path", req.URL.Path, "status", status, "error", err, "attempt", attempt, "wait", wait)
		timer := time.NewTimer(wait)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		case <-timer.C:
		}
	}
}

// rateLimit reports whether the response is a rate limit and how long to wait.
func rateLimit(resp *http.Response, now time.Time) (bool, time.Duration) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return false, 0
	}
	if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
		return true, time.Duration(seconds) * time.Second
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return true, max(0, time.Unix(reset, 0).Sub(now)+time.Second)
		}
		return true, 0
	}
	return resp.StatusCode == http.StatusTooManyRequests, 0
}
