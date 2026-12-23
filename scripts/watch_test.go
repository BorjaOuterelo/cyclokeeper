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
		"update.sh": "#!/bin/bash\necho \"update $1\"\nexit 2\n", // a failed update must not end the watch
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
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "WATCH_ONCE=1", "WATCH_WAIT=0", "UPDATE_ALERTS=", "UPDATE_FEED="+feed)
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

func TestWatchAlerts(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := os.ReadFile("watch.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, update  string
		runs, alerted int
	}{
		{"a version that does not work", "echo private log line; echo 0.5.0 is running again >&2; exit 2", 1, 1},
		{"an error that stays", "echo could not download >&2; exit 1", 4, 1},
		{"an error that passes", `[ "$(wc -l < "$FAKE/runs")" -ge 3 ] || exit 1`, 3, 0},
		{"nothing to do", "exit 0", 1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, text := range map[string]string{
				"watch.sh":  string(script),
				"update.sh": "#!/bin/bash\necho run >> \"$FAKE/runs\"\n" + c.update + "\n",
				"curl": `#!/bin/bash
case "${@: -1}" in
*/json) echo '{"event":"open"}' ;;
*) echo "$*" >> "$FAKE/alerts" ;;
esac
`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil { //nolint:gosec // they must be executable
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "watch.sh"), "/srv/ck") //nolint:gosec // a test folder
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "FAKE="+dir, "WATCH_ONCE=1", "WATCH_WAIT=0",
				"UPDATE_FEED=https://feed.example/a", "UPDATE_ALERTS=https://feed.example/b")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v, %s", err, out)
			}
			lines := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
				return string(b)
			}
			alerts := lines("alerts")
			if strings.Count(lines("runs"), "\n") != c.runs || strings.Count(alerts, "https://feed.example/b\n") != c.alerted {
				t.Errorf("runs %q, alerts %q", lines("runs"), alerts)
			}
			if strings.Contains(alerts, "private") {
				t.Errorf("the alert has more than the last line: %q", alerts)
			}
		})
	}
}
