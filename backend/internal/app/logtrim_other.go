//go:build !darwin

package app

import "context"

// Only launchd writes stdout to a file nothing rotates; systemd uses journald.
func trimLaunchdLog(context.Context) {}
