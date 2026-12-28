package resilience

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/sony/gobreaker"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// ResilientHTTPClient wraps an http.Client with a CircuitBreaker and OTel distributed tracing for fast failure when down.
type ResilientHTTPClient struct {
	client *http.Client
	cb     *gobreaker.CircuitBreaker
}

// NewResilientHTTPClient creates a resilient HTTP client with sensible defaults and OTel tracing transport.
func NewResilientHTTPClient(name string, timeout time.Duration, opts ...Option) *ResilientHTTPClient {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	return &ResilientHTTPClient{
		client: &http.Client{
			Timeout:   timeout,
			Transport: otelhttp.NewTransport(http.DefaultTransport),
		},
		cb: NewCircuitBreaker(name, opts...),
	}
}

// SetTransport allows customizing the underlying http.RoundTripper (e.g. for testing or custom proxies).
func (c *ResilientHTTPClient) SetTransport(transport http.RoundTripper) {
	c.client.Transport = transport
}

// Do executes an HTTP request protected by the Circuit Breaker.
func (c *ResilientHTTPClient) Do(req *http.Request) (*http.Response, error) {
	res, err := c.cb.Execute(func() (any, error) {
		resp, doErr := c.client.Do(req)
		if doErr != nil {
			return nil, doErr
		}

		// Server errors (5xx) are counted as failures for circuit breaker health
		if resp.StatusCode >= 500 {
			return resp, fmt.Errorf("server returned error status: %d", resp.StatusCode)
		}

		return resp, nil
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			return nil, ErrCircuitOpen
		}
		// If res contains a valid response despite 5xx error, return it with the error
		if resp, ok := res.(*http.Response); ok && resp != nil {
			return resp, err
		}
		return nil, err
	}

	return res.(*http.Response), nil
}

// GetCircuitBreaker returns the underlying gobreaker.CircuitBreaker for testing or metric inspection.
func (c *ResilientHTTPClient) GetCircuitBreaker() *gobreaker.CircuitBreaker {
	return c.cb
}
