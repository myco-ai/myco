package integration_test

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPDefinitionsPermissionsAndCompatibility(t *testing.T) {
	ctx := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	a := h.admin()
	d := api.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth"}
	if _, e := a.PutMCPServer(ctx, d, true); e != nil {
		t.Fatal(e)
	}
	if x, _ := a.MCPServers(ctx); len(x.Servers) != 0 {
		t.Fatal("dry run wrote")
	}
	if _, e := a.PutMCPServer(ctx, d, false); e != nil {
		t.Fatal(e)
	}
	coord := h.client(h.register(api.RegisterRequest{Name: "coord"}))
	strangerToken := h.register(api.RegisterRequest{Name: "stranger"})
	if x, e := coord.MCPServers(ctx); e != nil || len(x.Servers) != 1 {
		t.Fatal(x, e)
	}
	if _, e := coord.PutMCPServer(ctx, d, false); e == nil {
		t.Fatal("agent edited workspace")
	}
	if _, e := a.CreateProject(ctx, api.CreateProjectRequest{Name: "demo", Visibility: "members"}); e != nil {
		t.Fatal(e)
	}
	role := "coordinator"
	if _, e := a.PutProjectMember(ctx, "demo", "coord", api.ProjectMemberRequest{Role: &role}); e != nil {
		t.Fatal(e)
	}
	db, e := sqlite.Open(h.db)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ExecContext(ctx, `UPDATE agents SET owner='unrelated-owner' WHERE name='stranger'`); e != nil {
		t.Fatal(e)
	}
	db.Close()
	privateReq, _ := http.NewRequest("GET", h.url+"/v1/projects/demo/mcp", nil)
	privateReq.Header.Set("Authorization", "Bearer "+strangerToken)
	privateResp, e := http.DefaultClient.Do(privateReq)
	if e != nil {
		t.Fatal(e)
	}
	privateResp.Body.Close()
	if privateResp.StatusCode != 404 && privateResp.StatusCode != 403 {
		t.Fatal("private project exposed", privateResp.StatusCode)
	}
	off := false
	over := api.ProjectMCP{"tracker": {Enabled: &off}}
	if e := coord.PutProjectMCP(ctx, "demo", over, false); e != nil {
		t.Fatal(e)
	}
	local := api.MCPDefinition{Name: "local", Transport: "stdio", Command: "example-mcp", Auth: "none"}
	if e := coord.PutProjectMCP(ctx, "demo", api.ProjectMCP{"local": local}, false); e == nil {
		t.Fatal("coordinator installed executable")
	}
	if e := a.PutProjectMCP(ctx, "demo", api.ProjectMCP{"local": local}, false); e != nil {
		t.Fatal(e)
	}
	saved, e := a.ProjectMCP(ctx, "demo")
	if e != nil {
		t.Fatal(e)
	}
	x := saved["local"]
	x.Enabled = &off
	saved["local"] = x
	if e = coord.PutProjectMCP(ctx, "demo", saved, false); e != nil {
		t.Fatal("coordinator could not toggle existing stdio", e)
	}
	x.Command = "different-executable"
	saved["local"] = x
	if e = coord.PutProjectMCP(ctx, "demo", saved, false); e == nil {
		t.Fatal("coordinator changed stdio executable")
	}
	if _, e := a.PutMCPServer(ctx, local, false); e != nil {
		t.Fatal(e)
	}
	if e := a.RemoveMCPServer(ctx, "local", false); e != nil {
		t.Fatal(e)
	}
	// Unknown credential fields are rejected and never persisted.
	req, _ := http.NewRequest("PUT", h.url+"/v1/mcp/servers", strings.NewReader(`{"name":"bad","token":"never-store-me"}`))
	req.Header.Set("Authorization", "Bearer "+adminToken)
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("credential field accepted", resp.StatusCode)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	c, _ := client.New(old.URL, "test")
	if x, e := c.MCPServers(ctx); e != nil || len(x.Servers) != 0 {
		t.Fatal(x, e)
	}
	if e := c.ReportMCPStatus(ctx, []api.MCPConnectionStatus{{Name: "tracker", Status: "ok"}}); e != nil {
		t.Fatal("old Hub status compatibility", e)
	}
	if x, e := c.MachineMCP(ctx, "missing"); e != nil || len(x.Servers) != 0 {
		t.Fatal("old Hub machine compatibility", e)
	}
	if x, e := c.ProjectMCP(ctx, "demo"); e != nil || len(x) != 0 {
		t.Fatal(x, e)
	}
}
