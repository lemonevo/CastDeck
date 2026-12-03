package pluginmgr

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func createTestTarGz(t *testing.T, archivePath, binName string, content []byte) string {
	t.Helper()
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	if err := tw.WriteHeader(&tar.Header{
		Name: binName,
		Mode: 0o755,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	_ = tw.Close()
	_ = gw.Close()
	_ = f.Close()

	raw, _ := os.ReadFile(archivePath)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestRemoteCatalogInstallVerifyAndUninstallDeletesFiles(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "bilibili.tar.gz")
	payload := []byte("#!/bin/sh\necho ok\n")
	sumHex := createTestTarGz(t, archivePath, "castdeck-plugin-bilibili", payload)

	archiveURL := (&url.URL{Scheme: "file", Path: archivePath}).String()
	catalog := Catalog{
		SchemaVersion: 1,
		Plugins: []PluginEntry{
			{
				ID:               "bilibili",
				Type:             "protocol",
				Title:            "哔哩哔哩投屏（Bilibili 投屏）",
				Version:          "0.34",
				Platform:         "darwin,win32,linux",
				Author:           "lemonevo",
				SupportsParallel: true,
				Assets: map[string]Asset{
					TargetKey(): {
						URL:    archiveURL,
						SHA256: sumHex,
						Binary: "castdeck-plugin-bilibili",
						Size:   int64(len(payload)),
					},
				},
			},
		},
	}
	catBytes, _ := json.Marshal(catalog)
	catPath := filepath.Join(tmp, "index.json")
	if err := os.WriteFile(catPath, catBytes, 0o644); err != nil {
		t.Fatalf("write catalog: %v", err)
	}
	catURL := (&url.URL{Scheme: "file", Path: catPath}).String()

	cfgDir := filepath.Join(tmp, "cfg")
	mgr := New(cfgDir, catURL)

	// Install downloads, verifies SHA256, extracts to disk
	mf, err := mgr.Install(context.Background(), "bilibili")
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if mf.ID != "bilibili" || mf.SizeBytes <= 0 {
		t.Fatalf("unexpected manifest: %+v", mf)
	}
	found, binPath := mgr.FindInstalled("bilibili")
	if found == nil || binPath == "" {
		t.Fatalf("expected installed plugin on disk")
	}
	if _, err := os.Stat(binPath); err != nil {
		t.Fatalf("installed binary missing: %v", err)
	}

	// Uninstall deletes the plugin directory from disk
	if err := mgr.Uninstall("bilibili"); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.PluginsDir(), "bilibili")); !os.IsNotExist(err) {
		t.Fatalf("expected plugin directory deleted from disk, stat err=%v", err)
	}
	if len(mgr.ListInstalled()) != 0 {
		t.Fatalf("expected 0 installed plugins after uninstall")
	}
}
