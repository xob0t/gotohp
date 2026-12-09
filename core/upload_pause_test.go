package core

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadPauseHonorsRetryAfterAcrossRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer server.Close()
	pause := &uploadPause{notify: func(string) {}}
	client := server.Client()
	client.Transport = uploadPauseTransport{client.Transport, pause}

	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if uploadPauseReason(responseError(resp)) != "Google Photos rate limit" {
		t.Fatal("rate limit not classified")
	}
	resp.Body.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(request); !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
		t.Fatalf("request bypassed pause: calls=%d, err=%v", calls.Load(), err)
	}
	resp, err = client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || calls.Load() != 2 {
		t.Fatal("requests did not resume")
	}
}

type dnsFailTransport struct{}

func (dnsFailTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &net.DNSError{Err: "no such host", Name: "photos.example.invalid", IsNotFound: true}
}

func TestUploadPauseDetectsDNSAndReleasesOnCancel(t *testing.T) {
	cancel := make(chan struct{})
	var reason string
	pause := &uploadPause{cancel: cancel, notify: func(message string) { reason = message }}
	client := &http.Client{Transport: uploadPauseTransport{dnsFailTransport{}, pause}}
	if _, err := client.Get("https://photos.example.invalid"); err == nil || reason != "DNS resolution failed" {
		t.Fatalf("DNS did not pause the batch: status=%q err=%v", reason, err)
	}
	close(cancel)
	if _, err := client.Get("https://photos.example.invalid"); !errors.Is(err, context.Canceled) {
		t.Fatalf("pause ignored cancellation: %v", err)
	}
}
