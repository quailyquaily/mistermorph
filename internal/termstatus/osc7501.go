package termstatus

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type State string

const (
	StateWorking State = "working"
	StateBlocked State = "blocked"
	StateDone    State = "done"
	StateError   State = "error"
	StateIdle    State = "idle"
	StateClear   State = "clear"
)

type Kind string

const (
	KindPermission Kind = "permission"
	KindQuestion   Kind = "question"
	KindAuth       Kind = "auth"
)

const (
	AppName         = "morph"
	MaxTitleBytes   = 192
	MaxMsgBytes     = 2048
	MaxOSC7501Bytes = 4096
)

type Status struct {
	State    State
	Kind     Kind
	Progress *int
	Title    string
	Msg      string
}

func Progress(v int) *int {
	p := clampProgress(v)
	return &p
}

func clampProgress(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// FormatOSC7501 formats a canonical OSC 7501 Program Status Protocol sequence.
func FormatOSC7501(st Status) string {
	return formatOSC7501WithLimit(st, MaxOSC7501Bytes)
}

func formatOSC7501WithLimit(st Status, maxSeqBytes int) string {
	state := strings.TrimSpace(string(st.State))
	if state == "" || maxSeqBytes <= 0 {
		return ""
	}
	if st.State == StateClear {
		const clearSeq = "\x1b]7501;state=clear\x1b\\"
		if len(clearSeq) > maxSeqBytes {
			return ""
		}
		return clearSeq
	}

	var header strings.Builder
	header.WriteString("\x1b]7501;state=")
	header.WriteString(state)
	if kind := strings.TrimSpace(string(st.Kind)); kind != "" {
		header.WriteString(":kind=")
		header.WriteString(kind)
	}
	header.WriteString(":app=")
	header.WriteString(AppName)
	if st.Progress != nil {
		header.WriteString(":progress=")
		header.WriteString(strconv.Itoa(clampProgress(*st.Progress)))
	}
	basePrefix := header.String()
	const terminator = "\x1b\\"

	title := clampUTF8Bytes(st.Title, MaxTitleBytes)
	msg := clampUTF8Bytes(st.Msg, MaxMsgBytes)

	build := func(t, m string) string {
		var b strings.Builder
		b.WriteString(basePrefix)
		if t != "" {
			b.WriteString(":title=")
			b.WriteString(base64.StdEncoding.EncodeToString([]byte(t)))
		}
		if m != "" {
			b.WriteString(":msg=")
			b.WriteString(base64.StdEncoding.EncodeToString([]byte(m)))
		}
		b.WriteString(terminator)
		return b.String()
	}

	seq := build(title, msg)
	if len(seq) <= maxSeqBytes {
		return seq
	}

	// Enforce total escape sequence byte cap after encoding as well.
	if msg != "" {
		withoutMsg := build(title, "")
		availForMsgField := maxSeqBytes - len(withoutMsg)
		if availForMsgField >= len(":msg=")+4 {
			maxRawMsg := ((availForMsgField - len(":msg=")) / 4) * 3
			msg = clampUTF8Bytes(msg, maxRawMsg)
		} else {
			msg = ""
		}
		seq = build(title, msg)
		if len(seq) <= maxSeqBytes {
			return seq
		}
	}

	if title != "" {
		withoutTitle := build("", "")
		availForTitleField := maxSeqBytes - len(withoutTitle)
		if availForTitleField >= len(":title=")+4 {
			maxRawTitle := ((availForTitleField - len(":title=")) / 4) * 3
			title = clampUTF8Bytes(title, maxRawTitle)
		} else {
			title = ""
		}
		seq = build(title, "")
		if len(seq) <= maxSeqBytes {
			return seq
		}
	}

	seq = build("", "")
	if len(seq) <= maxSeqBytes {
		return seq
	}
	return ""
}

// clampUTF8Bytes truncates s to at most maxBytes bytes without splitting a
// multi-byte UTF-8 rune when s is valid UTF-8.
func clampUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	if !utf8.ValidString(s) {
		return s[:maxBytes]
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SingleLine collapses whitespace/control breaks into a concise single-line text.
func SingleLine(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fmt.Sprint(strings.Join(fields, " "))
}
