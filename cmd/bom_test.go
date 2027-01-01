package cmd //nolint:testpackage // tests the unexported bomSessions

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"
)

const testRegion = "us-west-2"

// Without a region on the config, EC2 clients fail with MissingRegion unless
// AWS_REGION happens to be set.
func TestBomSessionsPinTheRegionOnBothRoles(t *testing.T) { //nolint:paralleltest // sets package flags
	oldRole, oldReader, oldRegion := bomRole, bomReaderRole, region

	t.Cleanup(func() { bomRole, bomReaderRole, region = oldRole, oldReader, oldRegion })

	bomRole, bomReaderRole, region = "arn:aws:iam::1:role/a", "arn:aws:iam::2:role/b", testRegion

	instances, images := bomSessions()

	if got := aws.StringValue(instances.Config.Region); got != testRegion {
		t.Errorf("instances: got region %q", got)
	}

	if got := aws.StringValue(images.Config.Region); got != testRegion {
		t.Errorf("images: got region %q", got)
	}
}
