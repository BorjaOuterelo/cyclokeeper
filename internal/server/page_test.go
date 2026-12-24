package server

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestShowBikeHasAPage(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	list, err := c.s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var uri string
	var answer any
	for _, tool := range list.Tools {
		b, err := json.Marshal(tool.Meta)
		if err != nil {
			t.Fatal(err)
		}
		var meta struct {
			UI struct {
				ResourceURI string `json:"resourceUri"`
			} `json:"ui"`
		}
		if err := json.Unmarshal(b, &meta); err != nil {
			t.Fatal(err)
		}
		if (meta.UI.ResourceURI != "") != (tool.Name == "show_bike") {
			t.Errorf("%s has the page %q", tool.Name, meta.UI.ResourceURI)
		}
		if uri += meta.UI.ResourceURI; tool.Name == "show_bike" {
			answer = tool.OutputSchema
		}
	}
	got, err := c.s.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatal(err)
	}
	page := got.Contents[0]
	if page.MIMEType != "text/html;profile=mcp-app" || !strings.HasPrefix(uri, "ui://") || !strings.HasPrefix(page.Text, "<!doctype html>") {
		t.Errorf("%s is %s", uri, page.MIMEType)
	}
	// The app blocks anything from outside, and what is in the log is no HTML.
	for _, bad := range []string{"http:", "https:", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval("} {
		if strings.Contains(page.Text, bad) {
			t.Errorf("the page has %q", bad)
		}
	}
	// Each field that the page shows is one that the tool gives.
	schema, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range regexp.MustCompile(`\b[a-z]\.([a-z]+(?:_[a-z]+)+)\b`).FindAllStringSubmatch(page.Text, -1) {
		if !strings.Contains(string(schema), `"`+field[1]+`"`) {
			t.Errorf("show_bike does not give %s", field[1])
		}
	}
}
