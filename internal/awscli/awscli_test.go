//go:build !windows

package awscli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/providers/uniai"
)

func TestAWSProfileAndSecrets(t *testing.T) {
	dir := t.TempDir()
	const script = `#!/bin/sh
case "$*" in
 "configure export-credentials --format=process --profile=dev")
 echo '{"AccessKeyId":"key","SecretAccessKey":"secret","SessionToken":"session"}' ;;
 "configure get region --profile=dev") echo eu-west-1 ;;
 "secretsmanager get-secret-value --secret-id=sample --output=json --region=eu-west-1 --profile=dev")
 echo '{"SecretString":"value"}' ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "aws"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "ignored")
	cfg := uniai.Config{AwsProfile: "dev"}
	if err := uniai.ResolveBedrockCredentials(t.Context(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.AwsKey != "key" || cfg.AwsSecret != "secret" || cfg.AwsSessionToken != "session" || cfg.AwsRegion != "eu-west-1" {
		t.Fatal("incorrect profile resolution")
	}
	source := secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{Profile: "dev", Region: cfg.AwsRegion}, nil)
	if got, err := source.GetAWSSecretString(t.Context(), "sample"); err != nil || got != "value" {
		t.Fatalf("secret lookup failed: %v", err)
	}
}
