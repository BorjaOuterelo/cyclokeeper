package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailPassword(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, err := os.ReadFile("mail-password.sh")
	if err != nil {
		t.Fatal(err)
	}
	const before = "UPDATE_FEED=https://feed.example/a\nMAIL_PASSWORD=old\nMAIL_TO=rider@example.com\n"
	const other = before + "MAIL_SERVER=smtps://mail.example.com\n"
	for _, c := range []struct{ name, env, typed, saved string }{
		{"gmail", before, "abcd efgh ijkl mnop", "MAIL_PASSWORD='abcdefghijklmnop'\n"},
		{"not an app password", before, "hunter2", ""},
		{"another provider", other, "a $b 1", "MAIL_PASSWORD='a $b 1'\n"},
		{"a quote", other, "a'b", ""},
		{"empty", other, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range map[string]string{
				"mail-password.sh": string(script), "updates.env": c.env,
				"docker": "#!/bin/bash\n", "curl": "#!/bin/bash\necho \"asked ${@: -1}\"\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil { //nolint:gosec // they must be executable
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "mail-password.sh")) //nolint:gosec // a test folder
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "MAIL_WAIT=0")
			cmd.Stdin = strings.NewReader(c.typed + "\n")
			out, err := cmd.CombinedOutput()
			b, _ := os.ReadFile(filepath.Join(dir, "updates.env")) //nolint:gosec // a test folder
			want := c.env
			if c.saved != "" {
				want = strings.Replace(c.env, "MAIL_PASSWORD=old\n", "", 1) + c.saved
			}
			if (err == nil) != (c.saved != "") || string(b) != want {
				t.Errorf("error %v, updates.env %q, output %s", err, b, out)
			}
			if c.saved == "" {
				return
			}
			if !strings.Contains(string(out), "asked https://feed.example/a") || strings.Contains(string(out), "efgh") {
				t.Errorf("output %s", out)
			}
			if info, err := os.Stat(filepath.Join(dir, "updates.env")); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("updates.env: %v, %v", info.Mode(), err)
			}
		})
	}
}
