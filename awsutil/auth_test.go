package awsutil_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ssm"
	"github.com/aws/aws-sdk-go/service/ssm/ssmiface"

	"github.com/SixtyAI/cli-o-mat/awsutil"
	"github.com/SixtyAI/cli-o-mat/config"
)

type fakeSSM struct {
	ssmiface.SSMAPI

	read string
}

func (f *fakeSSM) GetParameter(in *ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
	f.read = aws.StringValue(in.Name)

	return &ssm.GetParameterOutput{Parameter: &ssm.Parameter{Value: aws.String("arn:aws:iam::1:role/r")}}, nil
}

func TestRoleParamNameUsesThePrefixAndRoleName(t *testing.T) {
	t.Parallel()

	omat := config.NewOmat("acct")
	omat.ParamPrefix = "/org/env/acct"

	for name, want := range map[string]string{
		"admin": "/org/env/acct/roles/admin",
		"other": "/org/env/acct/roles/other",
	} {
		if got := awsutil.RoleParamName(omat, name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestRoleARNReadsTheNamedParameter(t *testing.T) {
	t.Parallel()

	client := &fakeSSM{}

	if got := awsutil.RoleARN(client, "/org/env/acct/roles/other"); got != "arn:aws:iam::1:role/r" {
		t.Errorf("got %q", got)
	}

	if client.read != "/org/env/acct/roles/other" {
		t.Errorf("read %q", client.read)
	}
}

type failingSSM struct {
	ssmiface.SSMAPI
}

func (f *failingSSM) GetParameter(*ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
	return nil, errors.New("AccessDeniedException: not authorized")
}

// RoleARN exits on a lookup error, so the case runs in a child copy of this
// test binary and the parent checks where the message landed.
const roleARNChildEnv = "OMAT_ROLEARN_CHILD"

func TestRoleARNLookupErrorPrintsOnceToStderr(t *testing.T) {
	if os.Getenv(roleARNChildEnv) == "1" {
		awsutil.RoleARN(&failingSSM{}, "/org/env/acct/roles/admin")
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRoleARNLookupErrorPrintsOnceToStderr$")
	cmd.Env = append(os.Environ(), roleARNChildEnv+"=1")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("want the child to exit nonzero, got %v", err)
	}

	if code := exitErr.ExitCode(); code != awsutil.ErrorLookingUpRoleParam {
		t.Errorf("exit code: got %d, want %d", code, awsutil.ErrorLookingUpRoleParam)
	}

	if stdout.String() != "" {
		t.Errorf("stdout: got %q, want empty", stdout.String())
	}

	if n := strings.Count(stderr.String(), "Error looking up role parameter"); n != 1 {
		t.Errorf("stderr: lookup message appeared %d times, want 1:\n%s", n, stderr.String())
	}
}
