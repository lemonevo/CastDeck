package renderer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindPotPlayerBinaryResolvesFileAndDirectory(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "PotPlayer64.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub exe: %v", err)
	}

	// Direct file path (including surrounding quotes).
	got, err := FindPotPlayerBinary(`"` + exe + `"`)
	if err != nil {
		t.Fatalf("FindPotPlayerBinary(file) error = %v", err)
	}
	if got != exe {
		t.Fatalf("FindPotPlayerBinary(file) = %q, want %q", got, exe)
	}

	// Directory path should resolve to PotPlayer64.exe inside it.
	got, err = FindPotPlayerBinary(dir)
	if err != nil {
		t.Fatalf("FindPotPlayerBinary(dir) error = %v", err)
	}
	if got != exe {
		t.Fatalf("FindPotPlayerBinary(dir) = %q, want %q", got, exe)
	}

	// When PotPlayerMini64.exe also exists, it takes priority over PotPlayer64.exe.
	mini := filepath.Join(dir, "PotPlayerMini64.exe")
	if err := os.WriteFile(mini, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write mini exe: %v", err)
	}
	got, err = FindPotPlayerBinary(dir)
	if err != nil {
		t.Fatalf("FindPotPlayerBinary(dir with mini) error = %v", err)
	}
	if got != mini {
		t.Fatalf("FindPotPlayerBinary(dir with mini) = %q, want %q", got, mini)
	}
}
