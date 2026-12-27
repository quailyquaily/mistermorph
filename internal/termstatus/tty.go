package termstatus

import (
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

func defaultOpenTTY() (io.Writer, func() error, bool) {
	if f, err := openControllingTTY(); err == nil && f != nil {
		return f, f.Close, true
	}
	if os.Stderr != nil && term.IsTerminal(int(os.Stderr.Fd())) {
		return os.Stderr, nil, true
	}
	return nil, nil, false
}

func isDumbTerm(termEnv string) bool {
	return strings.EqualFold(strings.TrimSpace(termEnv), "dumb")
}
