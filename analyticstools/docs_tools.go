package analyticstools

import (
	"context"
	"net/url"
	"strings"
)

const (
	ToolSearchDocs      = "hitkeep_search_docs"
	ToolGetDoc          = "hitkeep_get_doc"
	ToolGetAPIReference = "hitkeep_get_api_reference"
)

type docQueryInput struct {
	Query string `json:"query" jsonschema:"Search query for official HitKeep docs."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum rows to return. Defaults to 10 and is capped at 50."`
}

type docPathInput struct {
	Path string `json:"path" jsonschema:"Official HitKeep docs path or URL."`
}

type apiReferenceInput struct {
	PathOrOperation string `json:"path_or_operation" jsonschema:"Method and path such as GET /api/sites/{id}/takeout, operation slug, or official API docs URL."`
}

type DocSearchOutput struct {
	Results []docSearchResult `json:"results"`
}

// DocOutput is one official docs page as markdown.
type DocOutput struct {
	URL      string `json:"url"`
	Path     string `json:"path"`
	Markdown string `json:"markdown"`
}

// DocsTools returns the official docs lookup tools, or none when docs are off.
func DocsTools(docs *Docs) []Tool {
	if docs == nil {
		return nil
	}
	fetch := func(ctx context.Context, path string) (DocOutput, error) {
		page, err := docs.GetMarkdown(ctx, path)
		return DocOutput(page), err
	}
	return []Tool{
		define(ToolSearchDocs, "Search HitKeep Docs",
			"Search official HitKeep documentation for setup, metric definitions, filters, limits, and product behavior. Use it before answering how HitKeep works.",
			true, func(ctx context.Context, _ Call, in docQueryInput) (DocSearchOutput, error) {
				results, err := docs.Search(ctx, in.Query, normalizeLimit(in.Limit))
				return DocSearchOutput{Results: results}, err
			}),
		define(ToolGetDoc, "Get HitKeep Doc",
			"Fetch one official HitKeep docs page as markdown, by path or URL from hitkeep_search_docs.",
			true, func(ctx context.Context, _ Call, in docPathInput) (DocOutput, error) {
				return fetch(ctx, in.Path)
			}),
		define(ToolGetAPIReference, "Get HitKeep API Reference",
			"Fetch a public REST operation as Markdown with its parameters, authentication and responses. Use the HTTP method and path template, operation slug or official API reference URL.",
			true, func(ctx context.Context, _ Call, in apiReferenceInput) (DocOutput, error) {
				path, err := docs.operationPath(ctx, in.PathOrOperation)
				if err != nil {
					return DocOutput{}, err
				}
				return fetch(ctx, path)
			}),
	}
}

// Use the published directory to resolve templates and Scalar fragments.
// A path shared by several methods must never silently select the wrong one.
func (c *Docs) operationPath(ctx context.Context, input string) (string, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return "", InvalidInput("path_or_operation is required")
	}
	method, path, hasMethod := strings.Cut(raw, " ")
	if !hasMethod {
		u, err := url.Parse(raw)
		if err != nil {
			return "", InvalidInput("invalid API reference")
		}
		if u.IsAbs() || u.Host != "" {
			if u.Scheme != c.base.Scheme || u.Host != c.base.Host {
				return "", InvalidInput("use the configured HitKeep docs origin")
			}
		}
		path = u.Path
		if strings.HasPrefix(u.Fragment, "tag/") {
			parts := strings.SplitN(u.Fragment, "/", 4)
			if len(parts) != 4 {
				return "", InvalidInput("include the HTTP method and path")
			}
			method, path = parts[2], "/"+parts[3]
		} else if strings.HasPrefix(path, "/api/operations/") || path == "/api/" || path == "/api/index.md" {
			return path, nil
		} else if !strings.HasPrefix(path, "/") {
			return "/api/operations/" + strings.Trim(path, "/") + "/", nil
		} else {
			method = ""
		}
	}
	index, err := c.GetMarkdown(ctx, "/api/index.md")
	if err != nil {
		return "", err
	}
	var match string
	for _, op := range parseCatalog(index.Markdown, c.base) {
		verb, route, _ := strings.Cut(op.Title, " ")
		if route != path || (method != "" && !strings.EqualFold(method, verb)) || !strings.HasPrefix(op.Path, "/api/operations/") {
			continue
		}
		if match != "" {
			return "", InvalidInput("multiple operations match, include the HTTP method")
		}
		match = op.Path
	}
	if match == "" {
		return "", InvalidInput("operation unavailable in the published API directory")
	}
	return match, nil
}
