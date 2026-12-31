package tui

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type PasteMsg struct{ Content string }
type inputError struct{ err error }
type Key struct {
	Code rune
	Text string
	Mod  int
}

const (
	ModShift     = 1
	ModAlt       = 2
	ModCtrl      = 4
	KeyEnter     = '\r'
	KeyTab       = '\t'
	KeyEsc       = 27
	KeyBackspace = 127
)
const (
	KeyUp rune = -1 - iota
	KeyDown
	keyRight
	keyLeft
	keyHome
	keyEnd
	keyDelete
	keyPgUp
	keyPgDown
)

var names = map[rune]string{
	KeyEnter: "enter", KeyTab: "tab", KeyEsc: "esc", KeyBackspace: "backspace",
	KeyUp: "up", KeyDown: "down", keyRight: "right", keyLeft: "left", keyHome: "home", keyEnd: "end",
	keyDelete: "delete", keyPgUp: "pgup", keyPgDown: "pgdown",
}

func (k Key) String() string {
	name := names[k.Code]
	if name == "" {
		name = string(k.Code)
	}
	if k.Mod&ModShift != 0 {
		name = "shift+" + name
	}
	if k.Mod&ModAlt != 0 {
		name = "alt+" + name
	}
	if k.Mod&ModCtrl != 0 {
		name = "ctrl+" + name
	}
	return name
}

func (p *Program) readInput(ctx context.Context, fd int) {
	type read struct {
		data string
		err  error
	}
	chunks := make(chan read)
	go func() {
		buf := make([]byte, 4096)
		for ctx.Err() == nil {
			var err error
			if fd >= 0 {
				err = waitInput(ctx, fd)
			}
			var n int
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				n, err = p.Input.Read(buf)
			}
			select {
			case chunks <- read{string(buf[:n]), err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	var pending string
	var escape <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-escape:
			p.Send(Key{Code: KeyEsc})
			pending = ""
		case chunk := <-chunks:
			// Some multiplexers deliver a multiline paste as a single plain read.
			if pending == "" && len(chunk.data) > 10 && !strings.ContainsRune(chunk.data, KeyEsc) &&
				strings.ContainsAny(strings.TrimRight(chunk.data, "\r\n"), "\r\n") && utf8.ValidString(chunk.data) {
				p.Send(PasteMsg{chunk.data})
			} else {
				pending += chunk.data
				for pending != "" {
					msg, n := decode(pending)
					if n == 0 {
						break
					}
					p.Send(msg)
					pending = pending[n:]
				}
			}
			if chunk.err != nil {
				p.Send(inputError{chunk.err})
				return
			}
		}
		escape = nil
		if pending == "\x1b" {
			escape = time.After(40 * time.Millisecond)
		}
	}
}

const pasteStart = "\x1b[200~"
const pasteEnd = "\x1b[201~"

// decode returns zero bytes consumed for a split UTF-8 character or VT sequence.
func decode(s string) (Msg, int) {
	if strings.HasPrefix(s, pasteStart) {
		i := strings.Index(s, pasteEnd)
		if i < 0 {
			return nil, 0
		}
		return PasteMsg{s[len(pasteStart):i]}, i + len(pasteEnd)
	}
	if s[0] == KeyEsc {
		if len(s) == 1 {
			return nil, 0
		}
		if s[1] == '[' || s[1] == 'O' {
			for i := 2; i < len(s); i++ {
				if s[i] >= 0x40 && s[i] <= 0x7e {
					return controlKey(s[2:i], s[i]), i + 1
				}
			}
			return nil, 0
		}
		if s[1] == KeyEsc {
			return Key{Code: KeyEsc}, 1
		}
		k, n := plainKey(s[1:])
		if n == 0 {
			return nil, 0
		}
		k.Mod |= ModAlt
		k.Text = ""
		return k, n + 1
	}
	return plainKey(s)
}

func plainKey(s string) (Key, int) {
	if !utf8.FullRuneInString(s) {
		return Key{}, 0
	}
	r, n := utf8.DecodeRuneInString(s)
	switch r {
	case 8, 127:
		return Key{Code: KeyBackspace}, n
	case KeyEnter, KeyTab, KeyEsc:
		return Key{Code: r}, n
	}
	if r < 32 {
		return Key{Code: r + 96, Mod: ModCtrl}, n
	}
	return Key{Code: r, Text: s[:n]}, n
}

func controlKey(params string, final byte) Msg {
	parts := strings.Split(params, ";")
	num, _ := strconv.Atoi(parts[0])
	mod := 0
	if len(parts) > 1 {
		v, _, _ := strings.Cut(parts[1], ":")
		m, _ := strconv.Atoi(v)
		mod = max(0, m-1) & 7
	}
	code := map[byte]rune{'A': KeyUp, 'B': KeyDown, 'C': keyRight, 'D': keyLeft, 'H': keyHome, 'F': keyEnd}[final]
	switch final {
	case '~':
		code = map[int]rune{1: keyHome, 3: keyDelete, 4: keyEnd, 5: keyPgUp, 6: keyPgDown, 7: keyHome, 8: keyEnd}[num]
		if num == 27 && len(parts) == 3 {
			n, _ := strconv.Atoi(parts[2])
			code = rune(n)
		}
	case 'u':
		code = rune(num)
	}
	if code == 0 {
		return nil
	}
	return Key{Code: code, Mod: mod}
}
