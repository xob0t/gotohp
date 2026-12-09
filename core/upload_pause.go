package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type responseStatusError struct {
	code int
	body string
}

func (e *responseStatusError) Error() string {
	return fmt.Sprintf("request failed with status %d: %s", e.code, e.body)
}

func responseError(resp *http.Response) error {
	body, _ := ReadResponseBody(resp)
	return &responseStatusError{resp.StatusCode, string(body)}
}

func uploadPauseReason(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "DNS resolution failed"
	}
	var status *responseStatusError
	if errors.As(err, &status) && status.code == http.StatusTooManyRequests {
		return "Google Photos rate limit"
	}
	return ""
}

func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds >= 0 && seconds <= int64((1<<63-1)/time.Second) {
		return max(time.Second, time.Duration(seconds)*time.Second)
	}
	if date, err := http.ParseTime(header); err == nil && date.After(now) {
		return date.Sub(now)
	}
	return time.Minute
}

// A batch shares this gate across workers and API calls. Requests already in
// flight can finish; later requests wait and are paced as the batch recovers.
type uploadPause struct {
	mu       sync.Mutex
	until    time.Time
	rampEnd  time.Time
	next     time.Time
	dnsDelay time.Duration
	reason   string
	cancel   <-chan struct{}
	notify   func(string)
}

func (p *uploadPause) postpone(reason string, delay time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if delay == 0 {
		if !now.Before(p.until) || p.reason != reason {
			p.dnsDelay = min(time.Minute, max(5*time.Second, 2*p.dnsDelay))
		}
		delay = max(5*time.Second, p.dnsDelay)
	}
	until := now.Add(delay)
	if !until.After(p.until) {
		return
	}
	if !now.Before(p.until) || p.reason != reason {
		p.notify(reason)
	}
	p.reason = reason
	p.until = until
	p.rampEnd = until.Add(10 * time.Second)
	p.next = until
}

func (p *uploadPause) wait(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.cancel:
			return context.Canceled
		default:
		}
		p.mu.Lock()
		now := time.Now()
		wait := max(p.until.Sub(now), p.next.Sub(now))
		if wait <= 0 {
			if p.reason != "" {
				p.notify("")
				p.reason = ""
			}
			if now.Before(p.rampEnd) {
				p.next = now.Add(500 * time.Millisecond)
			}
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-p.cancel:
			timer.Stop()
			return context.Canceled
		case <-timer.C:
		}
	}
}

type uploadPauseTransport struct {
	http.RoundTripper
	pause *uploadPause
}

func (t uploadPauseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.pause.wait(req.Context()); err != nil {
		return nil, err
	}
	resp, err := t.RoundTripper.RoundTrip(req)
	if uploadPauseReason(err) != "" {
		t.pause.postpone("DNS resolution failed", 0)
	} else if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		t.pause.postpone("Google Photos rate limit", retryAfter(resp.Header.Get("Retry-After"), time.Now()))
	}
	return resp, err
}
