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
	"regexp"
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
	maxFolders     = 16   // in which a part of one command can run
	maxHashing     = 8    // actions at the same time. A stuck disk holds one of them
)

// hashTime is longer in tests, because a test machine can be very busy.
var hashTime = 700 * time.Millisecond

var hashing = make(chan struct{}, maxHashing)

// The reasons why an action has no hash. None of them names a file.
var (
	errHashTime    = errors.New("its files could not be read in time")
	errHashSize    = errors.New("it reads too many files, or too much")
	errHashPattern = errors.New("it names files with a pattern or a variable")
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
	found := naming{seen: map[string]int{}}
	if err := found.read(tool); err != nil {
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
	folders, err := h.foldersOf(folderOf(tool), found.folders)
	if err != nil {
		return err
	}
	// The analyser says nothing about a file that it only sees as an argument, such
	// as the settings in "tool -c x.yaml" or a module in "node -r ./x.js". Nobody
	// knows in which folder each command runs, so every one of them counts.
	for _, word := range found.words {
		for _, folder := range folders {
			if err := h.word(word, folder, changed); err != nil {
				return err
			}
		}
	}
	return nil
}

// foldersOf returns the folders in which a part of the command can run.
func (h *hasher) foldersOf(cwd string, targets []string) ([]string, error) {
	folders := []string{cwd}
	for _, target := range targets {
		for _, folder := range slices.Clone(folders) {
			place, err := paths.Clean(target, folder)
			if err != nil || !isLocal(place.Resolved) || slices.Contains(folders, place.Resolved) {
				continue
			}
			if info, err := os.Lstat(place.Resolved); err != nil || !info.IsDir() {
				continue
			}
			if folders = append(folders, place.Resolved); len(folders) > maxFolders {
				return nil, errHashSize
			}
		}
	}
	return folders, nil
}

// word adds the file or the folder that a word can name.
func (h *hasher) word(word fileWord, folder string, changed map[string]bool) error {
	if h.ctx.Err() != nil {
		return errHashTime
	}
	if runtime.GOOS == "windows" && namesStream(word.text, folder) {
		return errHashFile
	}
	names := []string{word.text}
	if runtime.GOOS == "windows" && !strings.Contains(word.text[strings.LastIndexAny(word.text, `/\`)+1:], ".") {
		for _, ending := range []string{".bat", ".cmd", ".com", ".exe", ".ps1"} { // cmd finds "deploy" like this
			names = append(names, word.text+ending)
		}
	}
	for _, name := range names {
		place, err := paths.Clean(name, folder)
		if err != nil || !isLocal(place.Resolved) || slices.ContainsFunc(place.Both(), func(form string) bool { return changed[form] }) {
			continue
		}
		info, err := os.Lstat(place.Resolved)
		if err != nil || !info.Mode().IsRegular() && (!info.IsDir() || !word.folder) {
			continue
		}
		if err := h.place(place.Resolved); err != nil {
			return err
		}
	}
	return nil
}

// namesStream finds "a.py:x". On Windows this is another text behind the same file,
// and the fixed spelling of a path does not show it.
func namesStream(word, folder string) bool {
	start := 0
	if len(word) > 2 && word[1] == ':' {
		start = 2 // the letter of a disk
	}
	name, _, ok := strings.Cut(word[start:], ":")
	if !ok || name == "" {
		return false
	}
	place, err := paths.Clean(word[:start]+name, folder)
	if err != nil || !isLocal(place.Resolved) {
		return false
	}
	_, err = os.Lstat(place.Resolved)
	return err == nil
}

// fileWord is a text in an input that can be the name of a file.
type fileWord struct {
	text   string
	folder bool // a folder with this name counts as well, with everything in it
}

// naming collects the texts of an input that can name a file.
type naming struct {
	words   []fileWord
	seen    map[string]int // the place in words
	folders []string       // where a part of the command goes first
}

func (n *naming) add(text string, folder bool) {
	text = strings.TrimPrefix(text, "file://")
	if text == "" || len(text) > maxInputPath {
		return
	}
	at, known := n.seen[text]
	if !known {
		at = len(n.words)
		n.seen[text], n.words = at, append(n.words, fileWord{text: text})
	}
	n.words[at].folder = n.words[at].folder || folder
}

// addArgument also looks behind "--data=", "@" and "-F".
func (n *naming) addArgument(text string, folder bool) {
	if len(text) == 2 && text[0] == '/' {
		folder = false // the option of "cmd /c", and not the whole disk
	}
	n.add(text, folder)
	if _, after, ok := strings.Cut(text, "="); ok {
		n.add(strings.Trim(after, `"'`), folder)
		n.add(strings.TrimPrefix(after, "@"), folder)
	}
	if _, after, ok := strings.Cut(text, "@"); ok {
		n.add(after, folder)
	}
	if strings.HasPrefix(text, "-") && len(text) > 2 {
		n.add(text[2:], folder)
	}
}

var (
	// These go to a folder, for the commands after them.
	goers = []string{"cd", "chdir", "pushd", "set-location", "push-location", "sl"}
	// These options do it for one command. "-c" is something else than "-C".
	goOptions = []string{"--prefix", "--cwd", "--chdir", "-workingdirectory"}
	// These name a folder that a command goes to, or whose files it uses.
	folderOptions = []string{"--directory", "--dir", "--project-directory"}
	// What stands in the arguments of these is a command again.
	runners = []string{"bash", "sh", "zsh", "dash", "ksh", "cmd", "powershell", "pwsh", "eval", "xargs", "wsl", "busybox"}
)

// read fills in what a tool can name. What a tool for files writes is no name.
func (n *naming) read(tool contracts.Tool) error {
	switch tool.Kind {
	case "file_write":
		return nil
	case "shell":
		if err := n.shell(tool); err != nil {
			return err
		}
	default:
		unplaced := false
		_ = eachString(tool.Input, func(text string) { // it was checked as strict JSON before
			n.add(text, true)
			unplaced = unplaced || tool.Cwd == nil && namesFile(text)
		})
		if unplaced {
			return errHashFile // nobody knows in which folder the tool looks for it
		}
	}
	if len(n.words) > maxFileWords {
		return errHashSize
	}
	return nil
}

var (
	fileEnding = regexp.MustCompile(`\.([A-Za-z][A-Za-z0-9]{0,4}|7z)$`)
	// These look like the name of a file and are none.
	noFile = regexp.MustCompile(`(?i)^(application|audio|font|image|multipart|text|video)/|\.(ai|app|at|ch|co|com|de|dev|edu|eu|example|fr|gov|in|info|io|net|nl|org|test|uk|us)$`)
)

// namesFile says whether a text in the input of a function or of an MCP tool seems
// to be the name of a file without its whole path. Such a tool has no known folder.
func namesFile(text string) bool {
	if len(text) > maxInputPath || strings.ContainsAny(text, "\r\n") || relative(text) == "" || noFile.MatchString(text) {
		return false
	}
	return fileEnding.MatchString(text) || strings.ContainsAny(text, `/\`) && !strings.ContainsAny(text, " \t")
}

func goesTo(option string) bool {
	return option == "-C" || slices.Contains(goOptions, strings.ToLower(option)) || slices.Contains(folderOptions, strings.ToLower(option))
}

func usesFolder(option string) bool { return slices.Contains(folderOptions, strings.ToLower(option)) }

func (n *naming) shell(tool contracts.Tool) error {
	text, read := readable(tool.Input), shell.Bash
	name := strings.ToLower(tool.Name)
	power := name == "powershell" || name == "pwsh"
	if power {
		read = shell.PowerShell
	}
	inside := false           // a command is in the arguments of another one
	commands, _ := read(text) // nobody can read some commands. Then the plain words have to do
	for _, command := range commands {
		words := slices.Clone(command.Words)
		for _, redirect := range command.Redirects {
			words = append(words, redirect.Target)
		}
		program := ""
		if len(words) > 0 {
			program = strings.ToLower(words[0].Text[strings.LastIndexAny(words[0].Text, `/\`)+1:])
			inside = inside || slices.Contains(runners, strings.TrimSuffix(program, ".exe"))
		}
		goes := slices.Contains(goers, program)
		if goes && len(words) == 1 {
			n.folders = append(n.folders, "~")
		}
		for i, word := range words {
			if word.Glob && strings.Trim(word.Text, "[?") != "" && !strings.Contains(word.Text, "://") {
				return errHashPattern
			}
			isPath := strings.ContainsAny(word.Text, `/\`) && !strings.Contains(word.Text, "://")
			target := i > 0 && (goes && !strings.HasPrefix(word.Text, "-") || goesTo(words[i-1].Text))
			if word.Dynamic && (isPath || target) || goes && word.Text == "-" {
				return errHashPattern // nobody knows yet which file this is
			}
			if option, folder, ok := strings.Cut(word.Text, "="); ok && goesTo(option) {
				n.folders = append(n.folders, folder)
				n.add(folder, usesFolder(option))
				continue
			}
			if target {
				n.folders = append(n.folders, word.Text)
				n.add(word.Text, usesFolder(words[i-1].Text))
				continue
			}
			n.addArgument(word.Text, true)
		}
	}
	// This also finds the names in a command inside a command.
	plain := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`=;|&<>(),", r) })
	for i, word := range plain {
		if power && len(word) > 2 && strings.HasPrefix("-stream", strings.ToLower(word)) {
			return errHashFile // another text behind the same file
		}
		if i > 0 && (slices.Contains(goers, strings.ToLower(plain[i-1])) || goesTo(plain[i-1])) {
			n.folders = append(n.folders, word)
			n.add(word, inside && usesFolder(plain[i-1]))
			continue
		}
		n.addArgument(word, inside)
	}
	return nil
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
