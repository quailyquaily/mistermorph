package secref

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/awscli"
)

type AWSSecretsManagerConfig struct {
	Region  string
	Profile string
}

type DefaultSource struct {
	EnvSource

	cfg     AWSSecretsManagerConfig
	osStore OSStore
}

func NewDefaultSource(cfg AWSSecretsManagerConfig) *DefaultSource {
	return &DefaultSource{cfg: cfg, osStore: NewOSStore()}
}

func NewDefaultSourceWithOSStore(cfg AWSSecretsManagerConfig, store OSStore) *DefaultSource {
	return &DefaultSource{cfg: cfg, osStore: store}
}

func (s *DefaultSource) GetOSSecretString(ctx context.Context, id string) (string, error) {
	if s == nil || s.osStore == nil {
		return "", ErrOSStoreUnavailable
	}
	value, err := s.osStore.Get(ctx, id)
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func (s *DefaultSource) GetAWSSecretString(ctx context.Context, secretID string) (string, error) {
	secretID = strings.TrimSpace(secretID)
	if secretID == "" {
		return "", fmt.Errorf("aws secret id is empty")
	}
	args := []string{"--secret-id=" + secretID, "--output=json"}
	if region := strings.TrimSpace(s.cfg.Region); region != "" {
		args = append(args, "--region="+region)
	}
	data, err := awscli.Run(ctx, s.cfg.Profile, "secretsmanager", "get-secret-value", args...)
	if err != nil {
		return "", err
	}
	var out struct {
		SecretString *string
		SecretBinary string
	}
	if json.Unmarshal(data, &out) != nil {
		return "", fmt.Errorf("invalid AWS Secrets Manager response")
	}
	if out.SecretString != nil {
		return *out.SecretString, nil
	}
	if len(out.SecretBinary) > 0 {
		return "", fmt.Errorf("aws secret %q has SecretBinary; only SecretString is supported", secretID)
	}
	return "", fmt.Errorf("aws secret %q has no SecretString", secretID)
}
