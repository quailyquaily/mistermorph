//go:build !darwin && !linux

package coderusage

import "context"

func readGrokDashboardUsage(context.Context, string, []string) (Quota, error) {
	return Quota{}, ErrGrokNoUsageHere
}
