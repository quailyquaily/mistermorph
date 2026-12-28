//go:build !linux && !darwin

package workspace

import (
	"errors"
	"os"
)

func probeCOW(_ string) bool {
	return false
}

func canTryCOW(_, _ string) bool {
	return false
}

func cloneRegularFileCOW(_, _ string, _ os.FileMode) error {
	return errors.ErrUnsupported
}
