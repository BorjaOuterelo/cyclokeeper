package server

import (
	"context"
	"embed"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxInstructions is where Claude Code cuts a server's instructions.
const maxInstructions = 4096

//go:embed guides/*.md
var guides embed.FS

var guideTopics = []string{"services", "parts", "wet_rides", "wax"}

type guideIn struct {
	Topic string `json:"topic" jsonschema:"services, parts, wet_rides or wax"`
}

type guideOut struct {
	Guide string `json:"guide"`
}

// getGuide is a tool because every assistant can call one. Few read an MCP
// server's resources, prompts or skills.
func getGuide(_ context.Context, _ *mcp.CallToolRequest, in guideIn) (*mcp.CallToolResult, guideOut, error) {
	for _, topic := range guideTopics {
		if topic == key(in.Topic) {
			text, err := guides.ReadFile("guides/" + topic + ".md")
			return nil, guideOut{string(text)}, err
		}
	}
	return nil, guideOut{}, fmt.Errorf("unknown topic %q; use one of: %s", in.Topic, strings.Join(guideTopics, ", "))
}
