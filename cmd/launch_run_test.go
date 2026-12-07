package cmd

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const jinjaUserData = "## template: jinja\n#cloud-config\nhostname: \"rake-{{ v1.availability_zone }}\"\n"

type mimePart struct {
	contentType string
	body        string
}

func parseMultipart(t *testing.T, data []byte) []mimePart {
	t.Helper()

	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not a MIME message: %v", err)
	}

	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/mixed" {
		t.Fatalf("want multipart/mixed, got %q (%v)", mediaType, err)
	}

	reader := multipart.NewReader(msg.Body, params["boundary"])
	parts := []mimePart{}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return parts
		}

		if err != nil {
			t.Fatal(err)
		}

		body, _ := io.ReadAll(part)
		contentType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		parts = append(parts, mimePart{contentType, string(body)})
	}
}

func TestBuildRunUserDataKeepsTemplatePartIntact(t *testing.T) {
	data, err := buildRunUserData([]byte(jinjaUserData), "true")
	if err != nil {
		t.Fatal(err)
	}

	parts := parseMultipart(t, data)
	if len(parts) != 2 {
		t.Fatalf("want 2 parts, got %d", len(parts))
	}

	// Jinja only renders under multipart when the part is typed text/jinja2.
	if parts[0].contentType != "text/jinja2" || parts[0].body != jinjaUserData {
		t.Errorf("template part changed: %q %q", parts[0].contentType, parts[0].body)
	}

	if parts[1].contentType != "text/x-shellscript" || !strings.HasPrefix(parts[1].body, "#!/bin/bash\n") {
		t.Errorf("want a shell script part, got %q", parts[1].contentType)
	}
}

func TestValidateRunCommand(t *testing.T) {
	for _, bad := range []string{"", "  ", "\n"} {
		if validateRunCommand(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}

	if _, err := buildRunUserData(nil, ""); err == nil {
		t.Error("buildRunUserData should reject an empty command")
	}
}

// The script runs on the instance, so run it here against stub systemd tools and check that bash gets the command
// exactly as given.
func TestRunScriptPassesCommandVerbatim(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "calls")

	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body), 0o755); err != nil { //nolint: gosec
			t.Fatal(err)
		}
	}
	// systemd-run: record and drop its flags, run the command in the foreground.
	stub("systemd-run", `while [[ $1 == --* ]]; do echo "flag:$1" >> `+out+`; shift; done; "$@"`)
	stub("systemctl", `echo "systemctl:$*" >> `+out)
	stub("logger", `echo "logger:$*" >> `+out)
	stub("sleep", `:`)

	command := `x='a  b'; printf 'ran:%s|%s|%s\n' "$x" '${HOME}' "it's" >> ` + out + "\nexit 7"

	data, err := buildRunUserData(nil, command)
	if err != nil {
		t.Fatal(err)
	}

	script := parseMultipart(t, data)[0].body

	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}

	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v\n%s", err, combined)
	}

	calls, _ := os.ReadFile(out)
	for _, want := range []string{
		"flag:--expand-environment=no\n", // or systemd rewrites ${VAR} before bash sees it
		"ran:a  b|${HOME}|it's\n",
		"logger:-t omat-run command finished: " + command + " (exit 7)\n",
		"systemctl:poweroff\n", // and it powers off even when the command failed
	} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("missing %q in:\n%s", want, calls)
		}
	}
}

func TestTemplateVersion(t *testing.T) {
	for _, c := range []struct {
		requested string
		isRun     bool
		want      string
	}{
		{"", true, "$Default"},
		{"", false, "$Latest"},
		{"7", true, "7"},
	} {
		if got := templateVersion(c.requested, c.isRun); got != c.want {
			t.Errorf("templateVersion(%q, %v) = %q, want %q", c.requested, c.isRun, got, c.want)
		}
	}
}

func TestLaunchArgs(t *testing.T) {
	check := func(run bool, args []string) error {
		if run {
			flag := launchCmd.Flags().Lookup("run")
			_ = flag.Value.Set("true")
			flag.Changed = true

			defer func() {
				_ = flag.Value.Set("")
				flag.Changed = false
			}()
		}

		return launchCmd.Args(launchCmd, args)
	}

	if check(false, []string{"acct", "tmpl"}) == nil {
		t.Error("without --run, keypair stays required")
	}

	if err := check(false, []string{"acct", "tmpl", "key"}); err != nil {
		t.Error(err)
	}

	if err := check(true, []string{"acct", "tmpl"}); err != nil {
		t.Errorf("--run makes keypair optional: %v", err)
	}
}
