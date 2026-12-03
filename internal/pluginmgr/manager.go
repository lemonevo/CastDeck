package pluginmgr

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultCatalogURL returns the default GitHub raw URL for the remote plugin catalog.
func DefaultCatalogURL() string {
	return (&url.URL{
		Scheme: "https",
		Host:   "raw.githubusercontent.com",
		Path:   "/lemonevo/CastDeck/main/plugins/index.json",
	}).String()
}

// Asset describes a platform-specific downloadable archive for a plugin.
type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256,omitempty"`
	Binary string `json:"binary"`
	Size   int64  `json:"size,omitempty"`
}

// PluginEntry describes one remote plugin in plugins/index.json.
type PluginEntry struct {
	ID               string           `json:"id"`
	Type             string           `json:"type"` // "renderer" or "protocol"
	Title            string           `json:"title"`
	Version          string           `json:"version"`
	Platform         string           `json:"platform"`
	Author           string           `json:"author"`
	Desc             string           `json:"desc"`
	DescEN           string           `json:"desc_en,omitempty"`
	SupportsParallel bool             `json:"supports_parallel,omitempty"`
	Assets           map[string]Asset `json:"assets"` // key: "<goos>/<goarch>", e.g. "darwin/arm64"
}

// Catalog is the remote JSON index hosted on GitHub.
type Catalog struct {
	SchemaVersion int           `json:"schema_version"`
	UpdatedAt     string        `json:"updated_at,omitempty"`
	Plugins       []PluginEntry `json:"plugins"`
}

// InstalledManifest is stored inside <cfgDir>/plugins/<id>/manifest.json after download.
type InstalledManifest struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	Title            string `json:"title"`
	Version          string `json:"version"`
	Platform         string `json:"platform"`
	Author           string `json:"author"`
	Desc             string `json:"desc"`
	DescEN           string `json:"desc_en,omitempty"`
	SupportsParallel bool   `json:"supports_parallel,omitempty"`
	Binary           string `json:"binary"`
	InstalledAt      string `json:"installed_at"`
	SizeBytes        int64  `json:"size_bytes"`
}

// Manager handles fetching remote plugin catalogs, downloading/verifying archives,
// installing to disk, and deleting plugin directories on uninstall.
type Manager struct {
	pluginsDir string
	catalogURL string
	httpClient *http.Client

	mu sync.Mutex
}

// New creates a Manager storing downloaded plugins under filepath.Join(cfgDir, "plugins").
func New(cfgDir, catalogURL string) *Manager {
	if strings.TrimSpace(catalogURL) == "" {
		catalogURL = strings.TrimSpace(os.Getenv("CASTDECK_PLUGIN_REPO"))
	}
	if catalogURL == "" {
		catalogURL = DefaultCatalogURL()
	}
	return &Manager{
		pluginsDir: filepath.Join(cfgDir, "plugins"),
		catalogURL: catalogURL,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// PluginsDir returns the local directory where downloaded plugins are stored.
func (m *Manager) PluginsDir() string { return m.pluginsDir }

// CatalogURL returns the active remote catalog URL.
func (m *Manager) CatalogURL() string { return m.catalogURL }

// SetCatalogURL updates the catalog URL (falling back to default if empty).
func (m *Manager) SetCatalogURL(raw string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultCatalogURL()
	}
	m.catalogURL = raw
}

// TargetKey returns the current OS/arch key (e.g. "darwin/arm64").
func TargetKey() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// FetchCatalog downloads and parses the remote plugins/index.json catalog.
func (m *Manager) FetchCatalog(ctx context.Context) (*Catalog, error) {
	m.mu.Lock()
	targetURL := m.catalogURL
	m.mu.Unlock()

	data, err := m.readResource(ctx, targetURL, 2*1024*1024)
	if err != nil {
		return nil, fmt.Errorf("fetch plugin catalog: %w", err)
	}
	var cat Catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return nil, fmt.Errorf("parse plugin catalog: %w", err)
	}
	return &cat, nil
}

// ListInstalled scans <cfgDir>/plugins/*/manifest.json and computes live on-disk sizes.
func (m *Manager) ListInstalled() []InstalledManifest {
	entries, err := os.ReadDir(m.pluginsDir)
	if err != nil {
		return nil
	}
	var out []InstalledManifest
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasSuffix(entry.Name(), ".tmp") {
			continue
		}
		dir := filepath.Join(m.pluginsDir, entry.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			continue
		}
		var mf InstalledManifest
		if err := json.Unmarshal(raw, &mf); err != nil || mf.ID == "" || mf.Binary == "" {
			continue
		}
		binPath := filepath.Join(dir, mf.Binary)
		if info, err := os.Stat(binPath); err != nil || info.IsDir() {
			continue
		}
		mf.SizeBytes = dirSizeBytes(dir)
		out = append(out, mf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// FindInstalled resolves an installed plugin by ID or display Title.
func (m *Manager) FindInstalled(idOrTitle string) (*InstalledManifest, string) {
	needle := strings.TrimSpace(idOrTitle)
	if needle == "" {
		return nil, ""
	}
	for _, mf := range m.ListInstalled() {
		if strings.EqualFold(mf.ID, needle) || mf.Title == needle {
			return &mf, filepath.Join(m.pluginsDir, mf.ID, mf.Binary)
		}
	}
	return nil, ""
}

// Install downloads the plugin archive for the current OS/arch from the remote catalog,
// verifies its SHA256 checksum (if provided), extracts it into <cfgDir>/plugins/<id>/,
// and writes manifest.json.
func (m *Manager) Install(ctx context.Context, idOrTitle string) (*InstalledManifest, error) {
	cat, err := m.FetchCatalog(ctx)
	if err != nil {
		return nil, err
	}
	var entry *PluginEntry
	needle := strings.TrimSpace(idOrTitle)
	for i := range cat.Plugins {
		if strings.EqualFold(cat.Plugins[i].ID, needle) || cat.Plugins[i].Title == needle {
			entry = &cat.Plugins[i]
			break
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("plugin %q not found in remote catalog", idOrTitle)
	}
	if !isSafeID(entry.ID) {
		return nil, fmt.Errorf("unsafe plugin id %q", entry.ID)
	}

	target := TargetKey()
	asset, ok := entry.Assets[target]
	if !ok || strings.TrimSpace(asset.URL) == "" || strings.TrimSpace(asset.Binary) == "" {
		return nil, fmt.Errorf("plugin %q has no package for %s", entry.Title, target)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.pluginsDir, 0o755); err != nil {
		return nil, err
	}

	tmpArchive, sumHex, err := m.downloadToTemp(ctx, asset.URL)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", entry.Title, err)
	}
	defer os.Remove(tmpArchive)

	if expected := strings.ToLower(strings.TrimSpace(asset.SHA256)); expected != "" && expected != sumHex {
		return nil, fmt.Errorf("checksum mismatch for %s: got %s, want %s", entry.ID, sumHex, expected)
	}

	stageDir := filepath.Join(m.pluginsDir, entry.ID+".tmp")
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stageDir)

	lowerURL := strings.ToLower(asset.URL)
	switch {
	case strings.HasSuffix(lowerURL, ".zip"):
		err = extractZip(tmpArchive, stageDir)
	case strings.HasSuffix(lowerURL, ".tar.gz"), strings.HasSuffix(lowerURL, ".tgz"):
		err = extractTarGz(tmpArchive, stageDir)
	default:
		// Raw executable fallback
		dst := filepath.Join(stageDir, filepath.Base(asset.Binary))
		err = copyFile(tmpArchive, dst, 0o755)
	}
	if err != nil {
		return nil, fmt.Errorf("extract %s: %w", entry.ID, err)
	}

	binPath := filepath.Join(stageDir, filepath.FromSlash(asset.Binary))
	if _, err := os.Stat(binPath); err != nil {
		return nil, fmt.Errorf("plugin archive missing binary %q", asset.Binary)
	}
	_ = os.Chmod(binPath, 0o755)

	mf := InstalledManifest{
		ID:               entry.ID,
		Type:             entry.Type,
		Title:            entry.Title,
		Version:          entry.Version,
		Platform:         entry.Platform,
		Author:           entry.Author,
		Desc:             entry.Desc,
		DescEN:           entry.DescEN,
		SupportsParallel: entry.SupportsParallel,
		Binary:           filepath.FromSlash(asset.Binary),
		InstalledAt:      time.Now().UTC().Format(time.RFC3339),
	}
	mfBytes, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(stageDir, "manifest.json"), mfBytes, 0o644); err != nil {
		return nil, err
	}

	finalDir := filepath.Join(m.pluginsDir, entry.ID)
	_ = os.RemoveAll(finalDir)
	if err := os.Rename(stageDir, finalDir); err != nil {
		return nil, err
	}
	mf.SizeBytes = dirSizeBytes(finalDir)
	return &mf, nil
}

// Uninstall deletes the plugin directory from disk, freeing storage space immediately.
func (m *Manager) Uninstall(idOrTitle string) error {
	mf, _ := m.FindInstalled(idOrTitle)
	targetID := strings.TrimSpace(idOrTitle)
	if mf != nil {
		targetID = mf.ID
	}
	if !isSafeID(targetID) {
		return fmt.Errorf("invalid plugin id %q", targetID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return os.RemoveAll(filepath.Join(m.pluginsDir, targetID))
}

func (m *Manager) readResource(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "file" {
		return os.ReadFile(u.Path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CastDeck-PluginManager")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func (m *Manager) downloadToTemp(ctx context.Context, rawURL string) (string, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", err
	}
	var src io.ReadCloser
	if u.Scheme == "file" {
		f, err := os.Open(u.Path)
		if err != nil {
			return "", "", err
		}
		src = f
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return "", "", err
		}
		req.Header.Set("User-Agent", "CastDeck-PluginManager")
		resp, err := m.httpClient.Do(req)
		if err != nil {
			return "", "", err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		src = resp.Body
	}
	defer src.Close()

	tmp, err := os.CreateTemp(m.pluginsDir, "dl-*")
	if err != nil {
		return "", "", err
	}
	hasher := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(src, 256*1024*1024))
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmp.Name())
		return "", "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp.Name())
		return "", "", closeErr
	}
	return tmp.Name(), hex.EncodeToString(hasher.Sum(nil)), nil
}

func extractTarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		target := filepath.Join(destDir, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("illegal archive path %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return nil
}

func extractZip(archivePath, destDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()

	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	for _, zf := range zr.File {
		target := filepath.Join(destDir, filepath.FromSlash(zf.Name))
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("illegal zip path %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		mode := zf.Mode() & 0o777
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func isSafeID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
