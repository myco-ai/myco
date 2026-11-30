package cli

import (
	"context"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/mcp"
	"strings"
	"testing"
)

type mcpPrivateTestStore struct {
	value  mcp.Credential
	called bool
}

func (s *mcpPrivateTestStore) Get(string, string) (mcp.Credential, error) {
	if !s.called {
		return mcp.Credential{}, mcp.ErrMissing
	}
	return s.value, nil
}
func (s *mcpPrivateTestStore) Set(_, _ string, v mcp.Credential) error {
	s.value = v
	s.called = true
	return nil
}
func (s *mcpPrivateTestStore) Delete(string, string) error { s.called = false; return nil }
func TestUnifiedMCPLocalKeyValidationAndControl(t *testing.T) {
	store := &mcpPrivateTestStore{}
	manager := mcp.NewManager(store)
	d := domain.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "header", Header: "X-Key"}
	for _, raw := range []string{`{}`, `{"header":"private-key\r\nHost: evil"}`, `{"env":{"KEY":"private-key"}}`} {
		if e := saveMCPKey(manager, "hub", d, []byte(raw)); e == nil || strings.Contains(e.Error(), "private-key") {
			t.Fatal("bad key accepted or leaked")
		}
	}
	if store.called {
		t.Fatal("invalid key saved")
	}
	if e := saveMCPKey(manager, "hub", d, []byte(`{"header":"private-key"}`)); e != nil {
		t.Fatal(e)
	}
	result, e := mcpControl(context.Background(), manager, "hub", d, api.MCPMachineRequest{Action: "status"})
	if e != nil || result.Status != "ok" {
		t.Fatal("key not available")
	}
	if result, e = mcpControl(context.Background(), manager, "hub", d, api.MCPMachineRequest{Action: "logout"}); e != nil || result.Status != "needs_key" || store.called {
		t.Fatal("key not deleted")
	}
}

func TestUnifiedMCPLocalOAuthClientFile(t *testing.T) {
	store := &mcpPrivateTestStore{}
	manager := mcp.NewManager(store)
	d := domain.MCPDefinition{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "oauth", ClientID: "public-client", ClientSecretRequired: true}
	for _, raw := range []string{`{}`, `{"client_secret":"private-client\nsecret"}`, `{"client_secret":"private-client","header":"not-valid"}`, `{"client_secret":"private-client","access_token":"not-valid"}`, `{"client_secret":"private-client"} {}`} {
		if err := saveMCPKey(manager, "hub", d, []byte(raw)); err == nil || strings.Contains(err.Error(), "private-client") {
			t.Fatal("invalid OAuth client file accepted or echoed")
		}
	}
	if store.called {
		t.Fatal("invalid client was persisted")
	}
	if err := saveMCPKey(manager, "hub", d, []byte(`{"client_secret":"private-client"}`)); err != nil {
		t.Fatal(err)
	}
	if store.value.ClientSecret != "private-client" || store.value.ClientID != d.ClientID || store.value.AccessToken != "" {
		t.Fatal("local client credential was not saved")
	}
	result, err := mcpControl(context.Background(), manager, "hub", d, api.MCPMachineRequest{Action: "status"})
	if err != nil || result.Status != "needs_sign_in" {
		t.Fatal("client key saving was mistaken for authorization")
	}
}
