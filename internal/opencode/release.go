package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, "https://api.github.com/repos/anomalyco/opencode/releases/latest", nil)
	if err != nil {
		releaseCache.err = err
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nexus-planner")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		releaseCache.err = err
		return Release{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		releaseCache.err = fmt.Errorf("github releases: HTTP %d", resp.StatusCode)
		return Release{}, releaseCache.err
	}
	var rel Release
	if err := json.Unmarshal(raw, &rel); err != nil {
		releaseCache.err = err
		return Release{}, err
	}
	releaseCache.at = time.Now()
	releaseCache.rel = rel
	releaseCache.err = nil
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
