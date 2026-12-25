//go:build linux && !arm && !amd64 && !arm64

package main

const sysRenameat2 = 0 // unknown here: deploy falls back to two renames
