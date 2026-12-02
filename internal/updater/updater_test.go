package updater

import (
	"net/url"
	"testing"
)

func TestCompareVersionsAndParseRelease(t *testing.T) {
	if CompareVersions("0.8.0-go-alpha", "v1.1.1") >= 0 {
		t.Fatal("expected 0.8.0-go-alpha < v1.1.1")
	}
	if CompareVersions("v1.2.0", "1.2.0") != 0 {
		t.Fatal("expected v1.2.0 == 1.2.0")
	}
	if CompareVersions("1.3.0", "v1.2.9") <= 0 {
		t.Fatal("expected 1.3.0 > v1.2.9")
	}

	relURL := (&url.URL{Scheme: "https", Host: "example.com", Path: "/releases/tag/v1.1.2"}).String()
	raw := `{"tag_name":"v1.1.2","html_url":"` + relURL + `","body":"Bug fixes"}`
	info, err := ParseReleaseResponse([]byte(raw), "0.8.0-go-alpha")
	if err != nil {
		t.Fatalf("ParseReleaseResponse failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "v1.1.2" {
		t.Fatalf("unexpected ReleaseInfo: %+v", info)
	}
}
