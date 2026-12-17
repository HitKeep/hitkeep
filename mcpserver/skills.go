package mcpserver

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/HitKeep/skills"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const skillsExtension = "io.modelcontextprotocol/skills"

type skillManifest struct {
	URI         string            `json:"uri"`
	Frontmatter map[string]string `json:"frontmatter"`
	Resources   []skillFile       `json:"resources"`
}

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type listSkillsResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string          `json:"resultType"`
	Skills     []skillManifest `json:"skills"`
}

type getSkillResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string        `json:"resultType"`
	Skill      skillManifest `json:"skill"`
}

// Register exact URIs. Neither a client-supplied path nor the docs origin
// participates in reading a skill. Each digest covers the bytes served.
func (s *service) registerSkills(server *mcp.Server) error {
	index, err := skills.PublicIndex("")
	if err != nil {
		return err
	}
	entries := make([]skillManifest, 0, len(index.Skills))
	for _, item := range index.Skills {
		root := "skill://" + item.Name + "/"
		entry := skillManifest{
			URI:         root + "SKILL.md",
			Frontmatter: map[string]string{"name": item.Name, "description": item.Description},
		}
		for _, filename := range []string{"SKILL.md", "references/procedure.md"} {
			content, err := skills.PublicFile(item.Name + "/" + filename)
			if err != nil {
				return err
			}
			uri := root + filename
			entry.Resources = append(entry.Resources, skillFile{
				URI: uri, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(content)), Size: len(content),
			})
			resource := &mcp.Resource{URI: uri, Name: item.Name, Description: item.Description, MIMEType: "text/markdown", Size: int64(len(content))}
			if filename != "SKILL.md" {
				resource.Name += "/procedure"
				resource.Description = "Analysis procedure for " + item.Name
			}
			text := string(content)
			server.AddResource(resource, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return markdownResource(uri, text), nil
			})
		}
		entries = append(entries, entry)
	}
	if err := mcp.AddReceivingCustomMethod(server, "skills/list", s.listSkills); err != nil {
		return err
	}
	if err := mcp.AddReceivingCustomMethod(server, "skills/get", s.getSkill); err != nil {
		return err
	}
	s.skills = entries
	return nil
}

func supportsSkills(meta mcp.Meta) bool {
	version, _ := meta[mcp.MetaKeyProtocolVersion].(string)
	return version >= "2026-07-28"
}

func (s *service) listSkills(_ context.Context, _ *mcp.ServerSession, params *mcp.ListResourcesParams) (*listSkillsResult, error) {
	if params == nil || !supportsSkills(params.Meta) {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Skills require sessionless MCP"}
	}
	if params.Cursor != "" {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Invalid skill cursor"}
	}
	return &listSkillsResult{Cacheable: privateCache(mcpListCacheTTL), ResultType: "complete", Skills: s.skills}, nil
}

func (s *service) getSkill(_ context.Context, _ *mcp.ServerSession, params *mcp.ReadResourceParams) (*getSkillResult, error) {
	if params == nil || !supportsSkills(params.Meta) {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Skills require sessionless MCP"}
	}
	for _, entry := range s.skills {
		if params.URI == entry.URI {
			return &getSkillResult{Cacheable: privateCache(mcpListCacheTTL), ResultType: "complete", Skill: entry}, nil
		}
	}
	return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Unknown skill URI"}
}
