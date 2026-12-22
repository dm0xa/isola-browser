package main

import (
	"io"
	"syscall"
)

// encoderPipeBytes is the most an unprivileged process may ask for. The default
// 64 KiB pipe moves one 1080p BGRA frame in about 120 hand-offs.
const encoderPipeBytes = 1 << 20

// growPipe enlarges ffmpeg's stdin pipe. Best effort: a refusal keeps the default size.
func growPipe(w io.Writer) {
	c, ok := w.(syscall.Conn)
	if !ok {
		return
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_, _, _ = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETPIPE_SZ, encoderPipeBytes)
	})
}
