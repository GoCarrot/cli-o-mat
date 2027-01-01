package awsutil

import (
	"fmt"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ssm"
	"github.com/aws/aws-sdk-go/service/ssm/ssmiface"

	"github.com/SixtyAI/cli-o-mat/config"
	"github.com/SixtyAI/cli-o-mat/util"
)

const (
	CantFindRoleParam       = 10
	ErrorLookingUpRoleParam = 11
	RoleParamEmpty          = 12
)

// RoleParamName is where an account keeps the ARN of its role called name.
func RoleParamName(omat *config.Omat, name string) string {
	return omat.ParamPrefix + "/roles/" + name
}

// FindAndAssumeRole assumes the account's role called name, found at
// <prefix>/roles/<name> in SSM (see Omat_Conventions.md).
func FindAndAssumeRole(omat *config.Omat, name string) *config.SessionDetails {
	ssmClient := ssm.New(omat.Credentials.RootSession, omat.Credentials.RootAWSConfig)
	roleParamName := RoleParamName(omat, name)
	fmt.Fprintf(os.Stderr, "Looking for SSM parameter %s\n", roleParamName)

	arn := RoleARN(ssmClient, roleParamName)

	return omat.Credentials.ForARN(arn)
}

// RoleARN reads a role parameter's value.
func RoleARN(ssmClient ssmiface.SSMAPI, roleParamName string) string {
	roleParam, err := ssmClient.GetParameter(&ssm.GetParameterInput{
		Name: aws.String(roleParamName),
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "ParameterNotFound") {
			util.Fatalf(CantFindRoleParam, "Couldn't find role parameter: %s\n", roleParamName)
		}

		fmt.Printf("Error looking up role parameter %s, got: %s\n", roleParamName, err.Error())
		util.Fatalf(ErrorLookingUpRoleParam, "Error looking up role parameter %s, got: %s\n", roleParamName, err.Error())
	}

	arn := aws.StringValue(roleParam.Parameter.Value)
	if arn == "" {
		util.Fatalf(RoleParamEmpty, "Paramater '%s' was empty.\n", roleParamName)
	}

	return arn
}
