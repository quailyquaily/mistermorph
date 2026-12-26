package termstatus

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// FormatOSC7577Register formats an OSC 7577 Program Resume registration sequence.
// When token is empty or argv is empty, it returns "".
func FormatOSC7577Register(pid int, now time.Time, argv []string, cwd string, token string) string {
	if token == "" || len(argv) == 0 {
		return ""
	}
	encodedArgs := make([]string, len(argv))
	for i, arg := range argv {
		encodedArgs[i] = base64.StdEncoding.EncodeToString([]byte(arg))
	}
	argvCSV := strings.Join(encodedArgs, ",")
	cwdB64 := base64.StdEncoding.EncodeToString([]byte(cwd))
	body := fmt.Sprintf("pid=%d:time=%d:argv=%s:cwd=%s", pid, now.Unix(), argvCSV, cwdB64)
	return signOSC7577(body, token)
}

// FormatOSC7577Clear formats an OSC 7577 Program Resume clear sequence.
// When token is empty, it returns "".
func FormatOSC7577Clear(pid int, now time.Time, token string) string {
	if token == "" {
		return ""
	}
	body := fmt.Sprintf("pid=%d:time=%d:clear=1", pid, now.Unix())
	return signOSC7577(body, token)
}

// signOSC7577 computes plain SHA-256 over body + ":" + token (NOT HMAC, per OSC 7577).
func signOSC7577(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return fmt.Sprintf("\x1b]7577;%s:mac=%x\x1b\\", body, sum)
}

func osc7577ResumeKey(argv []string, cwd string) string {
	encodedArgs := make([]string, len(argv))
	for i, arg := range argv {
		encodedArgs[i] = base64.StdEncoding.EncodeToString([]byte(arg))
	}
	return strings.Join(encodedArgs, ",") + "|" + base64.StdEncoding.EncodeToString([]byte(cwd))
}
