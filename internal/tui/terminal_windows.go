package tui

import (
	"context"

	"golang.org/x/sys/windows"
)

func enableOutput(fd int) (func(), error) {
	h := windows.Handle(fd)
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, err
	}
	err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	return func() { windows.SetConsoleMode(h, mode) }, err
}

func waitInput(ctx context.Context, fd int) error {
	for ctx.Err() == nil {
		status, err := windows.WaitForSingleObject(windows.Handle(fd), 100)
		if err != nil || status == windows.WAIT_OBJECT_0 {
			return err
		}
	}
	return ctx.Err()
}
