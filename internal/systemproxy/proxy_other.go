//go:build !darwin || ios

package systemproxy

// Install is a no-op on platforms without a system proxy integration.
func Install() {}
