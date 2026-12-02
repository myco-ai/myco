package integration_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestMCPOAuthClientCLIContractKeepsSecretOffHub(t *testing.T) {
	home, c := isolatedHome(t), ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	user := newCLI(t, h, filepath.Join(home, "user.yaml"))
	user.must(c, "agent", "register", "--name", "demo-owner-agent")
	d := api.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth", ClientID: "public-client-id", ClientIDRequired: true, ClientSecretRequired: true, OAuthScopes: []string{"issues:read"}, OAuthRedirectURI: "http://localhost:17643/oauth/callback"}
	data, _ := json.Marshal(d)
	file := filepath.Join(home, "definition.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	user.must(c, "mcp", "add", "--file", file)
	listed := user.must(c, "mcp", "list")
	if !strings.Contains(listed, "public-client-id") || !strings.Contains(listed, "client_secret_required") || !strings.Contains(listed, "oauth_redirect_uri") {
		t.Fatal("public OAuth client contract lost")
	}
	const secret = "private-client-secret-never-on-hub"
	privateFile := `{"client_secret":"` + secret + `"}`
	var out, errout bytes.Buffer
	code := cli.Run(c, []string{"mcp", "login", "tracker", "--file", "-", "--dry-run"}, strings.NewReader(privateFile), &out, &errout, func(k string) string { return user.env[k] }, false)
	if code != 10 || strings.Contains(out.String()+errout.String(), secret) {
		t.Fatal("dry-run leaked client secret")
	}
	// A Hub must never accept a client secret in the definition, at any scope.
	for _, path := range []string{"/v1/mcp/servers", "/v1/projects/demo/mcp"} {
		if path != "/v1/mcp/servers" {
			if _, err := h.admin().CreateProject(c, api.CreateProjectRequest{Name: "demo", Visibility: "members"}); err != nil {
				t.Fatal(err)
			}
		}
		raw := strings.TrimSuffix(string(data), "}") + `,"client_secret":"` + secret + `"}`
		if strings.Contains(path, "/projects/") {
			raw = `{"tracker":` + raw + `}`
		}
		req, _ := http.NewRequestWithContext(c, "PUT", h.url+path, strings.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 400 || strings.Contains(string(body), secret) {
			t.Fatal("Hub accepted or echoed client secret")
		}
	}
	db, err := sqlite.Open(h.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(c, "SELECT definitions FROM mcp_definitions")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var stored string
		if rows.Scan(&stored) != nil || strings.Contains(stored, secret) {
			t.Fatal("client secret entered Hub storage")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
