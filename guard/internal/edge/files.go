package edge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/shell"
)

const (
	maxHashedFiles = 2000
	maxHashedBytes = 64 << 20
	maxWalked      = 5000 // files and folders in one folder
	maxFileWords   = 2000 // different texts in one input that can name a file
	maxHashing     = 8    // actions at the same time. A stuck disk holds one of them
)

// hashTime is longer in tests, because a test machine can be very busy.
var hashTime = 700 * time.Millisecond

var hashing = make(chan struct{}, maxHashing)

// The reasons why an action has no hash. None of them names a file.
var (
	errHashTime    = errors.New("its files could not be read in time")
	errHashSize    = errors.New("it reads too many files, or too much")
	errHashPattern = errors.New("it names files with a pattern")
	errHashFile    = errors.New("a file is missing, or is no plain file that can be read")
	errHashChanged = errors.New("a file changed while it was read")
	errHashOwn     = errors.New("it reads the folder of Pharos")
)

// filesOf returns the hash of every file that an action reads or runs, by its
// resolved path. An error means that the action cannot be approved.
func (e *Edge) filesOf(ctx context.Context, tool contracts.Tool, effects []contracts.Effect) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, hashTime)
	defer cancel()
	select {
	case hashing <- struct{}{}:
	case <-ctx.Done():
		return nil, errHashTime
	}
	type result struct {
		files map[string]string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-hashing }()
		h := hasher{ctx: ctx, own: e.own, files: map[string]string{}}
		err := h.action(tool, effects)
		done <- result{h.files, err}
	}()
	select {
	case one := <-done:
		return one.files, one.err
	case <-ctx.Done(): // the disk does not answer
		return nil, errHashTime
	}
}

// readPlaces returns the paths that the effects read or run.
func readPlaces(effects []contracts.Effect) []string {
	var places []string
	for _, effect := range effects {
		if (effect.Type == "read" || effect.Type == "execute") && effect.Target.Kind == "path" {
			places = append(places, effect.Target.Value)
		}
	}
	return union(places, nil)
}

// hasher is used by one goroutine.
type hasher struct {
	ctx   context.Context
	own   protection
	files map[string]string
	bytes int64
}

func (h *hasher) action(tool contracts.Tool, effects []contracts.Effect) error {
	words, err := fileWords(tool)
	if err != nil {
		return err
	}
	reads := readPlaces(effects)
	for _, place := range reads {
		if err := h.place(place); err != nil {
			return err
		}
	}
	changed := map[string]bool{} // what the action only writes or deletes
	for _, effect := range effects {
		if place := effect.Target.Value; effect.Target.Kind == "path" && !slices.Contains(reads, place) {
			changed[place] = true
		}
	}
	// The analyser says nothing about a plain file that it only sees as an argument,
	// such as the settings in "tool -c x.yaml" or a module in "node -r ./x.js".
	cwd := folderOf(tool)
	for _, word := range words {
		if h.ctx.Err() != nil {
			return errHashTime
		}
		place, err := paths.Clean(word, cwd)
		if err != nil || slices.ContainsFunc(place.Both(), func(form string) bool { return changed[form] }) {
			continue
		}
		file := place.Resolved
		if !isLocal(file) {
			continue
		}
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := h.place(file); err != nil {
			return err
		}
	}
	return nil
}

// fileWords returns the texts of an input that can be the name of a file. What a
// tool for files writes is no such text.
func fileWords(tool contracts.Tool) ([]string, error) {
	var found []string
	seen := map[string]bool{}
	add := func(word string) {
		word = strings.TrimPrefix(word, "file://")
		if word != "" && len(word) <= maxInputPath && !seen[word] {
			seen[word] = true
			found = append(found, word)
		}
	}
	switch tool.Kind {
	case "file_write":
		return nil, nil
	case "shell":
		text, read := readable(tool.Input), shell.Bash
		if name := strings.ToLower(tool.Name); name == "powershell" || name == "pwsh" {
			read = shell.PowerShell
		}
		commands, _ := read(text) // nobody can read some commands. Then the plain words have to do
		for _, command := range commands {
			words := command.Words
			for _, redirect := range command.Redirects {
				words = append(slices.Clone(words), redirect.Target)
			}
			for _, word := range words {
				if word.Glob && strings.Trim(word.Text, "[?") != "" && !strings.Contains(word.Text, "://") {
					return nil, errHashPattern
				}
				add(word.Text)
			}
		}
		// This also finds the names in a command inside a command.
		for _, word := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`=;|&<>(),", r) }) {
			add(word)
			if _, after, ok := strings.Cut(word, "@"); ok { // --data=@file
				add(after)
			}
			if strings.HasPrefix(word, "-") && len(word) > 2 { // -Ffile
				add(word[2:])
			}
		}
	default:
		_ = eachString(tool.Input, add) // it was checked as strict JSON before
	}
	if len(found) > maxFileWords {
		return nil, errHashSize
	}
	return found, nil
}

// isLocal says whether a path in the fixed spelling is on a disk of this machine.
func isLocal(place string) bool {
	return !strings.HasPrefix(place, "//") && filepath.IsAbs(filepath.FromSlash(place))
}

// place adds a file, or every file in a folder.
func (h *hasher) place(text string) error {
	place, err := paths.Clean(text, "")
	if err != nil || !isLocal(place.Resolved) {
		return errHashFile
	}
	if slices.ContainsFunc(place.Both(), func(form string) bool {
		return slices.ContainsFunc(h.own.Folder, func(mine string) bool { return paths.Inside(mine, form) || paths.Inside(form, mine) })
	}) {
		return errHashOwn
	}
	info, err := os.Lstat(place.Resolved)
	switch {
	case err != nil:
		return errHashFile
	case info.IsDir():
		return h.folder(place.Resolved)
	}
	return h.file(place)
}

func (h *hasher) folder(folder string) error {
	count := 0
	names := map[string]bool{}
	return filepath.WalkDir(folder, func(name string, entry fs.DirEntry, err error) error {
		if h.ctx.Err() != nil {
			return errHashTime
		}
		if count++; count > maxWalked {
			return errHashSize
		}
		switch {
		case err != nil:
			return errHashFile
		case entry.IsDir():
			return nil
		case !entry.Type().IsRegular(): // a link, a pipe or a device
			return errHashFile
		}
		place, err := paths.Clean(name, "")
		// Two names can have one spelling, where a folder knows upper and lower case.
		if err != nil || names[place.Resolved] {
			return errHashFile
		}
		names[place.Resolved] = true
		return h.file(place)
	})
}

// file adds one file. It looks at the path before and after, so that a link
// cannot show it something else.
func (h *hasher) file(place paths.Path) error {
	name := place.Resolved
	if h.files[name] != "" {
		return nil
	}
	if len(h.files) == maxHashedFiles {
		return errHashSize
	}
	// Opening a pipe or a device could already do something, or wait forever.
	before, err := os.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return errHashFile
	}
	flags := os.O_RDONLY
	if runtime.GOOS != "windows" {
		flags |= syscall.O_NONBLOCK // a pipe that took the place just now
	}
	file, err := os.OpenFile(name, flags, 0)
	if err != nil {
		return errHashFile
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return errHashChanged
	}
	sum, buffer := sha256.New(), make([]byte, 128<<10)
	size := int64(0)
	for {
		if h.ctx.Err() != nil {
			return errHashTime
		}
		n, err := file.Read(buffer)
		sum.Write(buffer[:n])
		size += int64(n)
		if h.bytes += int64(n); h.bytes > maxHashedBytes {
			return errHashSize
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errHashFile
		}
	}
	ended, err := file.Stat()
	if err != nil || ended.Size() != size || !ended.ModTime().Equal(opened.ModTime()) {
		return errHashChanged
	}
	after, err := os.Lstat(name)
	if err != nil || !os.SameFile(after, opened) {
		return errHashChanged
	}
	if again, err := paths.Clean(place.Written, ""); err != nil || again.Resolved != name {
		return errHashChanged
	}
	h.files[name] = fmt.Sprintf("sha256:%x", sum.Sum(nil))
	return nil
}
