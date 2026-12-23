package paths

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	longest       = 32768      // of a Windows path, in UTF-16 units
	nameSurrogate = 0x20000000 // the bit of a reparse tag that stands for another place
)

// The prefix keeps Windows from reading a name such as COM1 as a device.
func onDisk(root string, parts []string) string {
	return `\\?\` + root + `\` + strings.Join(parts, `\`)
}

// readLink also reads junctions, which filepath.EvalSymlinks leaves alone.
func readLink(file string, info fs.FileInfo) (string, bool, error) {
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
		return "", false, nil
	}
	name, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return "", false, err
	}
	var data windows.Win32finddata
	handle, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return "", false, err
	}
	if err := windows.FindClose(handle); err != nil {
		return "", false, err
	}
	// Files of a cloud drive have a tag too, but they are not links.
	if data.Reserved0&nameSurrogate == 0 {
		return "", false, nil
	}
	target, err := os.Readlink(file)
	return target, true, err
}

func longNames(root string, parts []string) ([]string, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	name, err := windows.UTF16PtrFromString(onDisk(root, parts))
	if err != nil {
		return nil, err
	}
	buffer := make([]uint16, longest)
	if _, err := windows.GetLongPathName(name, &buffer[0], longest); err != nil {
		return nil, err
	}
	long := strings.Split(strings.TrimPrefix(windows.UTF16ToString(buffer), onDisk(root, nil)), `\`)
	if len(long) != len(parts) {
		return nil, errShortName
	}
	return long, nil
}

// drive says whether a drive letter stands for another place.
func drive(root string) (place, bool, error) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return place{}, false, err
	}
	buffer := make([]uint16, longest)
	_, err = windows.QueryDosDevice(name, &buffer[0], longest)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return place{}, false, nil // no such drive, so nothing to follow
	}
	if err != nil {
		return place{}, false, diskError(err)
	}
	found, moved, err := deviceTarget(windows.UTF16ToString(buffer))
	if err != nil || moved {
		return found, moved, err
	}
	folder, err := windows.UTF16PtrFromString(root + `\`)
	if err != nil {
		return place{}, false, err
	}
	if windows.GetDriveType(folder) == windows.DRIVE_REMOTE {
		return place{}, false, errServer
	}
	return place{}, false, nil
}
