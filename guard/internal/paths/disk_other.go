//go:build !windows

package paths

import (
	"io/fs"
	"os"
	"strings"
)

func onDisk(_ string, parts []string) string { return "/" + strings.Join(parts, "/") }

func readLink(file string, info fs.FileInfo) (string, bool, error) {
	if info.Mode()&fs.ModeSymlink == 0 {
		return "", false, nil
	}
	target, err := os.Readlink(file)
	return target, true, err
}

// Only Windows has short names and drive letters.
func longNames(_ string, parts []string) ([]string, error) { return parts, nil }
func drive(string) (place, bool, error)                    { return place{}, false, nil }
