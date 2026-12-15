package jev

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"nexus/internal/planner"
)

// ConfigStore is the persistence surface Service needs from planner.Store.
type ConfigStore interface {
	GetJevConfig(context.Context) (planner.JevConfig, error)
	SaveJevConfig(context.Context, planner.JevConfig) error
	DeleteJevConfig(context.Context) error
}

// Vault is the encryption surface Service needs from vault.Vault.
type Vault interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

// Options configures Service. Tests inject a local Client; the daemon uses the
// defaults (OpenRouter endpoint + pinned model + 2s timeout).
type Options struct {
	Client           *Client
	Threshold        float64
	Logger           *slog.Logger
	BreakerThreshold int
	BreakerCooldown  time.Duration
}

// Service owns the global Jev configuration and its cached capability status.
// The API key is encrypted at rest and decrypted only for the provider call.
type Service struct {
	store     ConfigStore
	vault     Vault
	client    *Client
	threshold float64
	logger    *slog.Logger

	opMu sync.Mutex // serializa activar/probar/quitar/llamadas a Jev (no Status)

	breakerMu        sync.Mutex
	breakerFailures  int
	breakerOpenUntil time.Time
	breakerThreshold int
	breakerCooldown  time.Duration

	mu     sync.Mutex
	loaded bool
	cfg    *planner.JevConfig
}

// StatusView is the public, key-free view returned by the API.
type StatusView struct {
	Provider      string     `json:"provider"`
	ProviderLabel string     `json:"provider_label"`
	Model         string     `json:"model"`
	KeySet        bool       `json:"key_set"`
	Activated     bool       `json:"activated"`
	Status        string     `json:"status"`
	StatusMessage string     `json:"status_message"`
	Detail        string     `json:"detail,omitempty"`
	Threshold     float64    `json:"threshold"`
	LatencyMS     int        `json:"latency_ms"`
	LastCheckAt   *time.Time `json:"last_check_at,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	BreakerOpen   bool       `json:"breaker_open,omitempty"`
	BreakerUntil  *time.Time `json:"breaker_until,omitempty"`
}

func NewService(store ConfigStore, v Vault, opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	client := opts.Client
	if client == nil {
		client = NewClient()
	}
	threshold := opts.Threshold
	if threshold <= 0 || threshold > 1 {
		threshold = DefaultThreshold
	}
	breakerThreshold := opts.BreakerThreshold
	if breakerThreshold <= 0 {
		breakerThreshold = DefaultBreakerThreshold
	}
	breakerCooldown := opts.BreakerCooldown
	if breakerCooldown <= 0 {
		breakerCooldown = DefaultBreakerCooldown
	}
	return &Service{
		store: store, vault: v, client: client, threshold: threshold, logger: logger,
		breakerThreshold: breakerThreshold, breakerCooldown: breakerCooldown,
	}
}

// Client exposes the configured Jev client for later runner integrations.
func (s *Service) Client() *Client { return s.client }

// Configured reports whether a key is stored. It never calls the provider and
// lets integrations leave no trace at all when Jev is not configured.
func (s *Service) Configured(ctx context.Context) bool {
	cfg, err := s.snapshot(ctx)
	return err == nil && cfg != nil && strings.TrimSpace(cfg.KeyEnc) != ""
}

// Threshold returns the configured decision probability threshold (0.90).
func (s *Service) Threshold() float64 { return s.threshold }

func providerLabel(provider string) string {
	if strings.EqualFold(strings.TrimSpace(provider), ProviderOpenRouter) {
		return ProviderLabelOpenRouter
	}
	return provider
}

func (s *Service) ensureLoaded(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return nil
	}
	cfg, err := s.store.GetJevConfig(ctx)
	if errors.Is(err, planner.ErrNotFound) {
		s.cfg = nil
		s.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	s.cfg = &cfg
	s.loaded = true
	return nil
}

func (s *Service) snapshot(ctx context.Context) (*planner.JevConfig, error) {
	if err := s.ensureLoaded(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil {
		return nil, nil
	}
	cfg := *s.cfg
	if s.cfg.LastCheckAt != nil {
		t := *s.cfg.LastCheckAt
		cfg.LastCheckAt = &t
	}
	return &cfg, nil
}

func viewFromConfig(cfg *planner.JevConfig) StatusView {
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		return StatusView{
			Provider:      ProviderOpenRouter,
			ProviderLabel: ProviderLabelOpenRouter,
			Model:         ModelOpenRouterJev,
			KeySet:        false,
			Activated:     false,
			Status:        string(StatusUnconfigured),
			StatusMessage: StatusUnconfigured.Message(),
			Threshold:     DefaultThreshold,
		}
	}
	status := Status(cfg.Status)
	if status == "" {
		status = StatusUnconfigured
	}
	updated := cfg.UpdatedAt
	var lastCheck *time.Time
	if cfg.LastCheckAt != nil {
		t := *cfg.LastCheckAt
		lastCheck = &t
	}
	return StatusView{
		Provider:      cfg.Provider,
		ProviderLabel: providerLabel(cfg.Provider),
		Model:         cfg.Model,
		KeySet:        true,
		Activated:     cfg.Activated,
		Status:        string(status),
		StatusMessage: status.Message(),
		Detail:        cfg.Error,
		Threshold:     cfg.Threshold,
		LatencyMS:     cfg.LatencyMS,
		LastCheckAt:   lastCheck,
		UpdatedAt:     &updated,
	}
}

// Status returns the cached capability view without calling the provider.
func (s *Service) Status(ctx context.Context) (StatusView, error) {
	cfg, err := s.snapshot(ctx)
	if err != nil {
		return StatusView{}, err
	}
	view := viewFromConfig(cfg)
	if open, until := s.breakerState(); open {
		view.BreakerOpen = true
		view.BreakerUntil = &until
	}
	return view, nil
}

// Activate tests a candidate OpenRouter key first. Only a positive test is
// encrypted and persisted as an activated configuration; a rejected key is
// never saved.
func (s *Service) Activate(ctx context.Context, provider, apiKey string) (StatusView, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return StatusView{}, ErrProviderMissing
	}
	if provider != ProviderOpenRouter {
		return StatusView{}, ErrUnsupportedProv
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return StatusView{}, ErrAPIKeyRequired
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	check, err := s.client.TestConnection(ctx, apiKey)
	if err != nil {
		s.logger.Warn("jev.activate_rejected", "provider", provider, "status", StatusOf(err), "err", err)
		return StatusView{}, err
	}
	enc, err := s.vault.Encrypt(apiKey)
	if err != nil {
		return StatusView{}, err
	}
	now := time.Now().UTC()
	cfg := planner.JevConfig{
		Provider:    provider,
		Model:       s.client.model(),
		KeyEnc:      enc,
		Threshold:   s.threshold,
		Activated:   true,
		Status:      string(StatusOK),
		LatencyMS:   int(check.Latency.Milliseconds()),
		LastCheckAt: &now,
		UpdatedAt:   now,
	}
	if err := s.store.SaveJevConfig(ctx, cfg); err != nil {
		return StatusView{}, err
	}
	s.mu.Lock()
	s.cfg = &cfg
	s.loaded = true
	s.mu.Unlock()
	s.breakerSuccess()
	s.logger.Info("jev.activated", "provider", provider, "model", check.Model, "latency_ms", cfg.LatencyMS)
	return viewFromConfig(&cfg), nil
}

// Test probes the saved key once, updates the cached and persisted status,
// and returns the resulting view. Provider failures are reflected in the view
// (status != "ok") rather than returned as an error, so the UI can show the
// exact reason.
func (s *Service) Test(ctx context.Context) (StatusView, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	cfg, err := s.snapshot(ctx)
	if err != nil {
		return StatusView{}, err
	}
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		return StatusView{}, ErrNotConfigured
	}
	apiKey, err := s.vault.Decrypt(cfg.KeyEnc)
	if err != nil {
		return StatusView{}, err
	}
	start := time.Now()
	check, testErr := s.client.TestConnection(ctx, apiKey)
	elapsed := int(time.Since(start).Milliseconds())
	now := time.Now().UTC()
	cfg.LastCheckAt = &now
	cfg.UpdatedAt = now
	if testErr != nil {
		status := StatusOf(testErr)
		cfg.Status = string(status)
		cfg.Error = providerDetailString(testErr)
		cfg.LatencyMS = elapsed
		s.breakerFailure()
		s.logger.Warn("jev.test_failed", "provider", cfg.Provider, "status", status, "err", testErr)
	} else {
		cfg.Status = string(StatusOK)
		cfg.Error = ""
		cfg.LatencyMS = int(check.Latency.Milliseconds())
		s.breakerSuccess()
		s.logger.Info("jev.test_ok", "provider", cfg.Provider, "model", check.Model, "latency_ms", cfg.LatencyMS)
	}
	if err := s.store.SaveJevConfig(ctx, *cfg); err != nil {
		return StatusView{}, err
	}
	s.mu.Lock()
	copyCfg := *cfg
	s.cfg = &copyCfg
	s.loaded = true
	s.mu.Unlock()
	return viewFromConfig(cfg), nil
}

func providerDetailString(err error) string {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Detail
	}
	return err.Error()
}

// Remove deletes the configuration and its encrypted key. Nexus returns to
// exactly the behavior without Jev.
func (s *Service) Remove(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.store.DeleteJevConfig(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = nil
	s.loaded = true
	s.mu.Unlock()
	s.logger.Info("jev.removed")
	return nil
}

// Startup performs the single cached capability check at daemon boot. It does
// nothing when no key is configured and never blocks daemon startup.
func (s *Service) Startup(ctx context.Context) {
	cfg, err := s.snapshot(ctx)
	if err != nil {
		s.logger.Warn("jev.startup_load", "err", err)
		return
	}
	if cfg == nil || strings.TrimSpace(cfg.KeyEnc) == "" {
		return
	}
	view, err := s.Test(ctx)
	if err != nil {
		s.logger.Warn("jev.startup_test", "err", err)
		return
	}
	if view.Status != string(StatusOK) {
		s.logger.Warn("jev.startup_unavailable", "status", view.Status, "detail", view.Detail)
	}
}
