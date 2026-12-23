package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A stand-in for docker. The new version changes the database when it starts,
// and is only healthy if the file "good" exists.
const fakeDocker = `#!/bin/bash
echo "$*" >> "$FAKE/calls"
version=$(sed -nE 's|.*cyclokeeper:([0-9.]+).*|\1|p' compose.yaml)
case "$*" in
pull*) [ ! -e "$FAKE/no-image" ] ;;
"compose up"*) if [ "$version" = 0.10.0 ]; then echo new > data/cyclokeeper.db; echo wal > data/cyclokeeper.db-wal; fi ;;
"compose exec"*) [ "$version" != 0.10.0 ] || [ -e "$FAKE/good" ] ;;
esac
`

const fakeCurl = `#!/bin/bash
[ ! -e "$FAKE/offline" ] || exit 6
echo '{"url": "x", "tag_name": "'"$(cat "$FAKE/latest")"'", "name": "x"}'
`

func TestUpdate(t *testing.T) {
	for _, tool := range []string{"bash", "flock"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	for _, c := range []struct {
		name, installed, latest string
		files                   []string // switches for the stand-ins
		args                    []string
		fails, stopped          bool
		version, data, output   string
	}{
		{name: "updates", installed: "0.9.0", latest: "v0.10.0", files: []string{"good"}, stopped: true, version: "0.10.0", data: "new", output: "updated from 0.9.0 to 0.10.0"},
		{name: "goes back if the new version fails", installed: "0.9.0", latest: "v0.10.0", fails: true, stopped: true, version: "0.9.0", data: "old", output: "0.9.0 is running again"},
		{name: "says nothing when up to date", installed: "0.10.0", latest: "v0.10.0", version: "0.10.0", data: "old"},
		{name: "never goes to an older version", installed: "0.11.0", latest: "v0.10.0", version: "0.11.0", data: "old"},
		{name: "keeps running if the image is missing", installed: "0.9.0", latest: "v0.10.0", files: []string{"no-image"}, fails: true, version: "0.9.0", data: "old", output: "could not download"},
		{name: "keeps running if GitHub is down", installed: "0.9.0", latest: "v0.10.0", files: []string{"offline"}, fails: true, version: "0.9.0", data: "old", output: "could not ask GitHub"},
		{name: "refuses an odd version", installed: "0.9.0", latest: "v1.0.0;id", fails: true, version: "0.9.0", data: "old", output: "unexpected latest release"},
		{name: "only checks", installed: "0.9.0", latest: "v0.10.0", args: []string{"--check"}, version: "0.9.0", data: "old", output: "0.10.0 is available"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fake, dir := t.TempDir(), t.TempDir()
			write := func(path, text string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o700); err != nil { //nolint:gosec // the stand-ins must be executable
					t.Fatal(err)
				}
			}
			read := func(path string) string {
				b, _ := os.ReadFile(path) //nolint:gosec // a test folder
				return strings.TrimSpace(string(b))
			}
			write(filepath.Join(fake, "docker"), fakeDocker)
			write(filepath.Join(fake, "curl"), fakeCurl)
			write(filepath.Join(fake, "latest"), c.latest)
			for _, f := range c.files {
				write(filepath.Join(fake, f), "")
			}
			compose := func(version string) string {
				return "services:\n  cyclokeeper:\n    image: ghcr.io/borjaouterelo/cyclokeeper:" + version + " # x-release-please-version\n"
			}
			write(filepath.Join(dir, "compose.yaml"), compose(c.installed))
			write(filepath.Join(dir, "data/cyclokeeper.db"), "old")

			run := func() (string, error) {
				cmd := exec.CommandContext(t.Context(), "./update.sh", append(c.args, dir)...) //nolint:gosec // fixed arguments
				cmd.Env = append(os.Environ(), "PATH="+fake+":"+os.Getenv("PATH"), "FAKE="+fake, "UPDATE_TRIES=1")
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			out, err := run()
			// Status 2 tells watch.sh that trying again is no use.
			if exit := new(exec.ExitError); c.fails && errors.As(err, &exit) && (exit.ExitCode() == 2) != c.stopped {
				t.Errorf("exit status %d", exit.ExitCode())
			}
			if (err != nil) != c.fails || !strings.Contains(out, c.output) || (c.output == "" && out != "") {
				t.Errorf("error %v, output %q", err, out)
			}
			if got := read(filepath.Join(dir, "compose.yaml")); got != strings.TrimSpace(compose(c.version)) {
				t.Errorf("compose.yaml = %q", got)
			}
			if got := read(filepath.Join(dir, "data/cyclokeeper.db")); got != c.data {
				t.Errorf("database = %q, want %q", got, c.data)
			}
			if got := strings.Contains(read(filepath.Join(fake, "calls")), "compose stop"); got != c.stopped {
				t.Errorf("stopped = %v", got)
			}
			if !c.stopped {
				return
			}
			if got := read(filepath.Join(dir, "data/before-0.10.0/cyclokeeper.db")); got != "old" {
				t.Errorf("copy = %q", got)
			}
			if c.fails {
				if _, err := os.Stat(filepath.Join(dir, "data/cyclokeeper.db-wal")); err == nil {
					t.Error("a leftover of the new version stayed beside the old database")
				}
			}
			// The next day there is nothing to do, also after a failure.
			if out, err := run(); err != nil || out != "" {
				t.Errorf("second run: %v, %q", err, out)
			}
		})
	}
}
