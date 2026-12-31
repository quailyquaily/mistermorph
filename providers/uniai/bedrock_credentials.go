package uniai

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/awscli"
)

func ResolveBedrockCredentials(ctx context.Context, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("bedrock config is nil")
	}

	profile := strings.TrimSpace(cfg.AwsProfile)
	key, secret, token := strings.TrimSpace(cfg.AwsKey), strings.TrimSpace(cfg.AwsSecret), strings.TrimSpace(cfg.AwsSessionToken)
	if key == "" && secret == "" && token == "" && profile == "" {
		key = strings.TrimSpace(os.Getenv("AWS_ACCESS_KEY_ID"))
		secret = strings.TrimSpace(os.Getenv("AWS_SECRET_ACCESS_KEY"))
		token = strings.TrimSpace(os.Getenv("AWS_SESSION_TOKEN"))
	}
	if key == "" && secret == "" && token == "" {
		data, err := awscli.Run(ctx, profile, "configure", "export-credentials", "--format=process")
		if err != nil {
			return fmt.Errorf("resolve bedrock credentials: %w", err)
		}
		var creds struct{ AccessKeyID, SecretAccessKey, SessionToken string }
		if json.Unmarshal(data, &creds) != nil || creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
			return fmt.Errorf("invalid AWS CLI credential response")
		}
		key, secret, token = creds.AccessKeyID, creds.SecretAccessKey, creds.SessionToken
	} else if key == "" || secret == "" {
		return fmt.Errorf("bedrock static credentials incomplete: aws_key and aws_secret must both be set when either is provided (aws_session_token is optional)")
	}
	region := strings.TrimSpace(firstNonEmpty(cfg.AwsRegion, os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION")))
	if region == "" {
		// Leave the region empty for the provider default if the CLI has none.
		if raw, err := awscli.Run(ctx, profile, "configure", "get", "region"); err == nil {
			region = strings.TrimSpace(string(raw))
		}
	}
	cfg.AwsKey, cfg.AwsSecret, cfg.AwsSessionToken, cfg.AwsRegion = key, secret, token, region
	return nil
}
