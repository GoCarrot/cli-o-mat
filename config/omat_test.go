package config_test

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ssm"
	"github.com/aws/aws-sdk-go/service/ssm/ssmiface"

	"github.com/SixtyAI/cli-o-mat/config"
)

type fakeSSM struct {
	ssmiface.SSMAPI

	name  string
	value string
}

func (f *fakeSSM) GetParameter(in *ssm.GetParameterInput) (*ssm.GetParameterOutput, error) {
	f.name = aws.StringValue(in.Name)

	return &ssm.GetParameterOutput{Parameter: &ssm.Parameter{Value: aws.String(f.value)}}, nil
}

func TestFetchAccountInfoFromReadsIDAndPrefix(t *testing.T) {
	t.Parallel()

	// The shape of a real entry (/omat/account_registry/production-ci-cd).
	client := &fakeSSM{value: `{"account_id":"123456789012","canonical_slug":"production-ci-cd",` +
		`"environment":"production","prefix":"/teak/production/ci-cd"}`}
	omat := config.NewOmat("production-ci-cd")

	omat.FetchAccountInfoFrom(client)

	if client.name != "/omat/account_registry/production-ci-cd" {
		t.Errorf("read %q", client.name)
	}

	if omat.AccountID != "123456789012" || omat.ParamPrefix != "/teak/production/ci-cd" {
		t.Errorf("got id %q prefix %q", omat.AccountID, omat.ParamPrefix)
	}
}
