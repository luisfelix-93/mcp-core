package resilience

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sony/gobreaker"
)

func TestCircuitBreaker_TripsAndRecovers(t *testing.T) {
	cb := NewCircuitBreaker("test-service",
		WithConsecutiveFailures(2),
		WithTimeout(200*time.Millisecond),
	)

	dummyErr := errors.New("connection refused")

	// 1st failure
	_, err := cb.Execute(func() (any, error) {
		return nil, dummyErr
	})
	if !errors.Is(err, dummyErr) {
		t.Fatalf("expected dummyErr, got %v", err)
	}
	if cb.State() != gobreaker.StateClosed {
		t.Fatalf("expected StateClosed, got %v", cb.State())
	}

	// 2nd failure -> Trips to Open
	_, err = cb.Execute(func() (any, error) {
		return nil, dummyErr
	})
	if !errors.Is(err, dummyErr) {
		t.Fatalf("expected dummyErr, got %v", err)
	}
	if cb.State() != gobreaker.StateOpen {
		t.Fatalf("expected StateOpen, got %v", cb.State())
	}

	// 3rd call -> Immediate rejection
	_, err = cb.Execute(func() (any, error) {
		return "should not run", nil
	})
	if !errors.Is(err, gobreaker.ErrOpenState) {
		t.Fatalf("expected ErrOpenState, got %v", err)
	}

	// Wait for timeout -> transitions to Half-Open on next execution
	time.Sleep(250 * time.Millisecond)

	// Successful execution in Half-Open -> Closes circuit
	res, err := cb.Execute(func() (any, error) {
		return "recovered", nil
	})
	if err != nil {
		t.Fatalf("expected nil error on recovery, got %v", err)
	}
	if res != "recovered" {
		t.Fatalf("expected 'recovered', got %v", res)
	}
	if cb.State() != gobreaker.StateClosed {
		t.Fatalf("expected StateClosed after recovery, got %v", cb.State())
	}
}

func TestResilientHTTPClient_CircuitBreakerBehavior(t *testing.T) {
	failureCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failureCount < 2 {
			failureCount++
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	}))
	defer server.Close()

	client := NewResilientHTTPClient("test-http", 1*time.Second,
		WithConsecutiveFailures(2),
		WithTimeout(50*time.Millisecond),
	)

	req1, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	_, err := client.Do(req1)
	if err == nil {
		t.Fatalf("expected 503 error on first attempt")
	}

	req2, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	_, err = client.Do(req2)
	if err == nil {
		t.Fatalf("expected 503 error on second attempt")
	}

	// Next call must fail fast with ErrCircuitOpen
	req3, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	_, err = client.Do(req3)
	if !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}

	// Wait for circuit timeout to enter Half-Open
	time.Sleep(60 * time.Millisecond)

	// Server now returns 200 OK -> circuit recovers
	req4, _ := http.NewRequest(http.MethodGet, server.URL, nil)
	resp, err := client.Do(req4)
	if err != nil {
		t.Fatalf("expected successful response, got %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d", resp.StatusCode)
	}
}
