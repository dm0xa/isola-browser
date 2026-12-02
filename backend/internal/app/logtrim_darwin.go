//go:build darwin

package app

import (
	"context"
	"io"
	"os"
	"syscall"
	"time"
	"unsafe"

	"github.com/rs/zerolog/log"
)

// logTrimMax caps the log file launchd writes stdout to (StandardOutPath).
// launchd never rotates it; one install reached 191 MB. Vars for tests.
var (
	logTrimMax   int64 = 50 << 20
	logTrimEvery       = time.Minute
)

// trimLaunchdLog keeps stdout's file under logTrimMax by copying it to
// <file>.1 and truncating it. Only for a regular file opened O_APPEND (launchd
// opens it that way), so the writer continues at the new end of the file.
func trimLaunchdLog(ctx context.Context) {
	path, ok := appendModeFilePath(os.Stdout)
	if !ok {
		return
	}
	t := time.NewTicker(logTrimEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := trimLogFile(os.Stdout, path, logTrimMax); err != nil {
				log.Warn().Err(err).Str("path", path).Msg("log trim")
			}
		}
	}
}

func appendModeFilePath(f *os.File) (string, bool) {
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETFL, 0)
	if errno != 0 || flags&syscall.O_APPEND == 0 {
		return "", false
	}
	var buf [1024]byte // MAXPATHLEN
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", false
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(buf[:n]), n > 0
}

func trimLogFile(f *os.File, path string, max int64) error {
	fi, err := f.Stat()
	if err != nil || fi.Size() <= max {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path+".1", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return f.Truncate(0)
}
