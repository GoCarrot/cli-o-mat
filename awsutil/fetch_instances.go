package awsutil

import (
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
)

// FetchInstances returns every instance matching filters, following pagination.
func FetchInstances(ec2Client ec2iface.EC2API, filters []*ec2.Filter) ([]*ec2.Instance, error) {
	nextToken := aws.String("")
	hosts := []*ec2.Instance{}

	for {
		hostResp, err := ec2Client.DescribeInstances(&ec2.DescribeInstancesInput{
			Filters:   filters,
			NextToken: nextToken,
		})
		if err != nil {
			return nil, err //nolint:wrapcheck
		}

		for _, res := range hostResp.Reservations {
			hosts = append(hosts, res.Instances...)
		}

		if hostResp.NextToken == nil {
			return hosts, nil
		}

		nextToken = hostResp.NextToken
	}
}
