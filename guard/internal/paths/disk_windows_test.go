package paths

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestShortName(t *testing.T) {
	folder, real := tree(t)
	long := filepath.Join(folder, "hr", "salaries of everybody.csv")
	from, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	file, err := windows.CreateFile(from, windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.CloseHandle(file); err != nil {
		t.Fatal(err)
	}
	buffer := make([]uint16, longest)
	if _, err := windows.GetShortPathName(from, &buffer[0], longest); err != nil {
		t.Fatal(err)
	}
	short := filepath.Base(windows.UTF16ToString(buffer))
	if short == filepath.Base(long) {
		t.Skip("short names are switched off on this disk")
	}
	got, err := Clean(`hr\`+short, folder)
	if err != nil || got.Resolved != real+"/hr/salaries of everybody.csv" {
		t.Fatalf("%q gave %q and %v", short, got.Resolved, err)
	}
}

// A look at this server would take seconds, so the time shows that there was none.
func TestLinkToTheNetwork(t *testing.T) {
	folder, _ := tree(t)
	link(t, `\\files.invalid\hr`, filepath.Join(folder, "remote"))
	start := time.Now()
	got, err := Clean("remote/Pay.csv", folder)
	if err != nil || got.Resolved != "//files.invalid/hr/pay.csv" {
		t.Fatalf("got %q and %v", got.Resolved, err)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("took %v", took)
	}
}

// Git Bash can report its own folders, and from there it reaches the drives.
func TestGitBashFolder(t *testing.T) {
	cases := []struct{ written, cwd, want string }{
		{"/c/no-such/Pay.csv", "/home/x", "C:/no-such/pay.csv"},
		{"c/no-such/Pay.csv", "/", "C:/no-such/pay.csv"},
		{"../../c/no-such/Pay.csv", "/home/x", "C:/no-such/pay.csv"},
		{"Pay.csv", "/c/no-such", "C:/no-such/pay.csv"},
		{"Pay.csv", "/home/x", "/home/x/Pay.csv"},
	}
	for _, c := range cases {
		if got, err := Clean(c.written, c.cwd); err != nil || got.Written != c.want {
			t.Errorf("%q in %q gave %q and %v, want %q", c.written, c.cwd, got.Written, err, c.want)
		}
	}
}

// Every pair of letters that Windows takes for one has to become one here.
func TestLowerLikeWindows(t *testing.T) {
	upcase := windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlUpcaseUnicodeChar")
	for r := rune(1); r < 0xFFFF; r++ {
		if r >= 0xD800 && r < 0xE000 {
			continue // half a character
		}
		big, _, _ := upcase.Call(uintptr(r))
		if upper := rune(big & 0xFFFF); lower(string(r)) != lower(string(upper)) {
			t.Errorf("%U and %U are one name on Windows", r, upper)
		}
	}
}
