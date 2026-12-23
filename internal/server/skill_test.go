package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An assistant refuses a skill whose files do not match what was announced.
func TestSkillIsServedAsAnnounced(t *testing.T) {
	srv, _ := start(t)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	if err := errors.Join(
		mcp.AddSendingCustomMethod[*listSkillsParams, *listSkillsResult](client, "skills/list"),
		mcp.AddSendingCustomMethod[*getSkillParams, *getSkillResult](client, "skills/get"),
	); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: withKey{}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	found, err := s.Discover(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c := found.Capabilities; c.Resources == nil || c.Tools == nil || c.Extensions[skillsExtension] == nil || found.Instructions != instructions {
		t.Errorf("announced = %+v", c)
	}

	list, err := mcp.CallCustomMethod[*listSkillsParams, *listSkillsResult](ctx, s, "skills/list", &listSkillsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Skills) != 1 || list.ResultType != "complete" || list.CacheScope == "" || list.TTLMs == 0 {
		t.Fatalf("list = %+v", list)
	}
	got, err := mcp.CallCustomMethod[*getSkillParams, *getSkillResult](ctx, s, "skills/get", &getSkillParams{URI: list.Skills[0].URI})
	if err != nil {
		t.Fatal(err)
	}
	if a, b := fmt.Sprint(got.Skill), fmt.Sprint(list.Skills[0]); a != b || got.ResultType != "complete" {
		t.Errorf("get = %s, list = %s", a, b)
	}

	texts := map[string]string{}
	for _, f := range got.Skill.Resources {
		r, err := s.ReadResource(ctx, &mcp.ReadResourceParams{URI: f.URI})
		if err != nil {
			t.Fatal(err)
		}
		text := r.Contents[0].Text
		if len(text) != f.Size || fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text))) != f.Digest || r.Contents[0].URI != f.URI || r.TTLMs == 0 {
			t.Errorf("%s does not match what was announced", f.URI)
		}
		texts[strings.TrimPrefix(f.URI, skillRoot)] = text
	}
	main := texts["SKILL.md"]
	head := regexp.MustCompile(`^---\nname: ([a-z0-9-]{1,64})\ndescription: (".*")\n---\n`).FindStringSubmatch(main)
	if head == nil {
		t.Fatalf("SKILL.md = %q", main)
	}
	var description string
	if err := json.Unmarshal([]byte(head[2]), &description); err != nil || description != got.Skill.Frontmatter["description"] || head[1] != got.Skill.Frontmatter["name"] {
		t.Errorf("frontmatter %q differs from %v", head, got.Skill.Frontmatter)
	}
	links := regexp.MustCompile(`\]\((.*?)\)`).FindAllStringSubmatch(main, -1)
	if len(links) != len(guideTopics) || len(texts) != len(guideTopics)+1 {
		t.Errorf("%d links and %d files for %d guides", len(links), len(texts), len(guideTopics))
	}
	for _, l := range links {
		if texts[l[1]] == "" {
			t.Errorf("SKILL.md links to %s, which is not served", l[1])
		}
	}

	var wire *jsonrpc.Error
	_, err = mcp.CallCustomMethod[*getSkillParams, *getSkillResult](ctx, s, "skills/get", &getSkillParams{URI: "skill://other/SKILL.md"})
	if !errors.As(err, &wire) || wire.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("unknown skill: %v", err)
	}
	if _, err = s.ReadResource(ctx, &mcp.ReadResourceParams{URI: skillRoot + "other.md"}); !errors.As(err, &wire) || wire.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("unknown file: %v", err)
	}
}
