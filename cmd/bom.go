package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/aws/aws-sdk-go/service/ssm"
	"github.com/aws/aws-sdk-go/service/sts"
	"github.com/spf13/cobra"

	"github.com/SixtyAI/cli-o-mat/awsutil"
	"github.com/SixtyAI/cli-o-mat/config"
	"github.com/SixtyAI/cli-o-mat/util"
)

const (
	bomRoleEnv       = "OMAT_BOM_ROLE"
	bomReaderRoleEnv = "OMAT_BOM_READER_ROLE"
)

// bomSessions returns the session that lists instances and the one that reads
// image tags and BOMs.
//
// With --role (or OMAT_BOM_ROLE) or --teakie set, no admin role is looked up,
// so it works for an identity that can't read the account registry as itself.
// --role names the instance role outright and --teakie derives it from the
// caller's account. --bom-role names the reader role outright, and --teakie
// derives it from the registry. The reader role is assumed through the first.
// Otherwise each account's admin role is found through SSM, with the caller's
// own access.
func bomSessions() (*config.SessionDetails, *config.SessionDetails) {
	if bomRole == "" && !bomTeakie {
		omat := loadOmatConfig(bomAccount)
		cicd := loadOmatConfig(bomBuildAccount)

		return inRegion(awsutil.FindAndAssumeAdminRole(omat), omat.Region),
			inRegion(awsutil.FindAndAssumeAdminRole(cicd), cicd.Region)
	}

	if bomReaderRole == "" && !bomTeakie {
		util.Fatalf(1, "--role needs --bom-role (or %s) too, or use --teakie.\n", bomReaderRoleEnv)
	}

	omat := config.NewOmat(bomAccount)
	omat.LoadLocalConfig()

	if region != "" {
		omat.Region = region
		omat.InitCredentials()
	}

	roleARN := bomRole
	if roleARN == "" {
		roleARN = awsutil.TeakieRoleARN(callerAccount(omat), awsutil.TeakieBomReaderRole)
	}

	instances := inRegion(omat.Credentials.ForARN(roleARN), omat.Region)

	readerARN := bomReaderRole
	if readerARN == "" {
		readerARN = awsutil.TeakieRoleARN(registryAccountID(instances, bomBuildAccount), awsutil.BomReaderRole)
	}

	return instances, inRegion(omat.Credentials.ForARNVia(instances, readerARN), omat.Region)
}

// callerAccount is the account of the ambient credentials.
func callerAccount(omat *config.Omat) string {
	resp, err := sts.New(omat.Credentials.RootSession, omat.Credentials.RootAWSConfig).
		GetCallerIdentity(&sts.GetCallerIdentityInput{})
	if err != nil {
		util.Fatalf(1, "Couldn't tell which account the credentials are in: %s\n", err.Error())
	}

	return aws.StringValue(resp.Account)
}

// registryAccountID reads an account's id from the omat account registry,
// using details' credentials.
func registryAccountID(details *config.SessionDetails, account string) string {
	name := "/omat/account_registry/" + account

	resp, err := ssm.New(details.Session, details.Config).GetParameter(&ssm.GetParameterInput{Name: aws.String(name)})
	if err != nil {
		util.Fatalf(1, "Couldn't read %s: %s\n", name, err.Error())
	}

	id, err := awsutil.AccountIDFromRegistry(aws.StringValue(resp.Parameter.Value))
	if err != nil {
		util.Fatalf(1, "%s: %s\n", name, err.Error())
	}

	return id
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

By default it uses your own access: the admin role of --account, and of
--bom-account for the images. For an identity without that (an agent), give
--role and --bom-role, or set ` + bomRoleEnv + ` and ` + bomReaderRoleEnv + `.
--teakie does the same for the teakie user: it derives both role ARNs, from the
caller's account and the account registry.`,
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
	bomRole         string
	bomReaderRole   string
	bomTeakie       bool
	bomOut          string
)

// nolint: gochecknoinits
func init() {
	rootCmd.AddCommand(bomCmd)

	flags := bomCmd.Flags()
	flags.StringVar(&bomAccount, "account", "workload-prod", "Account the service runs in")
	flags.StringVar(&bomBuildAccount, "bom-account", "production-ci-cd", "Account that owns the images and BOM bucket")
	flags.StringVar(&bomRole, "role", os.Getenv(bomRoleEnv),
		"Role ARN to list instances with, instead of --account's admin role")
	flags.StringVar(&bomReaderRole, "bom-role", os.Getenv(bomReaderRoleEnv),
		"Role ARN to read images and BOMs with, assumed through --role")
	flags.BoolVar(&bomTeakie, "teakie", false,
		"Use the teakie user's roles, deriving the ARNs --role and --bom-role would name")
	flags.StringVar(&bomOut, "out", "", "Also save each image's lockfiles and audit ignores under this directory")
}
