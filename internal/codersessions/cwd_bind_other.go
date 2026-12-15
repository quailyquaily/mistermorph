//go:build !unix

package codersessions

import (
	"os"
	"os/exec"
)

func bindProcessCWD(_ *exec.Cmd, abs string, expected os.FileInfo) (string, func(), error) {
	if err := verifyBoundCWD(abs, expected); err != nil {
		return "", nil, err
	}
	return abs, func() {}, nil
}
