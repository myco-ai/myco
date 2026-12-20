package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/config"
)

func TestNativeApprovalInvalidLocalPolicyFailsBeforeConnecting(t *testing.T) {
	e, log := startupEnv(t, context.Background())
	cfg := &config.Config{Runner: config.Runner{NativeApproval: "approve-everything"}}
	_, err := e.buildRunner("fixture.yaml", cfg, runnerShared{}, runnerOverrides{}, log)
	if err == nil || !strings.Contains(err.Error(), "native approval policy") {
		t.Fatalf("invalid permission policy accepted: %v", err)
	}
}
