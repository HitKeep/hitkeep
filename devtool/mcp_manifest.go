package devtool

import (
	"fmt"
	"os"
	"path/filepath"
)

const DeveloperMCPManifestSchemaVersion = "hk.dev/mcp-manifest/v5"

const developerMCPServerName = "hitkeep-dev"

type MCPServerDefinition struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type MCPClientConfiguration struct {
	MCPServers map[string]MCPServerDefinition `json:"mcpServers"`
}

type DeveloperMCPManifest struct {
	SchemaVersion    string                 `json:"schema_version"`
	ServerName       string                 `json:"server_name"`
	Transport        string                 `json:"transport"`
	Scope            string                 `json:"scope"`
	WorkspaceRouting string                 `json:"workspace_routing"`
	Delegation       string                 `json:"delegation"`
	ProtocolMode     string                 `json:"protocol_mode"`
	Notifications    []string               `json:"notifications"`
	Command          string                 `json:"command"`
	Args             []string               `json:"args"`
	ClientConfig     MCPClientConfiguration `json:"client_config"`
}

// MCPManifest returns a one-time central registration anchored to this
// checkout's portable launcher. The server handles requests in process using
// the configured fallback or an explicit workspace from its cached catalog.
func (a *App) MCPManifest() (DeveloperMCPManifest, error) {
	launcher := filepath.Join(a.workspace.Root, "hk")
	info, err := os.Lstat(launcher)
	if err != nil {
		return DeveloperMCPManifest{}, fmt.Errorf("resolve hk launcher: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return DeveloperMCPManifest{}, fmt.Errorf("hk launcher must be a regular executable file: %s", launcher)
	}
	arguments := []string{"mcp", "serve", "--fallback-workspace", a.workspace.Root}
	definition := MCPServerDefinition{Command: launcher, Args: arguments}
	return DeveloperMCPManifest{
		SchemaVersion:    DeveloperMCPManifestSchemaVersion,
		ServerName:       developerMCPServerName,
		Transport:        "stdio",
		Scope:            "central",
		WorkspaceRouting: "server-catalog",
		Delegation:       "in-process",
		ProtocolMode:     "stateless",
		Notifications:    []string{"progress"},
		Command:          definition.Command,
		Args:             arguments,
		ClientConfig: MCPClientConfiguration{MCPServers: map[string]MCPServerDefinition{
			developerMCPServerName: definition,
		}},
	}, nil
}
