package cmd

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/cockroachdb/errors"

	"github.com/SixtyAI/cli-o-mat/awsutil"
)

// runScript runs on the instance, as a cloud-init user-script. It runs the command (base64'd so it never touches this
// script's quoting) with bash, logs the exit status, gives the log shipper a moment to flush and powers off. Launch sets
// shutdown behavior to terminate, so poweroff ends the instance. The work runs under systemd-run so a long command
// doesn't hold cloud-final open; --expand-environment=no stops systemd rewriting ${VAR} and $$ before bash sees them.
const runScript = `#!/bin/bash
command="$(echo '%s' | base64 -d)"
systemd-run --unit=omat-run --collect --no-block --expand-environment=no /bin/bash -c '
  /bin/bash -c "$1"
  rc=$?
  logger -t omat-run "command finished: $1 (exit $rc)"
  sleep 15
  systemctl poweroff
' _ "$command"
`

func validateRunCommand(command string) error {
	if strings.TrimSpace(command) == "" {
		return errors.New("--run can't be empty")
	}

	return nil
}

// partContentType picks the MIME type cloud-init needs to treat the template's user-data as it would on its own.
// Type jinja explicitly so cloud-init renders it.
func partContentType(userData []byte) string {
	switch {
	case bytes.HasPrefix(userData, []byte("## template: jinja")):
		return "text/jinja2"
	case bytes.HasPrefix(userData, []byte("#cloud-config")):
		return "text/cloud-config"
	case bytes.HasPrefix(userData, []byte("#!")):
		return "text/x-shellscript"
	default:
		return "text/plain"
	}
}

// buildRunUserData returns template user-data (decoded) plus a part that runs command, as cloud-init multipart.
// RunInstances' UserData replaces the template's wholesale, so the template's part is carried through unchanged.
func buildRunUserData(templateUserData []byte, command string) ([]byte, error) {
	if err := validateRunCommand(command); err != nil {
		return nil, err
	}

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)

	parts := []struct {
		contentType string
		content     []byte
	}{
		{partContentType(templateUserData), templateUserData},
		{"text/x-shellscript", []byte(fmt.Sprintf(runScript, base64.StdEncoding.EncodeToString([]byte(command))))},
	}

	for _, part := range parts {
		if len(part.content) == 0 {
			continue
		}

		partWriter, err := writer.CreatePart(textproto.MIMEHeader{
			"Content-Type": []string{part.contentType + `; charset="utf-8"`},
		})
		if err != nil {
			return nil, errors.WithStack(err)
		}

		if _, err := partWriter.Write(part.content); err != nil {
			return nil, errors.WithStack(err)
		}
	}

	if err := writer.Close(); err != nil {
		return nil, errors.WithStack(err)
	}

	header := fmt.Sprintf("Content-Type: multipart/mixed; boundary=%q\nMIME-Version: 1.0\n\n", writer.Boundary())

	return append([]byte(header), body.Bytes()...), nil
}

// runUserData fetches the template version's user-data and wraps it with the command runner. Returned base64, as
// RunInstances wants it.
func runUserData(ec2Client *ec2.EC2, templateName, version, command string) (*string, error) {
	versions, err := awsutil.FetchLaunchTemplateVersions(ec2Client, templateName, aws.String(version))
	if err != nil {
		return nil, err
	}

	if len(versions) != 1 {
		return nil, errors.Newf("expected one version of launch template %s, got %d", templateName, len(versions))
	}

	var templateUserData []byte

	if encoded := aws.StringValue(versions[0].LaunchTemplateData.UserData); encoded != "" {
		templateUserData, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, errors.Wrap(err, "decoding launch template user-data")
		}
	}

	built, err := buildRunUserData(templateUserData, command)
	if err != nil {
		return nil, err
	}

	return aws.String(base64.StdEncoding.EncodeToString(built)), nil
}
