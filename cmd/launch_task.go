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

// taskScript runs on the instance, as a cloud-init user-script. It starts the base image's teak-rake@ unit for the
// task (base64'd so it never touches shell quoting), logs the rake exit status, gives the log shipper a moment to flush
// and powers off. Launch sets shutdown behavior to terminate, so poweroff ends the instance. It runs the work under
// systemd-run so a long task doesn't hold cloud-final open.
const taskScript = `#!/bin/bash
task="$(echo '%s' | base64 -d)"
systemd-run --unit=omat-rake-task --collect --no-block /bin/bash -c '
  unit="$(systemd-escape --template=teak-rake@.service -- "$1")" && systemctl start "$unit"
  rc=$?
  status="$(systemctl show -p ExecMainStatus --value "$unit")"
  logger -t omat-rake "task finished: $1 (exit ${status:-$rc})"
  sleep 15
  systemctl poweroff
' _ "$task"
`

// validateTask rejects tasks that can't survive teak-rake@: it's a single systemd instance name, so no newlines.
func validateTask(task string) error {
	if strings.TrimSpace(task) == "" {
		return errors.New("--task can't be empty")
	}

	if strings.ContainsAny(task, "\n\r\x00") {
		return errors.New("--task can't contain newlines or NUL")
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

// buildTaskUserData returns template user-data (decoded) plus a part that runs task, as cloud-init multipart.
// RunInstances' UserData replaces the template's wholesale, so the template's part is carried through unchanged.
func buildTaskUserData(templateUserData []byte, task string) ([]byte, error) {
	if err := validateTask(task); err != nil {
		return nil, err
	}

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)

	parts := []struct {
		contentType string
		content     []byte
	}{
		{partContentType(templateUserData), templateUserData},
		{"text/x-shellscript", []byte(fmt.Sprintf(taskScript, base64.StdEncoding.EncodeToString([]byte(task))))},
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

// taskUserData fetches the template version's user-data and wraps it with the task runner. Returned base64, as
// RunInstances wants it.
func taskUserData(ec2Client *ec2.EC2, templateName, version, task string) (*string, error) {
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

	built, err := buildTaskUserData(templateUserData, task)
	if err != nil {
		return nil, err
	}

	return aws.String(base64.StdEncoding.EncodeToString(built)), nil
}
