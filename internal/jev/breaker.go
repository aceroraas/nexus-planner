package jev

import (
	"fmt"
	"time"
)

const (
	// DefaultBreakerThreshold is the number of consecutive provider failures
	// before the circuit opens for automated Jev calls.
	DefaultBreakerThreshold = 3
	// DefaultBreakerCooldown is how long automated calls fail fast without
	// touching the provider once the circuit is open.
	DefaultBreakerCooldown = 30 * time.Second
)

func (s *Service) breakerState() (bool, time.Time) {
	s.breakerMu.Lock()
	defer s.breakerMu.Unlock()
	now := time.Now()
	if !s.breakerOpenUntil.IsZero() && now.Before(s.breakerOpenUntil) {
		return true, s.breakerOpenUntil
	}
	if !s.breakerOpenUntil.IsZero() {
		s.breakerOpenUntil = time.Time{}
		if s.breakerThreshold > 0 && s.breakerFailures >= s.breakerThreshold {
			s.breakerFailures = s.breakerThreshold - 1
		}
	}
	return false, time.Time{}
}

func (s *Service) breakerCheck() error {
	if open, until := s.breakerState(); open {
		return &ProviderError{
			Kind:   StatusUnreachable,
			Detail: fmt.Sprintf("circuit breaker abierto hasta %s", until.UTC().Format(time.RFC3339)),
		}
	}
	return nil
}

func (s *Service) breakerFailure() {
	s.breakerMu.Lock()
	defer s.breakerMu.Unlock()
	s.breakerFailures++
	if s.breakerThreshold > 0 && s.breakerFailures >= s.breakerThreshold {
		s.breakerOpenUntil = time.Now().Add(s.breakerCooldown)
		s.logger.Warn("jev.breaker_open", "failures", s.breakerFailures, "until", s.breakerOpenUntil.UTC().Format(time.RFC3339))
	}
}

func (s *Service) breakerSuccess() {
	s.breakerMu.Lock()
	s.breakerFailures = 0
	s.breakerOpenUntil = time.Time{}
	s.breakerMu.Unlock()
}
