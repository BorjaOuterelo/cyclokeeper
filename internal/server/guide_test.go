package server

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInstructionsFitAndNameEveryGuide(t *testing.T) {
	if n := utf8.RuneCountInString(instructions); n > maxInstructions {
		t.Errorf("instructions have %d characters; assistants may cut them at %d, so move details to a guide", n, maxInstructions)
	}
	srv, _ := start(t)
	c := connect(t, srv.URL)
	if got := c.s.InitializeResult().Instructions; got != instructions {
		t.Errorf("the client got %q", got)
	}
	files, err := guides.ReadDir("guides")
	if err != nil || len(files) != len(guideTopics) {
		t.Errorf("%d guide files for %d topics, %v", len(files), len(guideTopics), err)
	}
	for _, topic := range guideTopics {
		if !strings.Contains(instructions, "- "+topic+": ") {
			t.Errorf("the instructions do not mention the guide %s", topic)
		}
		var out guideOut
		c.must("get_guide", obj{"topic": topic}, &out)
		if !strings.HasPrefix(out.Guide, "# ") {
			t.Errorf("guide %s = %q", topic, out.Guide)
		}
	}
	if c.call("get_guide", obj{"topic": "brakes"}, nil) {
		t.Error("unknown topic accepted")
	}
}
