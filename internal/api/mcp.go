package api

import (
	"github.com/myco-ai/myco/internal/domain"
	"time"
)

// MCPDefinition contains no credential values. A pre-registered OAuth client_id
// is public; client_secret_required is a local-input hint, never a secret value.
// MCPServer remains the CLI inventory type.
type MCPDefinition = domain.MCPDefinition
type MCPDefinitions struct {
	Servers []MCPDefinition `json:"servers"`
}
type ProjectMCP map[string]MCPDefinition

// MCPConnectionStatus is a machine-local observation, never credential material.
type MCPConnectionStatus = domain.MCPConnectionStatus

type MachineMCPStatus struct {
	Machine string                `json:"machine"`
	Servers []MCPConnectionStatus `json:"servers"`
}

// MCPMachineRequest never accepts plaintext keys. Login callback URLs carry a
// one-use authorization code only; token exchange happens on the target machine.
type MCPMachineRequest struct {
	Name     string `json:"name"`
	Project  string `json:"project,omitempty"`
	Action   string `json:"action"`
	FlowID   string `json:"flow_id,omitempty"`
	Redirect string `json:"redirect,omitempty"`
}
type MCPMachineResult struct {
	Name             string     `json:"name"`
	Status           string     `json:"status"`
	FlowID           string     `json:"flow_id,omitempty"`
	AuthorizationURL string     `json:"authorization_url,omitempty"`
	RedirectURI      string     `json:"redirect_uri,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	ToolsCount       int        `json:"tools_count,omitempty"`
}

const MCPCLI = "mcp-control"
