package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The guides are also served as a skill, which some assistants load by
// themselves when a conversation calls for it. The SDK has no helper for the
// Skills extension, so its two methods are here. Specification:
// https://modelcontextprotocol.io/extensions/skills/overview

const (
	skillsExtension  = "io.modelcontextprotocol/skills"
	skillName        = "bike-maintenance"
	skillDescription = "How to track bike maintenance with Cyclokeeper: what is due, logging services and chain waxing, wax pots and additives, wet rides, parts, to-dos and the bike's diary. Use it when the user talks about their bikes' upkeep or parts, or asks for advice on waxing."
	skillRoot        = "skill://" + skillName + "/"
	skillURI         = skillRoot + "SKILL.md"
)

const skillBody = `
# Bike maintenance with Cyclokeeper

Use the tools of the Cyclokeeper server. They work out what is due: report their answer and do not recalculate it.

Read the file for the task at hand first. They are the same texts that the get_guide tool gives, so there is no need for both.

- [services.md](services.md): logging work, workshop visits, top-ups, jobs never logged.
- [parts.md](parts.md): fitting, swapping, sharing, importing or merging parts, and trainers.
- [wet_rides.md](wet_rides.md): rain, mud and how they count.
- [wax.md](wax.md): waxing, pots, additives, intervals and any advice about them.
- [diary.md](diary.md): crashes, purchases, to-dos, and a summary of a bike for others.
`

type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type skill struct {
	URI         string            `json:"uri"`
	Frontmatter map[string]string `json:"frontmatter"`
	Resources   []skillFile       `json:"resources"`
}

type listSkillsParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type getSkillParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

// skillResult has what the extension requires in every answer.
type skillResult struct {
	mcp.ResultBase
	mcp.Cacheable
	ResultType string `json:"resultType"`
}

type listSkillsResult struct {
	skillResult
	Skills []skill `json:"skills"`
}

type getSkillResult struct {
	skillResult
	Skill skill `json:"skill"`
}

// The texts only change with a new version, and hold nothing of the rider's.
var skillCache = mcp.Cacheable{TTLMs: 5 * 60 * 1000, CacheScope: "public"}

func skillCapabilities() *mcp.ServerCapabilities {
	c := &mcp.ServerCapabilities{Resources: &mcp.ResourceCapabilities{}}
	c.AddExtension(skillsExtension, nil)
	return c
}

func registerSkill(s *mcp.Server) error {
	frontmatter := map[string]string{"name": skillName, "description": skillDescription}
	description, err := json.Marshal(skillDescription) // a JSON string is also valid YAML
	if err != nil {
		return err
	}
	names := []string{"SKILL.md"}
	texts := map[string]string{"SKILL.md": fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s", skillName, description, skillBody)}
	for _, topic := range guideTopics {
		text, err := guides.ReadFile("guides/" + topic + ".md")
		if err != nil {
			return err
		}
		names = append(names, topic+".md")
		texts[topic+".md"] = string(text)
	}

	entry := skill{URI: skillURI, Frontmatter: frontmatter}
	for _, name := range names {
		uri, text := skillRoot+name, texts[name]
		entry.Resources = append(entry.Resources, skillFile{uri, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(text))), len(text)})
		s.AddResource(&mcp.Resource{URI: uri, Name: name, MIMEType: "text/markdown"},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Cacheable: skillCache,
					Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: text}}}, nil
			})
	}

	base := skillResult{Cacheable: skillCache, ResultType: "complete"}
	if err := mcp.AddReceivingCustomMethod(s, "skills/list",
		func(context.Context, *mcp.ServerSession, *listSkillsParams) (*listSkillsResult, error) {
			return &listSkillsResult{base, []skill{entry}}, nil
		}); err != nil {
		return err
	}
	return mcp.AddReceivingCustomMethod(s, "skills/get",
		func(_ context.Context, _ *mcp.ServerSession, p *getSkillParams) (*getSkillResult, error) {
			if p == nil || p.URI != skillURI {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "unknown skill"}
			}
			return &getSkillResult{base, entry}, nil
		})
}
