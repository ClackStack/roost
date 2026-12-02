//go:build unix

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSavePreservesInstalledConfigMetadata(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "etc", "roost.toml")
	cfg := Default()
	cfg.Collections = []Collection{{Name: "docs", Path: filepath.Join(dir, "docs")}}
	if err := Save(path, &cfg); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid, gid = 65534, 65534
	} else if groups, err := os.Getgroups(); err == nil {
		for _, group := range groups {
			if group != gid {
				gid = group
				break
			}
		}
	}
	if err := os.Chown(path, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(filepath.Dir(path), alias); err != nil {
		t.Fatal(err)
	}
	cfg.Server.Listen = "127.0.0.1:9999"
	if err := save(filepath.Join(alias, "roost.toml"), &cfg, path); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Fatal("installed config was edited in place, not replaced atomically")
	}
	owner := after.Sys().(*syscall.Stat_t)
	if after.Mode().Perm() != 0o640 || int(owner.Uid) != uid || int(owner.Gid) != gid {
		t.Fatalf("metadata after save = %o %d:%d, want 640 %d:%d", after.Mode().Perm(), owner.Uid, owner.Gid, uid, gid)
	}
	updated, err := Load(path)
	if err != nil || updated.Server.Listen != cfg.Server.Listen {
		t.Fatalf("Load after save = %+v, %v", updated, err)
	}
}
