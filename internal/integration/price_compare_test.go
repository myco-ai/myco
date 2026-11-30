package integration_test

import (
	"bytes"
	"encoding/json"
	"github.com/myco-ai/myco/internal/testutil"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// Exercise the published schema and the production UI against real Hub data.
// The test agent token stays on stdin and in the Node process, never in the page.
func TestShoppingComparisonAgentToPage(t *testing.T) {
	root := testutil.AppsRoot(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is needed for shopping comparison browser acceptance")
	}
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	token := h.register(api.RegisterRequest{Name: "comparison-agent", Binding: api.Binding{Harness: "codex", SessionID: "comparison-test"}})
	used, err := h.client(token).UseTemplate(c, "myco/price-compare", api.TemplateUse{Name: "Shopping acceptance"})
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		URL   string `json:"url"`
		Token string `json:"token"`
		Page  string `json:"page"`
	}{h.url, token, used.Page.ID}
	input, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the original 30-second case budget. A longer child timeout cannot
	// outlive it; Playwright API diagnostics identify the actual blocked step.
	cmd := exec.CommandContext(c, node, filepath.Join(root, "templates", "price-compare.integration.mjs"))
	cmd.Env = append(testutil.AppsEnv(t), "DEBUG=pw:api")
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(input)
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shopping browser acceptance: %v\n%s", err, result)
	}
	if reason := browserFixtureSkip(result); reason != "" {
		t.Skip(reason)
	}
	t.Log(string(result))
}

// Diagnostics can precede a fixture's dependency marker on stderr. Keep that
// marker visible to the CI verifier instead of reporting a false browser pass.
func browserFixtureSkip(output []byte) string {
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "SKIP ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func TestBrowserFixtureDiagnosticsCannotHideDependencySkip(t *testing.T) {
	for _, output := range []string{"SKIP browser missing\n", "pw:api browserType.launch started\nSKIP browser missing\n"} {
		if got := browserFixtureSkip([]byte(output)); got != "SKIP browser missing" {
			t.Fatalf("dependency marker lost: %q", got)
		}
	}
	if got := browserFixtureSkip([]byte("PASS text includes SKIP as ordinary content\n")); got != "" {
		t.Fatalf("ordinary output was treated as a skip: %q", got)
	}
}
