package awsutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/aws/aws-sdk-go/service/s3/s3iface"
)

// BomTag is the tag the image build puts on an AMI, holding the s3:// URL of
// its BOM directory.
const BomTag = "ec2:SharedTag/Bom"

const (
	bomFile  = "bom.json"
	dirMode  = 0o750
	fileMode = 0o600
)

// The roles agents read BOMs through, in the org's teakie role path.
const (
	TeakieBomReaderRole = "TeakieBomReader"
	BomReaderRole       = "BomReader"

	// orgPrefix is the organization prefix, the same in every account.
	orgPrefix = "teak"
)

// TeakieRoleARN is the ARN of one of the teakie roles in an account.
func TeakieRoleARN(accountID, role string) string {
	return fmt.Sprintf("arn:aws:iam::%s:role/%s/teakie/%s", accountID, orgPrefix, role)
}

// AccountIDFromRegistry pulls the account id out of an omat account registry
// value.
func AccountIDFromRegistry(value string) (string, error) {
	var info struct {
		AccountID string `json:"account_id"` //nolint:tagliatelle
	}

	if err := json.Unmarshal([]byte(value), &info); err != nil {
		return "", fmt.Errorf("not a registry entry: %w", err)
	}

	if info.AccountID == "" {
		return "", errors.New("registry entry has no account_id") //nolint:err113
	}

	return info.AccountID, nil
}

// BomEntry is one AMI's line of `omat bom` output.
type BomEntry struct {
	Instances []string        `json:"instances"`
	URL       string          `json:"url,omitempty"`
	Error     string          `json:"error,omitempty"`
	Bom       json.RawMessage `json:"bom,omitempty"`
}

// GroupByImage maps each AMI ID to the sorted IDs of the instances running it.
func GroupByImage(instances []*ec2.Instance) map[string][]string {
	byImage := map[string][]string{}

	for _, inst := range instances {
		image := aws.StringValue(inst.ImageId)
		byImage[image] = append(byImage[image], aws.StringValue(inst.InstanceId))
	}

	for _, ids := range byImage {
		sort.Strings(ids)
	}

	return byImage
}

// ParseBomURL splits `s3://bucket/prefix/` into bucket and prefix, the prefix
// always ending in a slash.
func ParseBomURL(url string) (string, string, error) {
	rest, found := strings.CutPrefix(url, "s3://")
	if !found {
		return "", "", fmt.Errorf("BOM tag %q is not an s3:// URL", url) //nolint:err113
	}

	bucket, prefix, _ := strings.Cut(rest, "/")
	if bucket == "" {
		return "", "", fmt.Errorf("BOM tag %q names no bucket", url) //nolint:err113
	}

	// An empty prefix would be the whole bucket.
	if prefix == "" {
		return "", "", fmt.Errorf("BOM tag %q names no directory", url) //nolint:err113
	}

	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	return bucket, prefix, nil
}

// BomURL reads the BOM location off an AMI.
func BomURL(ec2Client ec2iface.EC2API, ami string) (string, error) {
	resp, err := ec2Client.DescribeImages(&ec2.DescribeImagesInput{ImageIds: []*string{aws.String(ami)}})
	if err != nil {
		return "", fmt.Errorf("describing %s: %w", ami, err)
	}

	if len(resp.Images) == 0 {
		return "", fmt.Errorf("%s not found by the BOM account", ami) //nolint:err113
	}

	for _, tag := range resp.Images[0].Tags {
		if aws.StringValue(tag.Key) == BomTag {
			return aws.StringValue(tag.Value), nil
		}
	}

	return "", fmt.Errorf("%s has no %s tag, so no BOM was saved for it", ami, BomTag) //nolint:err113
}

// FetchBom returns the BOM for an AMI as a BomEntry, with Instances unset.
// With outDir set it also downloads everything beside bom.json (lockfiles,
// audit ignores) to outDir/<ami>/.
func FetchBom(ec2Client ec2iface.EC2API, s3Client s3iface.S3API, ami, outDir string) BomEntry {
	url, err := BomURL(ec2Client, ami)
	if err != nil {
		return BomEntry{Error: err.Error()}
	}

	entry := BomEntry{URL: url}

	bucket, prefix, err := ParseBomURL(url)
	if err != nil {
		entry.Error = err.Error()

		return entry
	}

	body, err := getObject(s3Client, bucket, prefix+bomFile)
	if err != nil {
		entry.Error = err.Error()

		return entry
	}

	if !json.Valid(body) {
		entry.Error = fmt.Sprintf("s3://%s/%s%s is not JSON", bucket, prefix, bomFile)

		return entry
	}

	entry.Bom = body

	if outDir != "" {
		if err = downloadPrefix(s3Client, bucket, prefix, filepath.Join(outDir, ami)); err != nil {
			entry.Error = err.Error()
		}
	}

	return entry
}

func getObject(s3Client s3iface.S3API, bucket, key string) ([]byte, error) {
	resp, err := s3Client.GetObject(&s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("reading s3://%s/%s: %w", bucket, key, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading s3://%s/%s: %w", bucket, key, err)
	}

	return body, nil
}

func downloadPrefix(s3Client s3iface.S3API, bucket, prefix, dir string) error {
	var keys []string

	err := s3Client.ListObjectsV2Pages(
		&s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix)},
		func(page *s3.ListObjectsV2Output, _ bool) bool {
			for _, obj := range page.Contents {
				keys = append(keys, aws.StringValue(obj.Key))
			}

			return true
		})
	if err != nil {
		return fmt.Errorf("listing s3://%s/%s: %w", bucket, prefix, err)
	}

	for _, key := range keys {
		rel := strings.TrimPrefix(key, prefix)
		// CI wrote these keys, so don't let one climb out of dir.
		if rel == "" || strings.HasSuffix(rel, "/") || !filepath.IsLocal(rel) {
			continue
		}

		body, err := getObject(s3Client, bucket, key)
		if err != nil {
			return err
		}

		dest := filepath.Join(dir, filepath.FromSlash(rel))

		if err = os.MkdirAll(filepath.Dir(dest), dirMode); err != nil {
			return fmt.Errorf("creating %s: %w", filepath.Dir(dest), err)
		}

		if err = os.WriteFile(dest, body, fileMode); err != nil {
			return fmt.Errorf("writing %s: %w", dest, err)
		}
	}

	return nil
}
