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

// nolint: gochecknoglobals,gomnd
var launchCmd = &cobra.Command{
	Use:   "launch account template-name [keypair-name [subnet-id]]",
	Short: "Launch an EC2 instance from a launch template.",
	Long: `Launch an EC2 instance from a launch template.

If you don't specify a subnet-id, the default subnet from the launch template
will be used.

With --task, the instance runs one rake task through teak-rake@ under the
service's config, logs the exit status, and powers off (which terminates it).
keypair-name is optional then, and the template's key is used. A rake launch
template launched without --task boots and sits idle.`,
	Args: func(cmd *cobra.Command, args []string) error {
		minArgs := 3 // nolint: mnd
		if cmd.Flags().Changed("task") {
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

		isTask := cmd.Flags().Changed("task")
		if isTask {
			if err := validateTask(launchTask); err != nil {
				util.Fatal(1, err)
			}
		}

		omat := loadOmatConfig(accountName)

		details := awsutil.FindAndAssumeAdminRole(omat)

		ec2Client := ec2.New(details.Session, details.Config)

		if launchVersion == "" {
			launchVersion = "$Latest"
		}

		var instanceType *string
		if launchType != "" {
			instanceType = aws.String(launchType)
		}

		name := aws.StringValue(resolveLaunchTemplate(ec2Client, namePrefix).LaunchTemplateName)
		fmt.Printf("Using launch template %s...\n", name)

		input := ec2.RunInstancesInput{
			LaunchTemplate: &ec2.LaunchTemplateSpecification{
				LaunchTemplateName: &name,
				Version:            aws.String(launchVersion),
			},
			InstanceType:                      instanceType,
			InstanceInitiatedShutdownBehavior: aws.String("terminate"),
			KeyName:                           keypair,

			MinCount: aws.Int64(1),
			MaxCount: aws.Int64(1),
			SubnetId: subnetID,
		}
		if isTask {
			userData, err := taskUserData(ec2Client, name, launchVersion, launchTask)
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

		if isTask {
			// Rake templates usually live in private subnets, so there's no public IP to wait for.
			fmt.Printf("Running task %q; it powers off when done. Output and exit status go to the service's CloudWatch logs.\n", launchTask)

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
	launchTask    string
	volumeSize    int64
)

// nolint: gochecknoinits
func init() {
	rootCmd.AddCommand(launchCmd)
	launchCmd.Flags().StringVarP(&launchVersion, "version", "", "", "Version of launch template to use (default: $Latest)")
	launchCmd.Flags().StringVarP(&launchType, "type", "", "", "Instance type to launch (default from launch template)")
	launchCmd.Flags().StringVarP(&launchTask, "task", "", "", "Run this rake task (e.g. 'db:migrate:status') through teak-rake@, then power off")
	launchCmd.Flags().Int64VarP(&volumeSize, "size", "", 0, "Size of EBS volume in GB (omit for default)")
}
