//go:build unix

package local

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const protection = "file"

func makeFolder(path string) error { return os.Mkdir(path, 0o700) }

func makePrivate(folder string) error { return os.Chmod(folder, 0o700) }

func checkRights(_ string, info fs.FileInfo) error {
	stat, known := info.Sys().(*syscall.Stat_t)
	if !known || int64(stat.Uid) != int64(os.Geteuid()) {
		return errOwner
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errShared
	}
	return nil
}

// OnlyAdmins says whether only an administrator can change a program, or put
// another one in its place.
func OnlyAdmins(program string) bool {
	path, err := filepath.EvalSymlinks(program)
	if err != nil || !filepath.IsAbs(path) {
		return false
	}
	for {
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		stat, known := info.Sys().(*syscall.Stat_t)
		if !known || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return false
		}
		if filepath.Dir(path) == path {
			return true
		}
		path = filepath.Dir(path)
	}
}

// rename never replaces anything. Renaming a file would, so a file gets a second
// name first. A folder cannot have two names, but it only ever replaces an empty one.
func rename(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if info.IsDir() {
		// Without this, a power cut could leave the final name with fewer files.
		folder, err := os.Open(from)
		if err != nil {
			return err
		}
		if err := errors.Join(folder.Sync(), folder.Close()); err != nil {
			return err
		}
		return os.Rename(from, to)
	}
	if err := os.Link(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}

// Here the rights of the file are the only protection of the keys.
func protect(keys []byte) ([]byte, error) { return keys, nil }

func unprotect(sealed []byte) ([]byte, error) { return sealed, nil }
