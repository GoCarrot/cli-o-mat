package awsutil_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/ec2/ec2iface"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/aws/aws-sdk-go/service/s3/s3iface"

	"github.com/SixtyAI/cli-o-mat/awsutil"
)

type fakeEC2 struct {
	ec2iface.EC2API

	tags map[string][]*ec2.Tag // by AMI; absent means the image isn't visible
}

func (f fakeEC2) DescribeImages(in *ec2.DescribeImagesInput) (*ec2.DescribeImagesOutput, error) {
	tags, ok := f.tags[aws.StringValue(in.ImageIds[0])]
	if !ok {
		return &ec2.DescribeImagesOutput{}, nil
	}

	return &ec2.DescribeImagesOutput{Images: []*ec2.Image{{Tags: tags}}}, nil
}

type fakeS3 struct {
	s3iface.S3API

	objects map[string]string // "bucket/key" -> body
}

func (f fakeS3) GetObject(in *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
	body, ok := f.objects[aws.StringValue(in.Bucket)+"/"+aws.StringValue(in.Key)]
	if !ok {
		return nil, errors.New("NoSuchKey") //nolint:err113
	}

	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (f fakeS3) ListObjectsV2Pages(in *s3.ListObjectsV2Input, visit func(*s3.ListObjectsV2Output, bool) bool) error {
	var contents []*s3.Object

	for key := range f.objects {
		if full := aws.StringValue(in.Bucket) + "/" + aws.StringValue(in.Prefix); strings.HasPrefix(key, full) {
			contents = append(contents, &s3.Object{Key: aws.String(strings.TrimPrefix(key, aws.StringValue(in.Bucket)+"/"))})
		}
	}

	visit(&s3.ListObjectsV2Output{Contents: contents}, true)

	return nil
}

func bomTag() []*ec2.Tag {
	return []*ec2.Tag{
		{Key: aws.String("Other"), Value: aws.String("x")},
		{Key: aws.String(awsutil.BomTag), Value: aws.String("s3://b/ami-1/")},
	}
}

func TestGroupByImageDedupesAndSorts(t *testing.T) {
	t.Parallel()

	got := awsutil.GroupByImage([]*ec2.Instance{
		{ImageId: aws.String("ami-b"), InstanceId: aws.String("i-2")},
		{ImageId: aws.String("ami-a"), InstanceId: aws.String("i-3")},
		{ImageId: aws.String("ami-b"), InstanceId: aws.String("i-1")},
	})

	want := map[string][]string{"ami-a": {"i-3"}, "ami-b": {"i-1", "i-2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseBomURL(t *testing.T) {
	t.Parallel()

	bucket, prefix, err := awsutil.ParseBomURL("s3://teak-image-bom/ami-1")
	if err != nil || bucket != "teak-image-bom" || prefix != "ami-1/" {
		t.Errorf("got %q %q %v", bucket, prefix, err)
	}

	for _, bad := range []string{"", "https://x/y/", "s3:///y/", "s3://b", "s3://b/"} {
		if _, _, err = awsutil.ParseBomURL(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestFetchBomReturnsBom(t *testing.T) {
	t.Parallel()

	entry := awsutil.FetchBom(
		fakeEC2{tags: map[string][]*ec2.Tag{"ami-1": bomTag()}},
		fakeS3{objects: map[string]string{"b/ami-1/bom.json": `{"gems":[]}`}},
		"ami-1", "")

	if entry.Error != "" || string(entry.Bom) != `{"gems":[]}` || entry.URL != "s3://b/ami-1/" {
		t.Errorf("got %+v", entry)
	}
}

func TestFetchBomReportsWhyThereIsNoBom(t *testing.T) {
	t.Parallel()

	for name, tcase := range map[string]struct {
		tags    map[string][]*ec2.Tag
		objects map[string]string
		want    string
	}{
		"no tag":       {map[string][]*ec2.Tag{"ami-1": {}}, nil, "no ec2:SharedTag/Bom tag"},
		"unseen image": {nil, nil, "not found"},
		"no object":    {map[string][]*ec2.Tag{"ami-1": bomTag()}, nil, "NoSuchKey"},
		"not json": {
			map[string][]*ec2.Tag{"ami-1": bomTag()},
			map[string]string{"b/ami-1/bom.json": "<html>"},
			"not JSON",
		},
	} {
		entry := awsutil.FetchBom(fakeEC2{tags: tcase.tags}, fakeS3{objects: tcase.objects}, "ami-1", "")
		if !strings.Contains(entry.Error, tcase.want) || entry.Bom != nil {
			t.Errorf("%s: got %+v, want error containing %q", name, entry, tcase.want)
		}
	}
}

func TestFetchBomSavesEverythingUnderOut(t *testing.T) {
	t.Parallel()

	out := t.TempDir()
	entry := awsutil.FetchBom(
		fakeEC2{tags: map[string][]*ec2.Tag{"ami-1": bomTag()}},
		fakeS3{objects: map[string]string{
			"b/ami-1/bom.json":             `{}`,
			"b/ami-1/repo/Gemfile.lock":    "lock",
			"b/ami-1/../../escape":         "no", // CI-written keys must not leave out
			"b/ami-1/repo/../../../escape": "no",
		}},
		"ami-1", out)

	if entry.Error != "" {
		t.Fatal(entry.Error)
	}

	got, err := os.ReadFile(filepath.Join(out, "ami-1", "repo", "Gemfile.lock"))
	if err != nil || string(got) != "lock" {
		t.Errorf("lockfile: %q %v", got, err)
	}

	if _, err = os.Stat(filepath.Join(out, "ami-1", "bom.json")); err != nil {
		t.Error(err)
	}

	for _, escaped := range []string{filepath.Join(out, "escape"), filepath.Join(filepath.Dir(out), "escape")} {
		if _, err = os.Stat(escaped); err == nil {
			t.Errorf("%s was written", escaped)
		}
	}
}

func TestTeakieRoleARN(t *testing.T) {
	t.Parallel()

	got := awsutil.TeakieRoleARN("123456789012", awsutil.BomReaderRole)
	if want := "arn:aws:iam::123456789012:role/teak/teakie/BomReader"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAccountIDFromRegistry(t *testing.T) {
	t.Parallel()

	// The shape of a real entry (/omat/account_registry/production-ci-cd).
	id, err := awsutil.AccountIDFromRegistry(
		`{"account_id":"123456789012","canonical_slug":"production-ci-cd","prefix":"/teak/production/ci-cd"}`)
	if err != nil || id != "123456789012" {
		t.Errorf("got %q %v", id, err)
	}

	for _, bad := range []string{"", "not json", `{"name":"x"}`} {
		if _, err = awsutil.AccountIDFromRegistry(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}
