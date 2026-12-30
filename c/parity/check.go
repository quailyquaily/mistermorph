//go:build morph_c

package parity

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func JSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func Run(t *testing.T, mode string, data []byte) []byte {
	t.Helper()
	cmd := exec.Command(os.Getenv("MORPH_C_CHECK"), mode)
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("C %s: %v", mode, err)
	}
	return b
}

func CLI(t *testing.T, wantError string, args ...string) string {
	t.Helper()
	cmd := exec.Command(os.Getenv("MORPH_C_CHECK"), append([]string{"cli"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if wantError != "" {
		if err == nil || !bytes.Contains(stderr.Bytes(), []byte(wantError)) {
			t.Fatalf("C error %v (%s), want %q", err, stderr.String(), wantError)
		}
	} else if err != nil {
		t.Fatalf("C CLI: %v (%s)", err, stderr.String())
	}
	return string(out)
}
