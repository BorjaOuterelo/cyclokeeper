package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWatch(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	script, err := os.ReadFile("watch.sh")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"watch.sh":  string(script),
		"update.sh": "#!/bin/bash\necho \"update $1\"\nexit 1\n", // a failed update must not end the watch
		"curl": `#!/bin/bash
echo "${@: -1}" >&2
printf '%s\n' '{"event":"open"}' '{"event":"keepalive"}' '{"event":"message","message":"0.0.1; rm -rf /"}' '{"event":"keepalive"}'
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil { //nolint:gosec // they must be executable
			t.Fatal(err)
		}
	}
	run := func(feed string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "watch.sh"), args...) //nolint:gosec // a test folder
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "WATCH_ONCE=1", "UPDATE_FEED="+feed)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run("https://feed.example/topic", "/srv/ck")
	if err != nil || strings.Count(out, "update /srv/ck\n") != 2 || !strings.Contains(out, "https://feed.example/topic/json") {
		t.Errorf("once on connecting and once per message: %v, %q", err, out)
	}
	if _, err := run("", "/srv/ck"); err == nil {
		t.Error("runs without a feed")
	}
}
