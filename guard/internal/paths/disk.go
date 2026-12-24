package paths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

// DiskTime is how long Pharos waits for the disk before it calls a path
// unreadable. It is longer in tests, because a test machine can be very busy.
var DiskTime = time.Second

const (
	maxLinks = 255
	maxStuck = 32 // each stuck call holds a thread of the system
)

var (
	errDisk  = errors.New("the disk did not answer in time")
	errLinks = errors.New("the path goes through too many links")

	lstat = os.Lstat // the tests put a slow or broken disk here
	stuck = make(chan struct{}, maxStuck)
)

// resolve follows links and short names on the disk, within a fixed time.
func resolve(p place) (place, error) {
	type answer struct {
		found place
		err   error
	}
	deadline := time.Now().Add(DiskTime)
	timer := time.NewTimer(DiskTime)
	defer timer.Stop()
	select {
	case stuck <- struct{}{}:
	case <-timer.C:
		return place{}, errDisk
	}
	done := make(chan answer, 1)
	go func() {
		defer func() { <-stuck }()
		found, err := followBoth(p, deadline)
		done <- answer{found, err}
	}()
	select {
	case a := <-done:
		return a.found, a.err
	case <-timer.C:
		return place{}, errDisk
	}
}

// followBoth reads "link/.." in both ways that programs use: the folder above
// the target of the link, and the folder that holds the link.
func followBoth(p place, deadline time.Time) (place, error) {
	found, err := follow(p, 0, deadline)
	if err != nil || !slices.Contains(p.parts, "..") {
		return found, err
	}
	other, err := follow(place{p.root, lexical(p.parts)}, 0, deadline)
	if err != nil {
		return place{}, err
	}
	if other.text() != found.text() {
		return place{}, errAmbiguous
	}
	return found, nil
}

func follow(p place, links int, deadline time.Time) (place, error) {
	if links > maxLinks || len(p.parts) > maxPoints {
		return place{}, errLinks
	}
	if !p.network() {
		other, moved, err := drive(p.root)
		if err != nil {
			return place{}, err
		}
		if moved {
			other.parts = slices.Concat(other.parts, p.parts)
			return follow(other, links+1, deadline)
		}
	}
	// A look at a network path would contact its server.
	if p.network() {
		p.parts = lexical(p.parts)
		if p.hasShortName(0) {
			return place{}, errShortName
		}
		return p, nil
	}
	var done []string
	known := 0 // how many of the parts exist
	for i, part := range p.parts {
		if part == ".." {
			done = done[:max(len(done)-1, 0)]
			known = min(known, len(done))
			continue
		}
		done = append(done, part)
		if known < len(done)-1 {
			continue
		}
		if time.Now().After(deadline) {
			return place{}, errDisk
		}
		file := onDisk(p.root, done)
		info, err := lstat(file)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return place{}, diskError(err)
		}
		known = len(done)
		target, linked, err := readLink(file, info)
		if err != nil {
			return place{}, diskError(err)
		}
		if !linked {
			continue
		}
		next, err := linkTarget(target, place{p.root, done[:len(done)-1]})
		if err != nil {
			return place{}, err
		}
		next.parts = slices.Concat(next.parts, p.parts[i+1:])
		if next.ofProcess() {
			return place{}, errAmbiguous
		}
		return follow(next, links+1, deadline)
	}
	long, err := longNames(p.root, done[:known])
	if err != nil {
		return place{}, diskError(err)
	}
	found := place{p.root, slices.Concat(long, done[known:])}
	if found.hasShortName(known) {
		return place{}, errShortName
	}
	return found, nil
}

func linkTarget(target string, folder place) (place, error) {
	if !allowed(target) {
		return place{}, errText
	}
	if onWindows {
		return windowsPlace(target, &folder, false)
	}
	return posixPlace(target, &folder)
}

// deviceTarget reads what Windows keeps for a drive letter. subst and mapped
// network drives give a second name to a folder that a rule may be about.
func deviceTarget(device string) (place, bool, error) {
	if rest, ok := strings.CutPrefix(device, `\??\`); ok {
		found, err := windowsPlace(`\\?\`+rest, nil, false)
		return found, true, err
	}
	// \Device\LanmanRedirector\;Z:0000000000012345\server\share
	if at := strings.LastIndex(device, `\;`); at >= 0 {
		_, rest, _ := strings.Cut(device[at+2:], `\`)
		found, err := networkPlace(strings.ReplaceAll(rest, `\`, "/"))
		return found, true, err
	}
	return place{}, false, nil
}

// diskError keeps the reason and drops the path that Go puts in its errors.
func diskError(err error) error {
	var withPath *fs.PathError
	if errors.As(err, &withPath) {
		err = withPath.Err
	}
	return fmt.Errorf("look at the path on the disk: %w", err)
}
