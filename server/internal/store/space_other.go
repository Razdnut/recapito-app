//go:build !(linux || darwin || freebsd)

package store

// availableBytes is not read on this platform, so CheckWritable checks only the lock.
func availableBytes(string) (int64, bool, error) { return 0, false, nil }
