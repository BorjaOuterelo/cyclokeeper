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
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "WATCH_ONCE=1", "WATCH_WAIT=0", "MAIL_TO=", "UPDATE_FEED="+feed)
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

func TestWatchEmails(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := os.ReadFile("watch.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, event, update string
		runs                int
		mail                []string // in the email, or none is sent
	}{
		{"updated", "message", "echo updated to 0.5.0", 1, []string{"Subject: Cyclokeeper updated\n", "updated to 0.5.0"}},
		{"updated on connecting", "open", "echo updated to 0.5.0", 1, []string{"Subject: Cyclokeeper updated\n"}},
		{"a version that does not work", "message", "echo migration 5 >&2; echo 0.4.0 is running again >&2; exit 2", 1, []string{"Subject: Cyclokeeper update failed\n", "migration 5\n0.4.0 is running again"}},
		{"an error that stays", "message", "echo could not download >&2; exit 1", 4, []string{"update failed", "could not download"}},
		{"an error that passes", "message", `[ "$(wc -l < "$FAKE/runs")" -ge 3 ] || exit 1; echo updated`, 3, []string{"Cyclokeeper updated"}},
		{"nothing to install", "message", "exit 0", 1, []string{"nothing to install", "Installed: 0.4.0\n"}},
		{"a version that failed before", "message", `echo 0.5.0 > "$1/.update-failed"`, 1, []string{"Installed: 0.4.0\n", "Version 0.5.0 did not work before"}},
		{"nothing to install on connecting", "open", "exit 0", 1, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, text := range map[string]string{
				"compose.yaml": "services:\n  cyclokeeper:\n    image: ghcr.io/borjaouterelo/cyclokeeper:0.4.0 # x\n",
				"watch.sh":     string(script),
				"update.sh":    "#!/bin/bash\necho run >> \"$FAKE/runs\"\n" + c.update + "\n",
				"curl": `#!/bin/bash
case "${@: -1}" in
*/json) echo '{"event":"` + c.event + `"}'; exit ;;
esac
echo "$*" >> "$FAKE/args"
while [ $# -gt 0 ]; do
	case $1 in
	-T) cat "$2" >> "$FAKE/mail" ;;
	-K) cat "$2" >> "$FAKE/login" ;;
	esac
	shift
done
`,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil { //nolint:gosec // they must be executable
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "watch.sh"), dir) //nolint:gosec // a test folder
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "FAKE="+dir, "WATCH_ONCE=1", "WATCH_WAIT=0", "UPDATE_FEED=https://feed.example/a",
				"MAIL_TO=rider@example.com", "MAIL_USER=nas@example.com", "MAIL_PASSWORD=not-a-real-one")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v, %s", err, out)
			}
			read := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
				return string(b)
			}
			if got := strings.Count(read("runs"), "\n"); got != c.runs {
				t.Errorf("%d runs", got)
			}
			mail, args := read("mail"), read("args")
			if want := min(len(c.mail), 1); strings.Count(mail, "Subject:") != want {
				t.Errorf("want %d emails, got %q", want, mail)
			}
			for _, part := range c.mail {
				if !strings.Contains(mail, part) {
					t.Errorf("no %q in %q", part, mail)
				}
			}
			if strings.Contains(args, "not-a-real-one") || (c.mail != nil && read("login") != "user = \"nas@example.com:not-a-real-one\"\n") {
				t.Errorf("args %q, login %q", args, read("login"))
			}
		})
	}
}
