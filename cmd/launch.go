package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/cockroachdb/errors"
	"github.com/spf13/cobra"

	"github.com/SixtyAI/cli-o-mat/awsutil"
	"github.com/SixtyAI/cli-o-mat/util"
)

const (
	LaunchWaitTimeout = 30
)

// resolveLaunchTemplate returns the single launch template whose name has the
// given prefix. It prints the available templates and exits if zero or more than
// one match, so callers can rely on getting exactly one template back.
func resolveLaunchTemplate(ec2Client *ec2.EC2, namePrefix string) *ec2.LaunchTemplate {
	templates, err := awsutil.FetchLaunchTemplates(ec2Client, nil)
	if err != nil {
		util.Fatal(1, err)
	}

	candidates := make([]*ec2.LaunchTemplate, 0)
	for _, template := range templates {
		if strings.HasPrefix(aws.StringValue(template.LaunchTemplateName), namePrefix) {
			candidates = append(candidates, template)
		}
	}

	switch {
	case len(candidates) == 0:
		fmt.Printf("Found the following launch templates, none of which match specified prefix:\n")
		for _, template := range templates {
			fmt.Printf("\t%s\n", aws.StringValue(template.LaunchTemplateName))
		}
		util.Fatalf(1, "No matching launch templates found.\n")
	case len(candidates) > 1:
		fmt.Printf("Found the following launch templates matching specified prefix:\n")
		for _, candidate := range candidates {
			fmt.Printf("\t%s\n", aws.StringValue(candidate.LaunchTemplateName))
		}
		util.Fatalf(1, "Multiple launch templates found.\n")
	}

	return candidates[0]
}

// templateVersion picks the launch template version when --version isn't given. A --run launch does real work, so it
// uses the deployed ($Default) version; a plain launch takes $Latest.
func templateVersion(requested string, isRun bool) string {
	switch {
	case requested != "":
		return requested
	case isRun:
		return "$Default"
	default:
		return "$Latest"
	}
}

// nolint: gochecknoglobals,gomnd
var launchCmd = &cobra.Command{
	Use:   "launch account template-name [keypair-name [subnet-id]]",
	Short: "Launch an EC2 instance from a launch template.",
	Long: `Launch an EC2 instance from a launch template.

If you don't specify a subnet-id, the default subnet from the launch template
will be used.

With --run, the instance runs the command with bash as root, logs its exit
status, and powers off (which terminates it). keypair-name is optional then, and
the template's key is used. It launches the template's $Default (deployed)
version unless --version says otherwise. The command doesn't get the service's
config by itself; start a unit that has it, e.g.
--run 'systemctl start teak-rake@db:version'.`,
	Args: func(cmd *cobra.Command, args []string) error {
		minArgs := 3 // nolint: mnd
		if cmd.Flags().Changed("run") {
			minArgs = 2 // nolint: mnd
		}

		if len(args) < minArgs || len(args) > 4 { // nolint: mnd
			return errors.Newf("accepts between %d and 4 arg(s), received %d", minArgs, len(args))
		}

		return nil
	},
	Run: func(cmd *cobra.Command, args []string) {
		accountName := args[0]
		namePrefix := args[1]

		var keypair *string
		if len(args) >= 3 { // nolint: mnd
			keypair = aws.String(args[2])
		}

		var subnetID *string
		if len(args) == 4 { // nolint: mnd
			subnetID = aws.String(args[3])
		}

		isRun := cmd.Flags().Changed("run")
		if isRun {
			if err := validateRunCommand(launchRun); err != nil {
				util.Fatal(1, err)
			}
		}

		omat := loadOmatConfig(accountName)

		details := awsutil.FindAndAssumeAdminRole(omat)

		ec2Client := ec2.New(details.Session, details.Config)

		version := templateVersion(launchVersion, isRun)

		var instanceType *string
		if launchType != "" {
			instanceType = aws.String(launchType)
		}

		name := aws.StringValue(resolveLaunchTemplate(ec2Client, namePrefix).LaunchTemplateName)
		fmt.Printf("Using launch template %s...\n", name)

		input := ec2.RunInstancesInput{
			LaunchTemplate: &ec2.LaunchTemplateSpecification{
				LaunchTemplateName: &name,
				Version:            aws.String(version),
			},
			InstanceType:                      instanceType,
			InstanceInitiatedShutdownBehavior: aws.String("terminate"),
			KeyName:                           keypair,

			MinCount: aws.Int64(1),
			MaxCount: aws.Int64(1),
			SubnetId: subnetID,
		}
		if isRun {
			userData, err := runUserData(ec2Client, name, version, launchRun)
			if err != nil {
				util.Fatal(1, err)
			}

			input.UserData = userData
		}

		if volumeSize > 0 {
			input.BlockDeviceMappings = []*ec2.BlockDeviceMapping{
				{
					DeviceName: aws.String("/dev/xvda"),
					Ebs: &ec2.EbsBlockDevice{
						VolumeSize: aws.Int64(volumeSize),
					},
				},
			}
		}

		resp, err := ec2Client.RunInstances(&input)
		if err != nil {
			util.Fatal(1, err)
		}

		if len(resp.Instances) != 1 {
			util.Fatalf(1, "Unable to launch EC2 instance.\n")
		}

		fmt.Printf("Launching instance %s...\n", aws.StringValue(resp.Instances[0].InstanceId))

		if isRun {
			// Nothing to connect to, and the instance may be in a private subnet, so don't wait for a public IP.
			fmt.Printf("Running %q; it powers off when done. Output and exit status go to the journal, which ships to CloudWatch.\n", launchRun)

			return
		}

		fmt.Printf("Waiting for instance to have a public IP...\n")

		counter := 0
		instanceIDs := []*string{resp.Instances[0].InstanceId}
		publicIP := ""

		for {
			<-time.After(1 * time.Second)

			counter++
			if counter > LaunchWaitTimeout {
				break
			}

			resp, err := ec2Client.DescribeInstances(&ec2.DescribeInstancesInput{
				InstanceIds: instanceIDs,
			})
			if err != nil {
				util.Fatal(1, err)
			}

			if aws.StringValue(resp.Reservations[0].Instances[0].PublicIpAddress) != "" {
				publicIP = aws.StringValue(resp.Reservations[0].Instances[0].PublicIpAddress)

				break
			}
		}

		if publicIP != "" {
			fmt.Printf("Public IP: %s\n", publicIP)
		} else {
			fmt.Printf("Couldn't determine public IP.\n")
		}
	},
}

// nolint: gochecknoglobals
var (
	launchVersion string
	launchType    string
	launchRun     string
	volumeSize    int64
)

// nolint: gochecknoinits
func init() {
	rootCmd.AddCommand(launchCmd)
	launchCmd.Flags().StringVarP(&launchVersion, "version", "", "", "Version of launch template to use (default: $Latest, or $Default with --run)")
	launchCmd.Flags().StringVarP(&launchType, "type", "", "", "Instance type to launch (default from launch template)")
	launchCmd.Flags().StringVarP(&launchRun, "run", "", "", "Run this command on the instance with bash, then power off")
	launchCmd.Flags().Int64VarP(&volumeSize, "size", "", 0, "Size of EBS volume in GB (omit for default)")
}
