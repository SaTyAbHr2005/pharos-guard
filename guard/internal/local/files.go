package local

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	maxFileSize     = 1 << 20
	maxSettingsSize = 4 << 20
)

var (
	errNotAdmin = errors.New("somebody other than an administrator can change this folder. Remove it, or give it to the administrators, and try again")
	errOwner    = errors.New("it belongs to another account")
	errShared   = errors.New("other accounts have rights to it, and only the current user may")
)

// named adds the file's name to an error and drops the full path.
func named(path string, err error) error {
	if inPath, found := errors.AsType[*fs.PathError](err); found {
		err = inPath.Err
	} else if inLink, found := errors.AsType[*os.LinkError](err); found {
		err = inLink.Err
	}
	return fmt.Errorf("%s: %w", filepath.Base(path), err)
}

// create makes a file or folder that does not exist yet. It is made completely
// under a temporary name first, so nobody ever reads a half of it. When two
// starts do this at the same moment, the first one wins and the other one drops
// its copy.
func create(path string, make func(temporary string) error) error {
	if _, err := os.Lstat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return named(path, err)
	}
	temporary := path + ".tmp-" + rand.Text()
	err := make(temporary)
	if err == nil {
		err = retry(func() error {
			err := rename(temporary, path)
			if err != nil {
				if _, lost := os.Lstat(path); lost == nil {
					return nil
				}
			}
			return err
		})
	}
	if err = errors.Join(err, os.RemoveAll(temporary)); err != nil {
		return named(path, err)
	}
	return nil
}

// retry is for Windows, where a virus scanner or another reader can hold a file
// for a moment.
func retry(try func() error) (err error) {
	for range 20 {
		if err = try(); err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, errOwner) || errors.Is(err, errShared) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

func writeNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() { // opening a pipe would wait forever
		return nil, errors.New("not a plain file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return data, nil
}

func readPrivate(path string, limit int64) ([]byte, error) {
	if err := checkPrivate(path, 0); err != nil {
		return nil, err
	}
	return readFile(path, limit)
}

// checkPrivate refuses what another account made or can open, and every link,
// because a link can lead to a place with other rights. The kind is fs.ModeDir
// for a folder and 0 for a file.
func checkPrivate(path string, kind fs.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Type() != kind {
		return errors.New("it is a link, or not the right kind of file")
	}
	return checkRights(path, info)
}
