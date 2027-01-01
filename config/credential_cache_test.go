package config_test

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"

	"github.com/SixtyAI/cli-o-mat/config"
)

// Commands other than bom rely on AWS_REGION, so ForARN must not pin a region.
func TestForARNLeavesRegionToTheEnvironment(t *testing.T) {
	t.Parallel()

	omat := config.NewOmat("acct")
	omat.InitCredentials()

	if region := omat.Credentials.ForARN("arn:aws:iam::1:role/x").Config.Region; region != nil {
		t.Errorf("want no region, got %q", aws.StringValue(region))
	}
}
