package planner

import (
	"context"
	"database/sql"
	"errors"
)

// GetJevConfig returns the single global Jev provider configuration.
func (s *Store) GetJevConfig(ctx context.Context) (JevConfig, error) {
	var c JevConfig
	var activated int
	var lastCheck sql.NullString
	var updated string
	err := s.db.QueryRowContext(ctx, `SELECT provider,model,api_key_enc,threshold,activated,status,error,latency_ms,last_check_at,updated_at FROM jev_config WHERE id=1`).
		Scan(&c.Provider, &c.Model, &c.KeyEnc, &c.Threshold, &activated, &c.Status, &c.Error, &c.LatencyMS, &lastCheck, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Activated = activated == 1
	if lastCheck.Valid && lastCheck.String != "" {
		ts := parseStamp(lastCheck.String)
		c.LastCheckAt = &ts
	}
	c.UpdatedAt = parseStamp(updated)
	return c, nil
}

// SaveJevConfig creates or replaces the single global Jev configuration.
func (s *Store) SaveJevConfig(ctx context.Context, c JevConfig) error {
	nowStamp := stamp(now())
	var lastCheck any
	if c.LastCheckAt != nil {
		lastCheck = stamp(*c.LastCheckAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO jev_config(id,provider,model,api_key_enc,threshold,activated,status,error,latency_ms,last_check_at,created_at,updated_at)
		VALUES(1,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			provider=excluded.provider,
			model=excluded.model,
			api_key_enc=excluded.api_key_enc,
			threshold=excluded.threshold,
			activated=excluded.activated,
			status=excluded.status,
			error=excluded.error,
			latency_ms=excluded.latency_ms,
			last_check_at=excluded.last_check_at,
			updated_at=excluded.updated_at`,
		c.Provider, c.Model, c.KeyEnc, c.Threshold, boolInt(c.Activated), c.Status, c.Error, c.LatencyMS, lastCheck, nowStamp, nowStamp)
	return err
}

// DeleteJevConfig removes the configuration and its encrypted key.
func (s *Store) DeleteJevConfig(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM jev_config WHERE id=1`)
	return err
}
