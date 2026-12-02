//go:build unix

package config

import (
	"os"
	"syscall"
)

func preserveOwner(f *os.File, existing os.FileInfo) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	got, want := info.Sys().(*syscall.Stat_t), existing.Sys().(*syscall.Stat_t)
	if got.Uid == want.Uid && got.Gid == want.Gid {
		return nil
	}
	return f.Chown(int(want.Uid), int(want.Gid))
}
