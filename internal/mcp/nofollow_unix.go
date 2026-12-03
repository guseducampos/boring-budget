//go:build unix

package mcp

import "syscall"

// openNoFollow makes OpenFile fail instead of following a symlink.
const openNoFollow = syscall.O_NOFOLLOW
