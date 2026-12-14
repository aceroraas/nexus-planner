package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Release struct {
	Tag         string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	URL         string `json:"html_url"`
	PublishedAt string `json:"published_at"`
}

// ErrReleaseCheck is what callers (and the UI) see when the update check
// fails for any reason: GitHub rate limit, no releases, network down. The
// technical detail stays in the daemon log, not on screen.
var ErrReleaseCheck = errors.New("no se pudo comprobar si hay actualizaciones de opencode")

const latestReleaseURL = "https://api.github.com/repos/anomalyco/opencode/releases/latest"

var releaseCache struct {
	mu  sync.Mutex
	at  time.Time
	rel Release
	err error
}

// LatestRelease asks GitHub for the newest opencode release. The answer is
// cached for an hour so the assistant and the UI do not hammer the API.
func LatestRelease(ctx context.Context) (Release, error) {
	releaseCache.mu.Lock()
	defer releaseCache.mu.Unlock()
	if time.Since(releaseCache.at) < time.Hour && (releaseCache.err != nil || releaseCache.rel.Tag != "") {
		return releaseCache.rel, releaseCache.err
	}
	rel, err := fetchLatestRelease(ctx, latestReleaseURL)
	releaseCache.at = time.Now()
	releaseCache.rel = rel
	releaseCache.err = err
	return rel, err
}

func fetchLatestRelease(ctx context.Context, url string) (Release, error) {
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, url, nil)
	if err != nil {
		slog.Default().Warn("opencode.update_check_failed", "err", err)
		return Release{}, ErrReleaseCheck
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nexus-planner")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Default().Warn("opencode.update_check_failed", "err", err)
		return Release{}, ErrReleaseCheck
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		slog.Default().Warn("opencode.update_check_failed", "err", fmt.Errorf("github releases: HTTP %d", resp.StatusCode))
		return Release{}, ErrReleaseCheck
	}
	var rel Release
	if err := json.Unmarshal(raw, &rel); err != nil {
		slog.Default().Warn("opencode.update_check_failed", "err", err)
		return Release{}, ErrReleaseCheck
	}
	return rel, nil
}

func VersionLess(current, latest string) bool {
	current = strings.TrimPrefix(strings.TrimSpace(current), "v")
	latest = strings.TrimPrefix(strings.TrimSpace(latest), "v")
	if current == "" || latest == "" {
		return false
	}
	return current != latest
}
