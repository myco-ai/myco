package cli

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/builtin"
)

func TestDoctorSessionCopyNotMadeYet(t *testing.T) {
	h, err := builtin.Registry().New("claude", harness.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	status, detail, _ := doctorSession(h, harness.ForkMarker("aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"))
	if status != "ok" || !strings.Contains(detail, "made on its first task") {
		t.Fatalf("copy still to be made: %s %s", status, detail)
	}
	if status, _, _ = doctorSession(h, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"); status != "warn" {
		t.Fatalf("missing transcript: %s", status)
	}
}
