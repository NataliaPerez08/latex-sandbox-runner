//go:build !windows

package runner

import "syscall"

// openReadFlags opens the container's result read-only, without following
// symlinks and without blocking on FIFOs. The file lives in a directory the
// container can write to, so it is untrusted input.
const openReadFlags = syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
