//go:build !unix

package mcp

// openNoFollow is unavailable on this platform; the Lstat check still
// refuses existing symlinks.
const openNoFollow = 0
