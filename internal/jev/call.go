package jev

import (
	"context"
	"strings"
	"time"

	"nexus/internal/planner"
)

// beginJudge serializes automated Jev calls, checks the circuit breaker and
// loads/decrypts the configured key. On return the caller owns the opMu lock
// through the returned release function.
func (s *Service) beginJudge(ctx context.Context) (*planner.JevConfig, string, func(), error) {
	cfg, err := s.snapshot(ctx)
	if err != nil {
		return nil, "", nil, err
	}
	// Sin key no hay rastro ni fallback, aunque el breaker esté abierto.
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		return nil, "", nil, ErrNotConfigured
	}
	// Fast-fail antes de encolarse detrás de una llamada en vuelo.
	if err := s.breakerCheck(); err != nil {
		return nil, "", nil, err
	}
	s.opMu.Lock()
	release := func() { s.opMu.Unlock() }
	if err := s.breakerCheck(); err != nil {
		release()
		return nil, "", nil, err
	}
	cfg, err = s.snapshot(ctx)
	if err != nil {
		release()
		return nil, "", nil, err
	}
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		release()
		return nil, "", nil, ErrNotConfigured
	}
	apiKey, err := s.vault.Decrypt(cfg.KeyEnc)
	if err != nil {
		release()
		return nil, "", nil, err
	}
	return cfg, apiKey, release, nil
}

func (s *Service) runJudgeRequest(ctx context.Context, cfg *planner.JevConfig, apiKey string, req Request) (*Response, int, error) {
	start := time.Now()
	resp, err := s.client.Call(ctx, apiKey, req)
	elapsed := int(time.Since(start).Milliseconds())
	if err != nil {
		s.breakerFailure()
		return nil, elapsed, s.failJudge(ctx, cfg, err, elapsed)
	}
	return resp, elapsed, nil
}

func (s *Service) badJudge(ctx context.Context, cfg *planner.JevConfig, err error, elapsed int) error {
	s.breakerFailure()
	return s.failJudge(ctx, cfg, err, elapsed)
}

func (s *Service) judgeConfig(ctx *planner.JevConfig) string {
	if m := strings.TrimSpace(ctx.Model); m != "" {
		return m
	}
	return ModelOpenRouterJev
}

func (s *Service) judgeSuccess(ctx context.Context, cfg *planner.JevConfig, elapsed int) error {
	now := time.Now().UTC()
	cfg.Status = string(StatusOK)
	cfg.Error = ""
	cfg.LatencyMS = elapsed
	cfg.LastCheckAt = &now
	cfg.UpdatedAt = now
	if err := s.store.SaveJevConfig(ctx, *cfg); err != nil {
		return err
	}
	s.cacheConfig(cfg)
	s.breakerSuccess()
	return nil
}
