package elevate

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/quailyquaily/mistermorph/internal/userwait"
)

// UACWait tracks the interactive UAC prompt phase of an elevated PowerShell invocation so
// userwait covers only Start-Process -Verb RunAs (and never $p.WaitForExit() while the
// elevated command itself runs).
type UACWait struct {
	listener net.Listener
	port     int
	token    string
	ctx      context.Context
	deadline time.Time

	mu        sync.Mutex
	endWait   func()
	stopTimer *time.Timer
	conns     map[net.Conn]struct{}
	closed    bool

	endOnce sync.Once
	wg      sync.WaitGroup
}

// BeginUACWait starts a local loopback listener that RunAsScriptWithUACWait signals right
// before and right after Start-Process -Verb RunAs.
func BeginUACWait(ctx context.Context, deadline time.Time) (*UACWait, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for UAC wait signal: %w", err)
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return nil, fmt.Errorf("unexpected UAC wait listener address %T", listener.Addr())
	}
	var rawToken [32]byte
	if _, err := rand.Read(rawToken[:]); err != nil {
		_ = listener.Close()
		return nil, err
	}
	w := &UACWait{
		listener: listener,
		port:     tcpAddr.Port,
		token:    hex.EncodeToString(rawToken[:]),
		ctx:      ctx,
		deadline: deadline,
		conns:    make(map[net.Conn]struct{}),
	}
	w.wg.Add(1)
	go w.serve()
	return w, nil
}

func (w *UACWait) serve() {
	defer w.wg.Done()
	for {
		conn, err := w.listener.Accept()
		if err != nil {
			return
		}
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			_ = conn.Close()
			return
		}
		w.conns[conn] = struct{}{}
		w.mu.Unlock()

		w.wg.Add(1)
		go func(c net.Conn) {
			defer w.wg.Done()
			defer func() {
				_ = c.Close()
				w.mu.Lock()
				delete(w.conns, c)
				w.mu.Unlock()
			}()
			w.handleConn(c)
		}(conn)
	}
}

func (w *UACWait) handleConn(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(helperHandshakeTimeout))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	presented := strings.TrimRight(line, "\r\n")
	if subtle.ConstantTimeCompare([]byte(presented), []byte(w.token)) != 1 {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	w.beginWait()
	if _, err := conn.Write([]byte("ok\n")); err != nil {
		w.finishCurrentWait()
		return
	}

	// Wait until Start-Process -Verb RunAs returns (or throws on cancel/failure),
	// at which point the outer script sends "done\n" before calling $p.WaitForExit().
	_, _ = reader.ReadString('\n')
	w.finishCurrentWait()
	_, _ = conn.Write([]byte("ok\n"))
}

func (w *UACWait) beginWait() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.endWait != nil {
		return
	}
	if !w.deadline.IsZero() {
		rem := time.Until(w.deadline)
		if rem <= 0 {
			return
		}
		w.endWait = userwait.Begin(w.ctx)
		w.stopTimer = time.AfterFunc(rem, w.finishCurrentWait)
		return
	}
	w.endWait = userwait.Begin(w.ctx)
}

func (w *UACWait) finishCurrentWait() {
	w.mu.Lock()
	stopTimer := w.stopTimer
	w.stopTimer = nil
	end := w.endWait
	w.endWait = nil
	w.mu.Unlock()

	if stopTimer != nil {
		stopTimer.Stop()
	}
	if end != nil {
		end()
	}
}

// End closes the loopback listener and ends any open user-wait interval.
func (w *UACWait) End() {
	if w == nil {
		return
	}
	w.endOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		conns := make([]net.Conn, 0, len(w.conns))
		for c := range w.conns {
			conns = append(conns, c)
		}
		w.mu.Unlock()

		_ = w.listener.Close()
		for _, c := range conns {
			_ = c.Close()
		}
		w.wg.Wait()
		w.finishCurrentWait()
	})
}

// RunAsScript is the PowerShell the powershell tool runs for an elevated command on Windows. A
// process started with -Verb RunAs (which shows the UAC prompt) cannot write to its caller's pipes,
// so the elevated powershell runs command in cwd with every output stream written to outPath, and
// this script prints that file, removes it, and exits with the elevated process's exit code.
// Declining the UAC prompt makes Start-Process fail with ERROR_CANCELLED (1223); the script then
// writes DeclinedMarker to stderr.
//
// The inner script travels Base64-encoded (-EncodedCommand), so no quoting reaches the command; the
// paths are single-quoted PowerShell literals.
func RunAsScript(command, cwd, outPath string) string {
	return RunAsScriptWithUACWait(command, cwd, outPath, nil)
}

// RunAsScriptWithUACWait builds the elevated PowerShell wrapper script and, when wait is non-nil,
// brackets only the Start-Process -Verb RunAs call (the UAC prompt) in a userwait handshake before
// waiting for the elevated process to finish with $p.WaitForExit().
// The outer script contains no double quotes so Windows command-line quoting cannot mangle it.
func RunAsScriptWithUACWait(command, cwd, outPath string, wait *UACWait) string {
	var inner strings.Builder
	inner.WriteString("$ErrorActionPreference = 'Continue'\n")
	inner.WriteString("$out = " + psQuote(outPath) + "\n")
	inner.WriteString("$code = 0\n")
	inner.WriteString("try {\n")
	if strings.TrimSpace(cwd) != "" {
		inner.WriteString("  Set-Location -LiteralPath " + psQuote(cwd) + "\n")
	}
	inner.WriteString("  $Error.Clear()\n")
	inner.WriteString("  $global:LASTEXITCODE = $null\n")
	inner.WriteString("  & {\n" + command + "\n} *>&1 | Out-File -LiteralPath $out -Encoding utf8 -Width 4096\n")
	inner.WriteString("  if ($LASTEXITCODE -is [int]) { $code = $LASTEXITCODE } elseif ($Error.Count -gt 0) { $code = 1 }\n")
	inner.WriteString("} catch {\n")
	inner.WriteString("  $_ | Out-File -LiteralPath $out -Encoding utf8 -Append -Width 4096\n")
	inner.WriteString("  $code = 1\n")
	inner.WriteString("}\n")
	inner.WriteString("exit $code\n")

	encodedInner := EncodeCommand(inner.String())

	var outer strings.Builder
	outer.WriteString("$out = " + psQuote(outPath) + "\n")
	if wait == nil {
		outer.WriteString("try {\n")
		outer.WriteString("  $p = Start-Process -FilePath 'powershell.exe' -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ErrorAction Stop -ArgumentList @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', '" + encodedInner + "')\n")
		outer.WriteString("} catch {\n")
		appendRunAsCatch(&outer)
		outer.WriteString("}\n")
	} else {
		outer.WriteString("$p = $null\n")
		outer.WriteString("$mmConn = $null\n")
		outer.WriteString("$mmWriter = $null\n")
		outer.WriteString("$mmReader = $null\n")
		outer.WriteString("try {\n")
		outer.WriteString("  try {\n")
		outer.WriteString("    $mmConn = New-Object System.Net.Sockets.TcpClient('127.0.0.1', " + strconv.Itoa(wait.port) + ")\n")
		outer.WriteString("    $mmStream = $mmConn.GetStream()\n")
		outer.WriteString("    $mmEnc = New-Object System.Text.UTF8Encoding($false)\n")
		outer.WriteString("    $mmWriter = New-Object System.IO.StreamWriter($mmStream, $mmEnc)\n")
		outer.WriteString("    $mmWriter.AutoFlush = $true\n")
		outer.WriteString("    $mmReader = New-Object System.IO.StreamReader($mmStream, $mmEnc)\n")
		outer.WriteString("    $mmWriter.WriteLine(" + psQuote(wait.token) + ")\n")
		outer.WriteString("    [void]$mmReader.ReadLine()\n")
		outer.WriteString("  } catch {}\n")
		outer.WriteString("  try {\n")
		outer.WriteString("    $p = Start-Process -FilePath 'powershell.exe' -Verb RunAs -WindowStyle Hidden -PassThru -ErrorAction Stop -ArgumentList @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', '" + encodedInner + "')\n")
		outer.WriteString("  } finally {\n")
		outer.WriteString("    if ($mmWriter -ne $null) {\n")
		outer.WriteString("      try {\n")
		outer.WriteString("        $mmWriter.WriteLine('done')\n")
		outer.WriteString("        [void]$mmReader.ReadLine()\n")
		outer.WriteString("      } catch {}\n")
		outer.WriteString("    }\n")
		outer.WriteString("    if ($mmConn -ne $null) { try { $mmConn.Close() } catch {} }\n")
		outer.WriteString("  }\n")
		outer.WriteString("} catch {\n")
		appendRunAsCatch(&outer)
		outer.WriteString("}\n")
		outer.WriteString("$p.WaitForExit()\n")
	}
	outer.WriteString("if (Test-Path -LiteralPath $out) {\n")
	outer.WriteString("  Get-Content -LiteralPath $out -Raw -Encoding UTF8\n")
	outer.WriteString("  Remove-Item -LiteralPath $out -Force -ErrorAction SilentlyContinue\n")
	outer.WriteString("}\n")
	outer.WriteString("exit $p.ExitCode\n")
	return outer.String()
}

func appendRunAsCatch(outer *strings.Builder) {
	outer.WriteString("  $e = $_.Exception\n")
	outer.WriteString("  $native = if ($e.InnerException) { $e.InnerException.NativeErrorCode } else { $e.NativeErrorCode }\n")
	outer.WriteString("  if ($native -eq 1223 -or $e.Message -match 'cancel') {\n")
	outer.WriteString("    [Console]::Error.WriteLine(" + psQuote(DeclinedMarker) + ")\n")
	outer.WriteString("  } else {\n")
	outer.WriteString("    [Console]::Error.WriteLine('mistermorph: could not start the elevated command: ' + $e.Message)\n")
	outer.WriteString("  }\n")
	outer.WriteString("  exit 1\n")
}

// EncodeCommand is a script in the form powershell's -EncodedCommand takes: UTF-16LE, Base64.
func EncodeCommand(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 0, len(units)*2)
	for _, unit := range units {
		raw = append(raw, byte(unit), byte(unit>>8))
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// psQuote is s as a single-quoted PowerShell string literal.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
