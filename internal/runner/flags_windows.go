//go:build windows

package runner

// The Windows host is documented for editing only: builds, tests and Podman
// run in WSL2/Linux (see README). O_NOFOLLOW/O_NONBLOCK do not exist here, so
// this keeps the package compiling for editor tooling; there is no rootless
// Podman runtime on the host anyway.
const openReadFlags = 0
