package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskWaitingHelpAndOldHub(t *testing.T) {
	h := &harnessT{t, map[string]string{"MYCO_CONFIG": filepath.Join(t.TempDir(), "config.yaml"), "HOME": t.TempDir()}}
	code, out, stderr := h.run("task", "waiting", "--help")
	if code != 0 || !strings.Contains(out, "--project") || !strings.Contains(out, "--for") {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = h.run("schema", "--all")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, "task waiting") {
		t.Fatal(code, out, stderr)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	h.env["MYCO_HUB"] = old.URL
	h.env["MYCO_TOKEN"] = "fake-agent-token"
	code, _, stderr = h.run("task", "waiting", "--project", "acme")
	if code != ExitUsage || !strings.Contains(stderr, `"error":"unsupported"`) {
		t.Fatal(code, stderr)
	}
}
