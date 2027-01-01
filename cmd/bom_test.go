package cmd //nolint:testpackage // tests the unexported inRegion

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"

	"github.com/SixtyAI/cli-o-mat/config"
)

// Without a region on the config, EC2 clients fail with MissingRegion unless
// AWS_REGION happens to be set.
func TestInRegionPinsTheRegion(t *testing.T) {
	t.Parallel()

	details := inRegion(&config.SessionDetails{Config: &aws.Config{}}, "us-west-2")

	if got := aws.StringValue(details.Config.Region); got != "us-west-2" {
		t.Errorf("got region %q", got)
	}
}
