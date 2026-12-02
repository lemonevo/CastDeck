package config

import (
	"path/filepath"
	"testing"
)

func TestSaveAndLoadPreservesUnknownPluginKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, SettingsFile)

	cfg := DefaultSettings()
	cfg.DLNAFriendlyName = "Living Room Go"
	cfg.Language = "zh_CN"
	cfg.RemoteControl = 1
	cfg.Extra["AirPlay_Port"] = 7200.0
	cfg.Extra["AirPlay_VideoSink"] = "osxvideosink"

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.DLNAFriendlyName != "Living Room Go" {
		t.Fatalf("unexpected friendly name: %q", loaded.DLNAFriendlyName)
	}
	if loaded.Language != "zh_CN" {
		t.Fatalf("unexpected language: %q", loaded.Language)
	}
	if loaded.Extra["AirPlay_VideoSink"] != "osxvideosink" {
		t.Fatalf("unknown plugin key was not preserved: %#v", loaded.Extra)
	}
	if len(loaded.RemoteControlPin) != 6 {
		t.Fatalf("expected 6-digit PIN when RemoteControl=1, got %q", loaded.RemoteControlPin)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cfg := DefaultSettings()
	cfg.Language = "fr_FR"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid Language error")
	}

	cfg = DefaultSettings()
	cfg.ApplicationPort = 70000
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid ApplicationPort error")
	}
}
