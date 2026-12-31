package chatcmd

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/quailyquaily/mistermorph/internal/tui"
)

// pos is a rune offset, shared with command and skill completion.
type editor struct {
	text                         []rune
	pos, width, MaxHeight, limit int
	marker                       bool
	placeholder                  string
}

func (e *editor) SetWidth(w int) {
	if e.marker {
		w -= inputMarkerWidth
	}
	e.width = max(1, w)
}

func (e editor) Width() int         { return e.width }
func (e editor) Value() string      { return string(e.text) }
func (e *editor) Reset()            { e.text = nil; e.pos = 0 }
func (e *editor) SetValue(s string) { e.Reset(); e.InsertString(s) }
func (e *editor) InsertString(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\t", "    ")
	chars := []rune(strings.Map(func(r rune) rune {
		if r == '\n' && e.marker {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if e.limit > 0 {
		chars = chars[:min(len(chars), e.limit-len(e.text))]
	}
	e.text = append(e.text, chars...)
	copy(e.text[e.pos+len(chars):], e.text[e.pos:])
	copy(e.text[e.pos:], chars)
	e.pos += len(chars)
}

type cell struct{ start, end, col int }
type editorRow struct {
	start, end, width int
	cells             []cell
}

// Track grapheme boundaries and display columns separately. A wide glyph
// wraps as a unit, and an exactly full row needs room for the end cursor.
func (e editor) layout() ([]editorRow, int) {
	rows := []editorRow{{}}
	current := 0
	offset := 0
	it := graphemes.FromString(e.Value())
	for it.Next() {
		glyph := it.Value()
		end := offset + utf8.RuneCountInString(glyph)
		row := &rows[len(rows)-1]
		w := ansi.StringWidth(glyph)
		if glyph == "\n" || row.width > 0 && row.width+w > e.width {
			if glyph == "\n" {
				offset = end
			}
			rows = append(rows, editorRow{start: offset, end: offset})
			row = &rows[len(rows)-1]
		}
		if glyph != "\n" {
			row.cells = append(row.cells, cell{offset, end, row.width})
			row.end = end
			row.width += w
		}
		offset = end
	}
	if rows[len(rows)-1].width >= max(1, e.width) {
		rows = append(rows, editorRow{start: offset, end: offset})
	}
	for i, r := range rows {
		if r.start <= e.pos {
			current = i
		}
	}
	return rows, current
}

func (e editor) Height() int { rows, _ := e.layout(); return min(len(rows), e.MaxHeight) }

func (e *editor) update(msg tui.Msg) {
	if paste, ok := msg.(tui.PasteMsg); ok {
		e.InsertString(paste.Content)
		return
	}
	k, ok := msg.(tui.Key)
	if !ok {
		return
	}
	if k.Text != "" {
		e.InsertString(k.Text)
		return
	}
	rows, i := e.layout()
	row := rows[i]
	prev, next, col := max(0, e.pos-1), min(len(e.text), e.pos+1), row.width
	for _, c := range row.cells {
		if c.start >= e.pos {
			next, col = c.end, c.col
			break
		}
		prev = c.start
	}
	if e.pos == row.start && i > 0 {
		cells := rows[i-1].cells
		if len(cells) > 0 && rows[i-1].end == e.pos {
			prev = cells[len(cells)-1].start
		}
	}
	switch k.String() {
	case "ctrl+j", "alt+enter", "shift+enter":
		if e.marker {
			e.InsertString("\n")
		}
	case "left", "ctrl+b":
		e.pos = prev
	case "right", "ctrl+f":
		e.pos = next
	case "home", "ctrl+a":
		e.pos = row.start
	case "end", "ctrl+e":
		e.pos = row.end
	case "backspace":
		e.text = append(e.text[:prev], e.text[e.pos:]...)
		e.pos = prev
	case "delete", "ctrl+d":
		e.text = append(e.text[:e.pos], e.text[next:]...)
	case "ctrl+u":
		e.text = append(e.text[:row.start], e.text[e.pos:]...)
		e.pos = row.start
	case "ctrl+k":
		e.text = append(e.text[:e.pos], e.text[row.end:]...)
	case "ctrl+w", "alt+backspace", "alt+b", "ctrl+left", "alt+left":
		start := e.pos
		for start > 0 && unicode.IsSpace(e.text[start-1]) {
			start--
		}
		for start > 0 && !unicode.IsSpace(e.text[start-1]) {
			start--
		}
		if k.String() == "ctrl+w" || k.String() == "alt+backspace" {
			e.text = append(e.text[:start], e.text[e.pos:]...)
		}
		e.pos = start
	case "alt+f", "ctrl+right", "alt+right":
		for e.pos < len(e.text) && unicode.IsSpace(e.text[e.pos]) {
			e.pos++
		}
		for e.pos < len(e.text) && !unicode.IsSpace(e.text[e.pos]) {
			e.pos++
		}
	case "up", "down":
		target := i - 1
		if k.String() == "down" {
			target = i + 1
		}
		if target < 0 || target >= len(rows) {
			return
		}
		r := rows[target]
		e.pos = r.start
		for _, c := range r.cells {
			if c.col > col {
				break
			}
			e.pos = c.start
		}
		if col >= r.width && (target+1 == len(rows) || rows[target+1].start > r.end) {
			e.pos = r.end
		}
	}
}

func (e editor) View() string {
	rows, current := e.layout()
	start := max(0, current-e.MaxHeight+1)
	var b strings.Builder
	input := e.Value()
	for i := start; i < min(len(rows), start+e.MaxHeight); i++ {
		if i > start {
			b.WriteByte('\n')
		}
		if e.marker {
			if i == 0 {
				b.WriteString(chatAccentStyle.Render("❯ "))
			} else {
				b.WriteString("  ")
			}
		}
		if len(e.text) == 0 && e.placeholder != "" {
			first, n := utf8.DecodeRuneInString(e.placeholder)
			b.WriteString(style("7").Render(string(first)))
			b.WriteString(chatMutedStyle.Render(ansi.Truncate(e.placeholder[n:], max(0, e.width-1), "")))
			break
		}
		r := rows[i]
		line := string(e.text[r.start:r.end])
		var highlights []highlightRange
		if e.marker {
			highlights = chatInputHighlightRanges(line, input)
		}
		active := false
		for _, c := range r.cells {
			for len(highlights) > 0 && highlights[0].End <= c.col {
				highlights = highlights[1:]
			}
			highlight := len(highlights) > 0 && highlights[0].Start <= c.col && c.start != e.pos
			if active != highlight {
				if highlight {
					b.WriteString("\x1b[" + string(chatAccentStyle) + "m")
				} else {
					b.WriteString("\x1b[0m")
				}
				active = highlight
			}
			text := string(e.text[c.start:c.end])
			if c.start == e.pos {
				text = style("7").Render(text)
			}
			b.WriteString(text)
		}
		if active {
			b.WriteString("\x1b[0m")
		}
		if current == i && e.pos == r.end {
			b.WriteString(style("7").Render(" "))
		}
	}
	return b.String()
}
