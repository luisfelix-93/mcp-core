package resilience

import (
	"errors"
	"log/slog"
	"time"

	"github.com/sony/gobreaker"
)

var (
	// ErrCircuitOpen is returned when the circuit breaker is in Open state and rejects calls immediately.
	ErrCircuitOpen = errors.New("circuit breaker is open: target service is temporarily unavailable")
)

// Option allows configuring CircuitBreaker settings.
type Option func(*gobreaker.Settings)

// WithMaxRequests sets the maximum number of requests allowed to pass through when the breaker is half-open.
func WithMaxRequests(maxRequests uint32) Option {
	return func(s *gobreaker.Settings) {
		s.MaxRequests = maxRequests
	}
}

// WithInterval sets the cyclic period of the closed state to clear internal counts.
func WithInterval(interval time.Duration) Option {
	return func(s *gobreaker.Settings) {
		s.Interval = interval
	}
}

// WithTimeout sets the period of the open state before transitioning to half-open.
func WithTimeout(timeout time.Duration) Option {
	return func(s *gobreaker.Settings) {
		s.Timeout = timeout
	}
}

// WithConsecutiveFailures sets the number of consecutive failures needed to trip the breaker.
func WithConsecutiveFailures(failures uint32) Option {
	return func(s *gobreaker.Settings) {
		s.ReadyToTrip = func(counts gobreaker.Counts) bool {
			return counts.ConsecutiveFailures >= failures
		}
	}
}

// NewCircuitBreaker creates a configured gobreaker.CircuitBreaker with structured slog telemetry.
func NewCircuitBreaker(name string, opts ...Option) *gobreaker.CircuitBreaker {
	settings := gobreaker.Settings{
		Name:        name,
		MaxRequests: 1,
		Interval:    60 * time.Second,
		Timeout:     30 * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			// Trip after 3 consecutive failures by default
			return counts.ConsecutiveFailures >= 3
		},
		OnStateChange: func(name string, from gobreaker.State, to gobreaker.State) {
			slog.Warn("⚡ [CircuitBreaker] State transition",
				slog.String("name", name),
				slog.String("from", from.String()),
				slog.String("to", to.String()),
			)
		},
	}

	for _, opt := range opts {
		opt(&settings)
	}

	return gobreaker.NewCircuitBreaker(settings)
}
