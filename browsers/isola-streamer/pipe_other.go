//go:build !linux

package main

import "io"

// growPipe: pipe sizes are only adjustable on Linux, where the sandbox runs.
func growPipe(io.Writer) {}
