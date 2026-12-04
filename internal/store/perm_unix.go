//go:build !windows

package store

// permBits are the permission bits that matter on POSIX: anything granting
// access to group or other. On Windows Go reports a synthetic 0666 for every
// file, so this check only makes sense elsewhere.
const permBits = 0o077
