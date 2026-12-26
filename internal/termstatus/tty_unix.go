//go:build !windows

package termstatus

import (
	"context"
	"net"
	"os"
	"syscall"
)

func openControllingTTY() (*os.File, error) {
	return os.OpenFile("/dev/tty", os.O_WRONLY|syscall.O_NOCTTY, 0)
}

func defaultDialSocket(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}
