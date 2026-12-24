package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

const confirmForm = "confirm"

// confirm asks the user, with a form, before history is lost. It returns the
// form to send, or nil to go on, and an error if the user did not agree.
//
// Only the app can answer the form. A parameter such as confirmed would protect
// nothing, as the model fills those in. An app without forms has its own way to
// ask before it runs a destructive tool, so there it goes on.
func confirm(req *mcp.CallToolRequest, question string) (*mcp.CallToolResult, error) {
	can := req.ClientCapabilities()
	if can == nil || can.Elicitation == nil || (can.Elicitation.Form == nil && can.Elicitation.URL != nil) {
		return nil, nil
	}
	reply, asked := req.Params.InputResponses[confirmForm]
	if !asked {
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{confirmForm: &mcp.ElicitParams{
			Mode:    "form",
			Message: question,
			RequestedSchema: &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{
				confirmForm: {Type: "boolean", Title: "Yes, go on", Description: "undo_last can take it back if you change your mind soon"},
			}},
		}}}, nil
	}
	answer, ok := reply.(*mcp.ElicitResult)
	switch {
	case !ok || answer.Action == "cancel":
		return nil, errors.New("the user did not answer the question, so nothing was changed; tell them")
	case answer.Action != "accept" || answer.Content[confirmForm] != true:
		return nil, errors.New("the user said no, so nothing was changed; do not try again unless they ask")
	}
	return nil, nil
}

// losing describes parts whose history is about to go.
func (t *tools) losing(ctx context.Context, ids ...int64) (string, error) {
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return "", err
	}
	var out []string
	for _, id := range ids {
		services, err := t.store.History(ctx, store.VisitFilter{PartID: id})
		if err != nil {
			return "", err // such as an unknown part
		}
		for _, p := range parts {
			if p.ID == id {
				out = append(out, fmt.Sprintf("%s (%s, %s)", p.Label(), count(len(p.Uses), "stretch on a bike", "stretches on a bike"), count(len(services), "service", "services")))
			}
		}
	}
	return strings.Join(out, ", "), nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
