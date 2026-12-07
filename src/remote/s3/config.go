package s3

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/internal/yamlutil"
	"github.com/mateussouzaweb/safeguard/src/remote"
	"go.yaml.in/yaml/v3"
)

func ParseConfig(node *yaml.Node) (remote.Remote, error) {
	var destination Config
	values, ok := yamlutil.Fields(node, "id", "type", "bucket", "prefix", "endpoint", "region", "profile", "accessKey", "secretKey")
	if !ok {
		return nil, errors.New("invalid remote")
	}
	destination.Type, _ = yamlutil.Scalar(values["type"], "!!str")
	for key, target := range map[string]*string{
		"bucket": &destination.Bucket, "prefix": &destination.Prefix,
		"endpoint": &destination.Endpoint, "region": &destination.Region, "profile": &destination.Profile,
		"accessKey": &destination.AccessKey, "secretKey": &destination.SecretKey,
	} {
		if node := values[key]; node != nil {
			value, ok := yamlutil.Scalar(node, "!!str")
			if !ok || value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\x00\r\n") {
				return nil, fmt.Errorf("invalid remote.%s", key)
			}
			*target = value
		}
	}
	return New(destination)
}

type Config struct {
	Type                                      string
	Bucket, Prefix, Endpoint, Region, Profile string
	AccessKey, SecretKey                      string
}

var s3BucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

var s3PrefixPartPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func New(destination Config) (*Remote, error) {
	if destination.Type != "s3" {
		return nil, errors.New("remote.type must be s3")
	}
	if (destination.AccessKey == "") != (destination.SecretKey == "") {
		return nil, errors.New("remote.accessKey and remote.secretKey must be provided together")
	}
	if !s3BucketPattern.MatchString(destination.Bucket) {
		return nil, errors.New("remote.bucket must be a valid bucket name")
	}
	if destination.Prefix == "" {
		return nil, errors.New("remote.prefix must be a nonempty relative path")
	}
	for _, part := range strings.Split(destination.Prefix, "/") {
		if part == "" || part == "." || part == ".." {
			return nil, errors.New("remote.prefix must be a nonempty relative path")
		}
		if !s3PrefixPartPattern.MatchString(part) {
			return nil, errors.New("remote.prefix may only contain letters, digits, dots, underscores, hyphens, and path separators")
		}
	}
	if destination.Endpoint != "" {
		endpoint, err := url.Parse(destination.Endpoint)
		if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") ||
			endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" ||
			endpoint.ForceQuery || endpoint.Fragment != "" {
			return nil, errors.New("remote.endpoint must be an HTTP or HTTPS URL without credentials, a query, or a fragment")
		}
	}
	return &Remote{destination}, nil
}
