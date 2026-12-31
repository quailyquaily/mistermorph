// Package tui runs the inline chat view and serializes terminal writes.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

type Msg = any
type Cmd func() Msg
type BatchMsg []Cmd
type QuitMsg struct{}
type WindowSizeMsg struct{ Width, Height int }
type View struct {
	Content   string
	AltScreen bool
}
type Print struct {
	Text string
	Done Msg
}
type Model interface {
	Init() Cmd
	Update(Msg) (Model, Cmd)
	View() View
}

func Quit() Msg { return QuitMsg{} }
func Batch(cmds ...Cmd) Cmd {
	var batch BatchMsg
	for _, cmd := range cmds {
		if cmd != nil {
			batch = append(batch, cmd)
		}
	}
	switch len(batch) {
	case 0:
		return nil
	case 1:
		return batch[0]
	}
	return func() Msg { return batch }
}

func Tick(delay time.Duration, f func(time.Time) Msg) Cmd {
	return func() Msg { return f(<-time.After(delay)) }
}

type Program struct {
	ctx    context.Context
	model  Model
	Input  io.Reader
	out    io.Writer
	Filter func(Msg) Msg
	events chan Msg
	done   chan struct{}
}

func NewProgram(ctx context.Context, m Model, in io.Reader, out io.Writer) *Program {
	return &Program{ctx: ctx, model: m, Input: in, out: out, events: make(chan Msg, 64), done: make(chan struct{})}
}

func (p *Program) Send(msg Msg) {
	if msg == nil {
		return
	}
	select {
	case p.events <- msg:
	case <-p.done:
	case <-p.ctx.Done():
	}
}

func (p *Program) dispatch(cmd Cmd) {
	if cmd != nil {
		go func() { p.Send(cmd()) }()
	}
}

func terminalFD(r any) int {
	if f, ok := r.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return int(f.Fd())
	}
	return -1
}

// Run processes updates on one goroutine. Only commands run concurrently.
func (p *Program) Run() error {
	defer close(p.done)
	in, out := terminalFD(p.Input), terminalFD(p.out)
	if in >= 0 {
		state, err := term.MakeRaw(in)
		if err != nil {
			return err
		}
		defer term.Restore(in, state)
	}
	screen := display{out: p.out, interactive: out >= 0}
	if out >= 0 {
		restore, err := enableOutput(out)
		if err != nil {
			return err
		}
		defer restore()
		defer screen.close()
		if _, err := io.WriteString(p.out, "\x1b[?25l\x1b[?2004h\x1b[>1u"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(p.ctx)
	defer cancel()
	if p.Input != nil {
		go p.readInput(ctx, in)
	}
	var resize <-chan time.Time
	if out >= 0 {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		resize = t.C
	}
	p.dispatch(p.model.Init())
	size := WindowSizeMsg{}
	var msg Msg
	// Deliver the initial size before any asynchronous results or input.
	for {
		if size.Width != 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case msg = <-p.events:
			case <-resize:
				msg = nil
			}
		}
		if msg == nil {
			next := WindowSizeMsg{80, 24}
			if out >= 0 {
				if w, h, err := term.GetSize(out); err == nil && w > 0 && h > 0 {
					next = WindowSizeMsg{w, h}
				}
			}
			if size == next {
				continue
			}
			size = next
			msg = size
		}
		if p.Filter != nil {
			msg = p.Filter(msg)
			if msg == nil {
				continue
			}
		}
		var transcript string
		switch v := msg.(type) {
		case QuitMsg:
			return nil
		case inputError:
			if v.err == io.EOF {
				return nil
			}
			return v.err
		case BatchMsg:
			for _, cmd := range v {
				p.dispatch(cmd)
			}
			continue
		case Print:
			transcript = v.Text + "\n"
			msg = v.Done
		}
		var cmd Cmd
		p.model, cmd = p.model.Update(msg)
		if err := screen.draw(p.model.View(), size, transcript); err != nil {
			return err
		}
		p.dispatch(cmd)
	}
}

type display struct {
	out         io.Writer
	interactive bool
	last        View
	rows        int
}

func (d *display) clear() string {
	if d.rows == 0 {
		return ""
	}
	if d.rows == 1 {
		return "\r\x1b[J"
	}
	return fmt.Sprintf("\r\x1b[%dA\x1b[J", d.rows-1)
}

func (d *display) close() {
	if d.last.AltScreen {
		io.WriteString(d.out, "\x1b[?1049l")
	} else {
		io.WriteString(d.out, d.clear())
	}
	io.WriteString(d.out, "\x1b[0m\x1b[<u\x1b[?2004l\x1b[?25h")
}

func (d *display) draw(v View, size WindowSizeMsg, transcript string) error {
	if !d.interactive {
		if transcript == "" {
			return nil
		}
		_, err := io.WriteString(d.out, ansi.Strip(transcript))
		return err
	}
	lines := strings.Split(v.Content, "\n")
	if len(lines) > size.Height {
		lines = lines[len(lines)-size.Height:]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, size.Width, "")
	}
	v.Content = strings.Join(lines, "\r\n")
	if v == d.last && transcript == "" {
		return nil
	}
	var b strings.Builder
	if d.last.AltScreen && !v.AltScreen {
		b.WriteString("\x1b[?1049l")
	} else {
		b.WriteString(d.clear())
	}
	if transcript != "" {
		b.WriteString(strings.ReplaceAll(transcript, "\n", "\r\n"))
	}
	if !d.last.AltScreen && v.AltScreen {
		b.WriteString("\x1b[?1049h\x1b[H")
	}
	b.WriteString(v.Content)
	d.last = v
	d.rows = len(lines)
	_, err := io.WriteString(d.out, b.String())
	return err
}
