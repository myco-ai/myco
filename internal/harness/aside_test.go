package harness

import (
	"os"
	"strings"
	"testing"
)

func TestAsideCapabilityEnvironmentHasNoRunCredentials(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	for _, k := range []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "MYCO_TOKEN", "MYCO_MESSAGE_ID"} {
		t.Setenv(k, "private")
	}
	env := AsideProbeEnvironment(t.TempDir())
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "ANTHROPIC_AUTH_TOKEN" || k == "ANTHROPIC_BASE_URL" || k == "OPENAI_API_KEY" || k == "MYCO_TOKEN" || k == "MYCO_MESSAGE_ID" {
			t.Fatal("capability probe inherited run credentials")
		}
	}
}
