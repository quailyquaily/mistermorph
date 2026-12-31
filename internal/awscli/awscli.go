// Package awscli delegates AWS profile and role resolution to the installed AWS CLI.
package awscli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Run returns stdout only. AWS errors and debug output can contain credentials.
func Run(ctx context.Context, profile, service, operation string, options ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := append([]string{service, operation}, options...)
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile="+p)
	}
	cmd := exec.CommandContext(ctx, "aws", args...)
	cmd.Env = append(os.Environ(), "AWS_PAGER=", "AWS_CLI_AUTO_PROMPT=off")
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("aws %s %s failed (requires AWS CLI v2): %w", service, operation, err)
	}
	return out, nil
}
