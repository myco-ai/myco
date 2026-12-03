package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestWakeCLIValidationUnsupportedAndSchema(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "MYCO_HUB": s.URL, "MYCO_TOKEN": "test-token"}}
	for _, args := range [][]string{{"wake", "list"}, {"wake", "show", "wak_example"}, {"wake", "pause", "wak_example"}, {"wake", "add", "--in", "1m", "--note", "Check"}} {
		code, _, err := h.run(args...)
		if code != ExitUsage || !strings.Contains(err, "unsupported") {
			t.Fatalf("%v: %d %s", args, code, err)
		}
	}
	for _, args := range [][]string{{"wake", "show"}, {"wake", "add", "--note", "Check"}, {"wake", "add", "--in", "1s", "--note", "Check"}, {"wake", "add", "--in", "1m", "--at", "2030-01-01T00:00:00Z", "--note", "Check"}, {"wake", "add", "--in", "1m", "--note", "Check", "--to", "other"}} {
		code, _, err := h.run(args...)
		if code != ExitUsage {
			t.Fatalf("%v: %d %s", args, code, err)
		}
	}
	code, out, err := h.run("schema", "--all")
	if code != ExitOK || !strings.Contains(out, "wake add") || !strings.Contains(out, "wake run") {
		t.Fatalf("schema %d %s", code, err)
	}
}
