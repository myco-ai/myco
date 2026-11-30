package api

import "github.com/myco-ai/myco/internal/domain"

// MCPDefinition contains no credential values. MCPServer remains the CLI inventory type.
type MCPDefinition = domain.MCPDefinition
type MCPDefinitions struct {
	Servers []MCPDefinition `json:"servers"`
}
type ProjectMCP map[string]MCPDefinition
