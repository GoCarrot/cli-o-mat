package util_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/SixtyAI/cli-o-mat/util"
)

// Fatal exits the process, so each case runs in a child copy of this test
// binary. The child picks its mode from the environment and calls the
// function under test; the parent checks where the output landed.
const fatalChildEnv = "OMAT_UTIL_FATAL_CHILD"

func runFatalChild(t *testing.T, test, mode string) (stdout, stderr string, code int) {
	t.Helper()

	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$")
	cmd.Env = append(os.Environ(), fatalChildEnv+"="+mode)

	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut

	err := cmd.Run()

	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatal(err)
	}

	if exitErr != nil {
		code = exitErr.ExitCode()
	}

	return out.String(), errOut.String(), code
}

func TestFatalWritesToStderrNotStdout(t *testing.T) {
	if os.Getenv(fatalChildEnv) == "Fatal" {
		util.Fatal(11, errors.New("boom"))
	}

	stdout, stderr, code := runFatalChild(t, "TestFatalWritesToStderrNotStdout", "Fatal")

	if code != 11 {
		t.Errorf("exit code: got %d, want 11", code)
	}

	if stdout != "" {
		t.Errorf("stdout: got %q, want empty", stdout)
	}

	if stderr != "boom\n" {
		t.Errorf("stderr: got %q, want %q", stderr, "boom\n")
	}
}

func TestFatalfWritesToStderrNotStdout(t *testing.T) {
	if os.Getenv(fatalChildEnv) == "Fatalf" {
		util.Fatalf(12, "boom %s\n", "f")
	}

	stdout, stderr, code := runFatalChild(t, "TestFatalfWritesToStderrNotStdout", "Fatalf")

	if code != 12 {
		t.Errorf("exit code: got %d, want 12", code)
	}

	if stdout != "" {
		t.Errorf("stdout: got %q, want empty", stdout)
	}

	if stderr != "boom f\n" {
		t.Errorf("stderr: got %q, want %q", stderr, "boom f\n")
	}
}
