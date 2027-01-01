package awsutil_test

import (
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
