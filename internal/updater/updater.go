package updater

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ReleaseInfo describes the latest release returned by GitHub Releases.
type ReleaseInfo struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	ReleaseURL     string `json:"release_url"`
	Notes          string `json:"notes,omitempty"`
}

// CheckLatest queries the GitHub Releases API and compares against currentVersion.
func CheckLatest(client *http.Client, currentVersion string) (*ReleaseInfo, error) {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	apiURL := url.URL{
		Scheme: "https",
		Host:   "api.github.com",
		Path:   "/repos/lemonevo/CastDeck/releases/latest",
	}
	req, err := http.NewRequest(http.MethodGet, apiURL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CastDeck")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release check failed: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}
	return ParseReleaseResponse(body, currentVersion)
}

// ParseReleaseResponse decodes GitHub's /releases/latest JSON and computes HasUpdate.
func ParseReleaseResponse(body []byte, currentVersion string) (*ReleaseInfo, error) {
	var parsed struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	latest := strings.TrimSpace(parsed.TagName)
	relURL := strings.TrimSpace(parsed.HTMLURL)
	if relURL == "" {
		relURL = (&url.URL{Scheme: "https", Host: "github.com", Path: "/lemonevo/CastDeck/releases"}).String()
	}
	return &ReleaseInfo{
		CurrentVersion: currentVersion,
		LatestVersion:  latest,
		HasUpdate:      CompareVersions(currentVersion, latest) < 0,
		ReleaseURL:     relURL,
		Notes:          strings.TrimSpace(parsed.Body),
	}, nil
}

// CompareVersions compares two semver-like strings (ignoring leading 'v' and '-...' suffixes).
// Returns -1 if a < b, 0 if equal, 1 if a > b.
func CompareVersions(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	n := max(len(pa), len(pb))
	for i := range n {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func parseVersionParts(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	if v == "" {
		return nil
	}
	segs := strings.Split(v, ".")
	out := make([]int, 0, len(segs))
	for _, s := range segs {
		n, _ := strconv.Atoi(strings.TrimSpace(s))
		out = append(out, n)
	}
	return out
}
