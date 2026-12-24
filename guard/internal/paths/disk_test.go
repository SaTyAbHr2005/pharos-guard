package paths

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// tree makes hr/sub and hr/pay.csv in a new folder and gives its real name.
func tree(t *testing.T) (string, string) {
	t.Helper()
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "hr", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "hr", "pay.csv"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	real, err := Clean(folder, "")
	if err != nil {
		t.Fatal(err)
	}
	return folder, real.Resolved
}

// link makes a symbolic link. Windows allows that only to some users, but it
// allows junctions to everybody.
func link(t *testing.T, target, name string) {
	t.Helper()
	err := os.Symlink(target, name)
	if err != nil && onWindows && !strings.HasPrefix(target, `\\`) {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(name), target)
		}
		err = exec.Command("cmd", "/c", "mklink", "/J", name, target).Run()
	}
	if err != nil {
		t.Skipf("this system does not allow links here: %v", err)
	}
}

func TestLinks(t *testing.T) {
	folder, real := tree(t)
	link(t, filepath.Join(folder, "hr"), filepath.Join(folder, "Absolute"))
	link(t, filepath.Join("hr", "sub"), filepath.Join(folder, "relative"))
	link(t, "Absolute", filepath.Join(folder, "second"))
	link(t, "round", filepath.Join(folder, "round"))
	link(t, "gone", filepath.Join(folder, "dangling"))

	cases := []struct{ name, written, want string }{
		{"absolute target", "Absolute/pay.csv", "/hr/pay.csv"},
		{"relative target", "relative", "/hr/sub"},
		{"link to a link", "second/pay.csv", "/hr/pay.csv"},
		{"file that does not exist", "second/new/x.csv", "/hr/new/x.csv"},
		{"target that does not exist", "dangling/x", "/gone/x"},
		{"missing folder and back", "missing/../second/pay.csv", "/hr/pay.csv"},
		{"no link", "hr/pay.csv", "/hr/pay.csv"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Clean(c.written, folder)
			if err != nil || got.Resolved != real+c.want {
				t.Fatalf("got %q and %v, want %q", got.Resolved, err, real+c.want)
			}
		})
	}
	// On a busy machine the time limit can come first. Both refuse the path.
	if _, err := Clean("round/x", folder); !errors.Is(err, errLinks) && !errors.Is(err, errDisk) {
		t.Errorf("a link to itself: got %v, want %v", err, errLinks)
	}
	// The system reads this as hr/pay.csv, the text alone as pay.csv.
	if _, err := Clean("relative/../pay.csv", folder); err == nil {
		t.Error("a path with two readings was resolved")
	}
}

func withDisk(t *testing.T, look func(string) (os.FileInfo, error)) {
	t.Helper()
	before := lstat
	lstat = look
	t.Cleanup(func() {
		for len(stuck) > 0 {
			time.Sleep(time.Millisecond)
		}
		lstat = before
	})
}

func nativePath() string {
	if onWindows {
		return "C:/hr/pay.csv"
	}
	return "/hr/pay.csv"
}

func TestNoAccess(t *testing.T) {
	withDisk(t, func(name string) (os.FileInfo, error) {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: fs.ErrPermission}
	})
	_, err := Clean(nativePath(), "")
	if err == nil {
		t.Fatal("a place that cannot be read was resolved")
	}
	if strings.Contains(err.Error(), "hr") {
		t.Errorf("the error repeats the path: %v", err)
	}
}

func TestStuckDisk(t *testing.T) {
	release := make(chan struct{})
	withDisk(t, func(string) (os.FileInfo, error) {
		<-release
		return nil, fs.ErrNotExist
	})
	start := time.Now()
	var calls sync.WaitGroup
	for range maxStuck + 8 {
		calls.Go(func() {
			if _, err := Clean(nativePath(), ""); err == nil {
				t.Error("a stuck disk gave an answer")
			}
		})
	}
	calls.Wait()
	if took := time.Since(start); took > 3*DiskTime {
		t.Errorf("took %v", took)
	}
	if len(stuck) != maxStuck {
		t.Errorf("%d calls wait for the disk, want %d", len(stuck), maxStuck)
	}
	close(release)
	for len(stuck) > 0 {
		time.Sleep(time.Millisecond)
	}
	if _, err := Clean(nativePath(), ""); err != nil {
		t.Errorf("after the disk came back: %v", err)
	}
}

// follow never looks at a network path, also when a link leads there.
func TestNetworkIsNotTouched(t *testing.T) {
	withDisk(t, func(string) (os.FileInfo, error) {
		t.Error("a network path was looked at")
		return nil, fs.ErrNotExist
	})
	for _, target := range []string{`\\files.invalid\hr`, `\\?\UNC\files.invalid\hr`} {
		found, err := windowsPlace(target, &place{root: "C:"}, false)
		if err != nil {
			t.Fatal(err)
		}
		found.parts = append(found.parts, "sub", "..", "Pay.csv")
		if found, err = follow(found, 1, time.Now().Add(time.Second)); err != nil || found.text() != "//files.invalid/hr/pay.csv" {
			t.Errorf("got %q and %v", found.text(), err)
		}
		found.parts = append(found.parts, "SALARI~1.CSV")
		if _, err = follow(found, 1, time.Now().Add(time.Second)); err == nil {
			t.Error("a short name on the network was accepted")
		}
	}
	if got, err := Clean("//files.invalid/hr/pay.csv", "C:/hr"); err != nil || len(got.Both()) != 1 {
		t.Errorf("got %q and %v", got.Both(), err)
	}
}

func TestDeviceTarget(t *testing.T) {
	cases := []struct {
		name, device, want string
		moved, fails       bool
	}{
		{"local disk", `\Device\HarddiskVolume3`, "/", false, false},
		{"subst", `\??\C:\HR`, "C:/hr", true, false},
		{"subst of a root", `\??\C:\`, "C:/", true, false},
		{"subst of the network", `\??\UNC\files\hr\Sub`, "//files/hr/sub", true, false},
		{"network drive", `\Device\LanmanRedirector\;Z:0000000000012345\files\HR`, "//files/hr", true, false},
		{"network drive through Mup", `\Device\Mup\;LanmanRedirector\;Z:0000000000012345\files\hr\a`, "//files/hr/a", true, false},
		{"network drive of this machine", `\Device\LanmanRedirector\;Z:0000000000012345\localhost\c$\hr`, "C:/hr", true, false},
		{"volume", `\??\Volume{00000000-0000-0000-0000-000000000000}\`, "", true, true},
		{"network drive without a server", `\Device\LanmanRedirector\;Z:0`, "", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, moved, err := deviceTarget(c.device)
			if (err != nil) != c.fails || moved != c.moved || !c.fails && got.text() != c.want {
				t.Fatalf("got %q, %v and %v", got.text(), moved, err)
			}
		})
	}
}
