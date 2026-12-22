//go:build linux || darwin || freebsd

package store

import "syscall"

// availableBytes returns the space in dir's file system that an unprivileged
// process can still use, which excludes blocks reserved for root.
func availableBytes(dir string) (int64, bool, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false, err
	}
	return int64(st.Bavail) * int64(st.Bsize), true, nil
}
