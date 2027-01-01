package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/spf13/cobra"

	"github.com/SixtyAI/cli-o-mat/awsutil"
	"github.com/SixtyAI/cli-o-mat/config"
	"github.com/SixtyAI/cli-o-mat/util"
)

// bomSessions returns the session that lists instances (in --account) and the
// one that reads image tags and BOMs (in --bom-account), each assuming its
// account's role <prefix>/roles/<name> with the caller's own credentials.
func bomSessions() (*config.SessionDetails, *config.SessionDetails) {
	omat := loadOmatConfig(bomAccount)
	cicd := loadOmatConfig(bomBuildAccount)

	buildRole := bomRoleName
	if buildRole == "" {
		buildRole = roleName
	}

	return inRegion(awsutil.FindAndAssumeRole(omat, roleName), omat.Region),
		inRegion(awsutil.FindAndAssumeRole(cicd, buildRole), cicd.Region)
}

// inRegion pins details to region, so the command doesn't depend on AWS_REGION
// being set. Other commands leave it to the environment.
func inRegion(details *config.SessionDetails, region string) *config.SessionDetails {
	details.Config.Region = aws.String(region)

	return details
}

// nolint: gochecknoglobals
var bomCmd = &cobra.Command{
	Use:   "bom service",
	Short: "Print the BOM of each image a service is running.",
	Long: `Finds the running instances with Service tag <service>, looks up the image
each runs, and prints that image's bill of materials: installed packages and
gems, plus the Ruby and Node versions.

Output is one JSON object on stdout, keyed by AMI ID, each with the instances
running it and its bom. An image with no BOM has an "error" instead, and the
command exits 1. Diagnostics go to stderr.

It assumes the role named by --role-name in --account (for the instances) and
the role named by --bom-role-name (default: --role-name) in --bom-account (for the images), each
looked up at <account prefix>/roles/<name> with your own access.`,
	Args: cobra.ExactArgs(1),
	Run: func(_ *cobra.Command, args []string) {
		instanceSession, bomSession := bomSessions()

		instances, err := awsutil.FetchInstances(ec2.New(instanceSession.Session, instanceSession.Config), []*ec2.Filter{
			{Name: aws.String("tag:" + config.ServiceTag), Values: []*string{aws.String(args[0])}},
			{Name: aws.String("instance-state-name"), Values: []*string{aws.String(ec2.InstanceStateNameRunning)}},
		})
		if err != nil {
			util.Fatal(1, err)
		}

		if len(instances) == 0 {
			fmt.Fprintf(os.Stderr, "No running instances with %s=%s.\n", config.ServiceTag, args[0])
			os.Exit(1)
		}

		ec2Client := ec2.New(bomSession.Session, bomSession.Config)
		s3Client := s3.New(bomSession.Session, bomSession.Config)
		out := map[string]awsutil.BomEntry{}
		failed := false

		for ami, ids := range awsutil.GroupByImage(instances) {
			entry := awsutil.FetchBom(ec2Client, s3Client, ami, bomOut)
			entry.Instances = ids
			out[ami] = entry

			if entry.Error != "" {
				fmt.Fprintf(os.Stderr, "%s: %s\n", ami, entry.Error)

				failed = true
			}
		}

		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")

		if err = encoder.Encode(out); err != nil {
			util.Fatal(1, err)
		}

		if failed {
			os.Exit(1)
		}
	},
}

// nolint: gochecknoglobals
var (
	bomAccount      string
	bomBuildAccount string
	bomRoleName     string
	bomOut          string
)

// nolint: gochecknoinits
func init() {
	rootCmd.AddCommand(bomCmd)

	flags := bomCmd.Flags()
	flags.StringVar(&bomAccount, "account", "workload-prod", "Account the service runs in")
	flags.StringVar(&bomBuildAccount, "bom-account", "production-ci-cd", "Account that owns the images and BOM bucket")
	flags.StringVar(&bomRoleName, "bom-role-name", "",
		"Role to assume in --bom-account (default: the value of --role-name)")
	flags.StringVar(&bomOut, "out", "", "Also save each image's lockfiles and audit ignores under this directory")
}
