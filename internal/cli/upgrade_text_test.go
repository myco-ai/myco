package cli

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/release"
)

// "Up to date" only when GitHub answered; a mirror-only answer says the
// official latest is unknown, marks a lagging mirror and names --version.
func TestUpToDateText(t *testing.T) {
	if got := upToDateText(nil, "v0.25.15"); got != "myco v0.25.15 is up to date" {
		t.Fatalf("no discovery: %q", got)
	}
	if got := upToDateText(&release.Discovery{Tag: "v0.25.15", Source: release.SourceDownload, Confirmed: true}, "v0.25.15"); got != "myco v0.25.15 is up to date" {
		t.Fatalf("confirmed: %q", got)
	}
	behind := upToDateText(&release.Discovery{Tag: "v0.25.12", Source: release.SourceMirror}, "v0.25.15")
	for _, want := range []string{"could not confirm the official latest release", "v0.25.12", "the mirror is behind", "myco upgrade --version"} {
		if !strings.Contains(behind, want) {
			t.Errorf("mirror behind: %q lacks %q", behind, want)
		}
	}
	if strings.Contains(behind, "up to date") {
		t.Errorf("mirror-only must not say up to date: %q", behind)
	}
	same := upToDateText(&release.Discovery{Tag: "v0.25.15", Source: release.SourceMirror}, "v0.25.15")
	if !strings.Contains(same, "could not confirm") || strings.Contains(same, "behind") {
		t.Errorf("mirror same: %q", same)
	}
}
