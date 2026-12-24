package server

import (
	"context"
	_ "embed"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// show_bike comes with a page, which an app that supports MCP Apps shows in the
// conversation. Other apps get the same answer as text. The SDK has no helper
// for it. Specification: https://modelcontextprotocol.io/extensions/apps/overview

const (
	bikePageURI  = "ui://cyclokeeper/bike"
	pageMIMEType = "text/html;profile=mcp-app"
)

//go:embed page/bike.html
var bikePage string

// hasBikePage links a tool to the page that shows its answer.
var hasBikePage = mcp.Meta{"ui": map[string]any{"resourceUri": bikePageURI}}

func registerPage(s *mcp.Server) {
	s.AddResource(&mcp.Resource{URI: bikePageURI, Name: "bike-page", Title: "Bike page", MIMEType: pageMIMEType,
		Description: "Shows the answer of show_bike to the user. It holds no data of its own."},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: bikePageURI, MIMEType: pageMIMEType, Text: bikePage,
				Meta: mcp.Meta{"ui": map[string]any{"prefersBorder": true}}}}}, nil
		})
}
