//go:build unix

package local

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRealRights(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		want := fs.FileMode(0o600)
		if entry.IsDir() {
			want = fs.ModeDir | 0o700
		}
		if info.Mode() != want {
			t.Errorf("%s has the rights %v, want %v", entry.Name(), info.Mode(), want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSharedFolder(t *testing.T) {
	t.Parallel()
	for _, mode := range []fs.FileMode{0o701, 0o710, 0o740, 0o777} {
		folder := open(t).Folder
		if err := os.Chmod(folder, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(folder); err == nil {
			t.Errorf("Read accepted a folder with %o", mode)
		}
		if info, err := os.Lstat(folder); err != nil || info.Mode().Perm() != mode {
			t.Error("Read changed the rights")
		}
		if _, err := Open(folder); err != nil {
			t.Errorf("Open did not repair a folder with %o: %v", mode, err)
		}
		if info, err := os.Lstat(folder); err != nil || info.Mode().Perm() != 0o700 {
			t.Error("the folder is still open to others")
		}
	}
}

func TestSharedFiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"settings.json", "token", "device", "keys", "policies", "policies/base.allow.cedar"} {
		for _, mode := range []fs.FileMode{0o604, 0o620, 0o644, 0o701} {
			folder := open(t).Folder
			path := filepath.Join(folder, name)
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			// Without this, the temporary folder cannot be removed after the test.
			t.Cleanup(func() { os.Chmod(path, 0o700) })
			refused(t, folder, filepath.Base(name)+": other accounts have rights")
		}
	}
}

func TestOtherOwner(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file to another account")
	}
	for _, name := range []string{"", "settings.json", "token", "device", "keys", "policies", "policies/base.allow.cedar"} {
		folder := open(t).Folder
		path := filepath.Join(folder, name)
		if err := os.Chown(path, 65534, -1); err != nil {
			t.Fatal(err)
		}
		refused(t, folder, filepath.Base(path)+": it belongs to another account")
	}
}

func TestPipeDoesNotWait(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	for _, name := range []string{"token", "policies/pipe.cedar"} {
		path := filepath.Join(folder, name)
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, folder, "token: ")
	if _, err := ReadPolicies(filepath.Join(folder, "policies")); err == nil {
		t.Error("a pipe was read as a policy")
	}
}

func TestMoreAfterTheKeys(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	path := filepath.Join(folder, "keys")
	write(t, path, read(t, path)+"x")
	refused(t, folder, "keys: damaged: the keys have the wrong length")
}
