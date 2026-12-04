//go:build windows

package store

// Windows has no POSIX group/other permission bits; Go reports 0666 for files
// written with any mode. Confidentiality there comes from the per-user profile
// ACL, so there is nothing to assert about mode bits.
const permBits = 0
