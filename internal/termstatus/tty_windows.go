//go:build windows

package termstatus

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

func openControllingTTY() (*os.File, error) {
	return os.OpenFile("CONOUT$", os.O_WRONLY, 0)
}

func defaultDialSocket(ctx context.Context, network, address string) (net.Conn, error) {
	if strings.HasPrefix(address, `\\.\pipe\`) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(address, os.O_RDWR, 0)
		if err != nil {
			return nil, err
		}
		return &pipeFileConn{f: f, addr: pipeAddr(address)}, nil
	}
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

type pipeAddr string

func (pipeAddr) Network() string  { return "pipe" }
func (a pipeAddr) String() string { return string(a) }

type pipeFileConn struct {
	f    *os.File
	addr pipeAddr
}

func (c *pipeFileConn) Read(b []byte) (int, error)         { return c.f.Read(b) }
func (c *pipeFileConn) Write(b []byte) (int, error)        { return c.f.Write(b) }
func (c *pipeFileConn) Close() error                       { return c.f.Close() }
func (c *pipeFileConn) LocalAddr() net.Addr                { return c.addr }
func (c *pipeFileConn) RemoteAddr() net.Addr               { return c.addr }
func (c *pipeFileConn) SetDeadline(t time.Time) error      { return c.f.SetDeadline(t) }
func (c *pipeFileConn) SetReadDeadline(t time.Time) error  { return c.f.SetReadDeadline(t) }
func (c *pipeFileConn) SetWriteDeadline(t time.Time) error { return c.f.SetWriteDeadline(t) }
