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

func TestBuildTaskUserDataKeepsTemplatePartIntact(t *testing.T) {
	data, err := buildTaskUserData([]byte(jinjaUserData), "clickhouse:user_profile_data:resync")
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

func TestBuildTaskUserDataWithoutTemplateUserData(t *testing.T) {
	data, err := buildTaskUserData(nil, "db:version")
	if err != nil {
		t.Fatal(err)
	}

	if parts := parseMultipart(t, data); len(parts) != 1 || parts[0].contentType != "text/x-shellscript" {
		t.Errorf("want only the script part, got %v", parts)
	}
}

func TestPartContentType(t *testing.T) {
	for in, want := range map[string]string{
		"## template: jinja\n#cloud-config\n": "text/jinja2",
		"#cloud-config\n":                     "text/cloud-config",
		"#!/bin/sh\n":                         "text/x-shellscript",
		"whatever":                            "text/plain",
	} {
		if got := partContentType([]byte(in)); got != want {
			t.Errorf("%q: want %s, got %s", in, want, got)
		}
	}
}

func TestValidateTask(t *testing.T) {
	for _, bad := range []string{"", "  ", "a\nb", "a\rb", "a\x00b"} {
		if validateTask(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}

	if err := validateTask("task[a,b] FOO=1"); err != nil {
		t.Errorf("rake args with brackets are fine: %v", err)
	}

	if _, err := buildTaskUserData(nil, ""); err == nil {
		t.Error("buildTaskUserData should reject an empty task")
	}
}

// The script runs on the instance, so run it here against stub systemd tools and check that the task reaches
// systemd-escape as exactly one word, whatever shell metacharacters it holds.
func TestTaskScriptPassesTaskVerbatim(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "calls")
	pwn := filepath.Join(dir, "pwned")

	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body), 0o755); err != nil { //nolint: gosec
			t.Fatal(err)
		}
	}
	// systemd-run: drop its flags, run the command in the foreground.
	stub("systemd-run", `while [[ $1 == --* ]]; do shift; done; "$@"`)
	stub("systemd-escape", `echo "escape:$#:$3" >> `+out+`; echo "teak-rake@escaped.service"`)
	stub("systemctl", `echo "systemctl:$*" >> `+out+`; [[ $1 == start ]] && exit 3; exit 0`)
	stub("logger", `echo "logger:$*" >> `+out)
	stub("sleep", `:`)

	task := `x[a,b] FOO='y z' "q" $(touch ` + pwn + `) ; touch ` + pwn + ` #`

	data, err := buildTaskUserData(nil, task)
	if err != nil {
		t.Fatal(err)
	}

	script := parseMultipart(t, data)[0].body

	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}

	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("script failed: %v\n%s", err, combined)
	}

	if _, err := os.Stat(pwn); err == nil {
		t.Fatal("task text was executed by the shell")
	}

	calls, _ := os.ReadFile(out)
	for _, want := range []string{
		"escape:3:" + task + "\n", // systemd-escape --template=... -- <task>: one word, verbatim
		"systemctl:start teak-rake@escaped.service\n",
		"logger:-t omat-rake task finished: " + task + " (exit 3)\n", // exit status of the unit is logged
		"systemctl:poweroff\n",                                       // and it powers off even when the task failed
	} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("missing %q in:\n%s", want, calls)
		}
	}
}

func TestLaunchArgs(t *testing.T) {
	check := func(task bool, args []string) error {
		if task {
			flag := launchCmd.Flags().Lookup("task")
			_ = flag.Value.Set("db:version")
			flag.Changed = true

			defer func() {
				_ = flag.Value.Set("")
				flag.Changed = false
			}()
		}

		return launchCmd.Args(launchCmd, args)
	}

	if check(false, []string{"acct", "tmpl"}) == nil {
		t.Error("without --task, keypair stays required")
	}

	if err := check(false, []string{"acct", "tmpl", "key"}); err != nil {
		t.Error(err)
	}

	if err := check(true, []string{"acct", "tmpl"}); err != nil {
		t.Errorf("--task makes keypair optional: %v", err)
	}
}
