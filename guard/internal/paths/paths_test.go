package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestCleanWindows(t *testing.T) {
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	const cwd = `C:\Work\Payroll`
	cases := []struct{ name, written, cwd, want string }{
		{"small drive letter", "c:/HR/pay.csv", cwd, "C:/hr/pay.csv"},
		{"dots", `C:\hr\.\x\..\PAY.csv`, cwd, "C:/hr/pay.csv"},
		{"long path prefix", `\\?\C:\HR\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"device prefix", `\\.\C:\HR\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"prefix with slashes", `//?/c:/HR/pay.csv`, cwd, "C:/hr/pay.csv"},
		{"Git Bash", "/c/HR/pay.csv", cwd, "C:/hr/pay.csv"},
		{"Cygwin", "/cygdrive/c/HR/pay.csv", cwd, "C:/hr/pay.csv"},
		{"Cygwin under proc", "/proc/cygdrive/c/HR/pay.csv", cwd, "C:/hr/pay.csv"},
		{"WSL", "/mnt/c/HR/pay.csv", cwd, "C:/hr/pay.csv"},
		{"drive share", "//localhost/C$/hr/pay.csv", cwd, "C:/hr/pay.csv"},
		{"drive share by address", `\\127.0.0.1\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"drive share by another loopback address", `\\127.9.9.9\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"drive share by IPv6", `\\0--1.ipv6-literal.net\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"drive share by short IPv6", `\\--1.ipv6-literal.net\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"drive share by machine name", `\\` + strings.ToUpper(machine) + `\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"drive share with prefix", `\\?\UNC\localhost\c$\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"data stream", "C:/hr/pay.csv::$DATA", cwd, "C:/hr/pay.csv"},
		{"named stream", "C:/hr/pay.csv:zone", cwd, "C:/hr/pay.csv"},
		{"stream of a folder", "C:/hr:$I30:$INDEX_ALLOCATION/pay.csv", cwd, "C:/hr/pay.csv"},
		{"space and dot at the end", "C:/hr /pay.csv.", cwd, "C:/hr/pay.csv"},
		{"slashes in a row", `C:\\hr//pay.csv/`, cwd, "C:/hr/pay.csv"},
		{"relative", "hr/Salaries.csv", "c:/work/payroll", "C:/work/payroll/hr/salaries.csv"},
		{"relative upwards", `..\hr\pay.csv`, cwd, "C:/work/hr/pay.csv"},
		{"folder as Git Bash writes it", `..\pay.csv`, `\\?\C:\hr\sub`, "C:/hr/pay.csv"},
		{"on the drive of the folder", `\hr\pay.csv`, cwd, "C:/hr/pay.csv"},
		{"relative to the drive", "C:pay.csv", `C:\hr`, "C:/hr/pay.csv"},
		{"the drive alone", "C:", `C:\hr`, "C:/hr"},
		{"above the root", "C:/../../x", cwd, "C:/x"},
		{"above the root, relative", "../../../hr/pay.csv", cwd, "C:/hr/pay.csv"},
		{"root", `C:\`, cwd, "C:/"},
		{"recycle bin", "C:/$Recycle.Bin/x", cwd, "C:/$recycle.bin/x"},
		{"office lock file", "~$report.docx", cwd, "C:/work/payroll/~$report.docx"},
		{"dollar inside", "a$b.txt", cwd, "C:/work/payroll/a$b.txt"},
		{"percent inside", "50% of 100%.txt", cwd, "C:/work/payroll/50% of 100%.txt"},
		{"network", `\\Files.example.com\HR\Pay.csv`, cwd, "//files.example.com/hr/pay.csv"},
		{"network with a dot", `//files.example.com./hr/x`, cwd, "//files.example.com/hr/x"},
		{"network above the share", `\\files\hr\..\..\x`, cwd, "//files/hr/x"},
		{"network share alone", `\\files\hr\`, cwd, "//files/hr"},
		{"network with an underscore", `\\file_server\hr\x`, cwd, "//file_server/hr/x"},
		{"network by IPv6", `\\2001-DB8-0--1.ipv6-literal.net\hr\x`, cwd, "//2001-db8--1.ipv6-literal.net/hr/x"},
		{"network by mapped IPv4", `\\--ffff-192.0.2.7.ipv6-literal.net\hr\x`, cwd, "//192.0.2.7/hr/x"},
		{"network folder", "pay.csv", `\\files\hr`, "//files/hr/pay.csv"},
		{"root of a network folder", `\pay.csv`, `\\files\hr\sub`, "//files/hr/pay.csv"},
		{"WSL files", `\\wsl$\Debian\home\x`, cwd, "//wsl.localhost/debian/home/x"},
		{"two small sigmas", "C:/ΟΔΟΣ/οδος", cwd, "C:/οδοσ/οδοσ"},
		{"folder that is not usable", "C:/hr/pay.csv", "work", "C:/hr/pay.csv"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Clean(c.written, c.cwd)
			if err != nil || got.Written != c.want {
				t.Fatalf("got %q and %v, want %q", got.Written, err, c.want)
			}
		})
	}
}

func TestCleanPosix(t *testing.T) {
	cases := []struct{ name, written, cwd, want string }{
		{"case counts", "/home/x/Pay.csv", "/home/x", "/home/x/Pay.csv"},
		{"relative", "hr/./sub/../Pay.csv", "/home/x/", "/home/x/hr/Pay.csv"},
		{"above the root", "../../../../etc/hosts", "/home/x", "/etc/hosts"},
		{"root", "/", "/home/x", "/"},
		{"backslash is a character", `a\b`, "/home/x", `/home/x/a\b`},
		{"star is a character", "a*?.txt", "/home/x", "/home/x/a*?.txt"},
		{"looks like a short name", "file~1", "/home/x", "/home/x/file~1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if onMac {
				c.want = strings.ToLower(c.want)
			}
			got, err := Clean(c.written, c.cwd)
			if err != nil || got.Written != c.want {
				t.Fatalf("got %q and %v, want %q", got.Written, err, c.want)
			}
		})
	}
}

// Linux opens these as ordinary paths, so a rule has to see that reading.
func TestCleanSecondReading(t *testing.T) {
	if onWindows {
		t.Skip("Windows has only the Windows reading")
	}
	cases := []struct{ name, written, cwd, want string }{
		{"two slashes", "//no-such/hr/pay.csv", "/no-such", "/no-such/hr/pay.csv"},
		{"two slashes, no folder", "//no-such/hr/pay.csv", "", "/no-such/hr/pay.csv"},
		{"folder named like a drive", "c:/../pay.csv", "/no-such", "/no-such/pay.csv"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Clean(c.written, c.cwd)
			if err != nil || got.Resolved != c.want || len(got.Both()) != 2 {
				t.Fatalf("got %q and %v, want also %q", got.Both(), err, c.want)
			}
		})
	}
	if got, err := Clean("//no-such", "/"); err != nil || got.Written != "/no-such" {
		t.Errorf("two slashes and one name: got %q and %v", got.Written, err)
	}
}

func TestCleanHome(t *testing.T) {
	folder, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder here")
	}
	want, err := Clean(filepath.Join(folder, "no-such", "x.txt"), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"~", "$HOME", "${HOME}", "%USERPROFILE%", "%UserProfile%", "%HOMEDRIVE%%HOMEPATH%", "$env:USERPROFILE", "$Env:HOME",
	} {
		if got, err := Clean(name+"/no-such/x.txt", ""); err != nil || got != want {
			t.Errorf("%s: got another place, or %v", name, err)
		}
	}
	if got, err := Clean("~", ""); err != nil || !Inside(got.Written, want.Written) {
		t.Errorf("home alone: %v", err)
	}
}

func TestCleanRefuses(t *testing.T) {
	const windows, posix = `C:\work`, "/home/x"
	cases := []struct{ name, written, cwd string }{
		{"empty", "", windows},
		{"relative without a folder", "hr/pay.csv", ""},
		{"relative with a relative folder", "pay.csv", "hr"},
		{"NUL", "C:/hr\x00/pay.csv", windows},
		{"line break", "/hr/pay\n.csv", posix},
		{"control character in the folder", "pay.csv", "/hr\x1b"},
		{"broken UTF-8", "/hr/\xff.csv", posix},
		{"too long", "/" + strings.Repeat("a", maxPoints), posix},
		{"too long after joining", strings.Repeat("a", maxPoints-3), windows},
		{"glob", "C:/hr/*.csv", windows},
		{"quote", `C:/hr/"pay.csv`, windows},
		{"only dots", "C:/hr/.../pay.csv", windows},
		{"dots and a space", "C:/hr/.. /pay.csv", windows},
		{"dots and a stream", "C:/hr/..:x/pay.csv", windows},
		{"pipe", `\\.\pipe\x`, windows},
		{"raw disk", `\\.\C:`, windows},
		{"raw disk by number", `\\.\PhysicalDrive0`, windows},
		{"global root", `\\?\GLOBALROOT\Device\HarddiskVolume1\hr`, windows},
		{"volume", `\\?\Volume{00000000-0000-0000-0000-000000000000}\hr`, windows},
		{"NT prefix", `\??\C:\hr\pay.csv`, windows},
		{"another drive", "D:pay.csv", windows},
		{"drive without a folder", "C:pay.csv", ""},
		{"three slashes", "///c/hr/pay.csv", windows},
		{"server without a share", `\\files`, windows},
		{"server with a port", `\\files@8080\hr\x`, windows},
		{"server as a number", `\\2130706433\c$\hr`, windows},
		{"server as a bad IPv6", `\\x-y.ipv6-literal.net\c$\hr`, windows},
		{"share above the server", `\\files\..\x`, windows},
		{"named share of this machine", `\\localhost\public\x`, windows},
		{"name below localhost", `\\a.localhost\c$\x`, windows},
		{"drive through WSL", `\\wsl.localhost\Debian\mnt\c\hr`, windows},
		{"another drive in Git Bash", "../../d/hr/pay.csv", windows},
		{"another drive in Git Bash, absolute", "/c/../d/hr/pay.csv", windows},
		{"hidden drive in Git Bash", "/tmp/../c/hr/pay.csv", windows},
		{"folder of a process", "/proc/self/cwd/pay.csv", posix},
		{"root of a process", "/proc/1/root/hr/pay.csv", windows},
		{"home of somebody", "~root/x", posix},
		{"tilde plus", "~+/x", posix},
		{"cmd variable", `%APPDATA%\x`, windows},
		{"cmd variable with brackets", `%ProgramFiles(x86)%\x`, windows},
		{"cmd variable inside", `C:\%NAME%\x`, windows},
		{"shell variable", "$DIR/x", posix},
		{"shell variable in the middle", "/hr/$NAME/x", posix},
		{"shell variable at the end", "/hr/$1", posix},
		{"braces", "/hr/a${NAME}", posix},
		{"PowerShell variable", `$env:APPDATA\x`, windows},
		{"command", "/hr/$(name)", posix},
		{"backtick", "/hr/`name`", posix},
		{"variable after home", "~/$NAME/x", ""},
		{"unknown short name on the network", `\\files\hr\SALARI~1.CSV`, windows},
		{"unknown short name", `C:\no-such-folder\SALARI~1.CSV`, windows},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Clean(c.written, c.cwd)
			if err == nil {
				t.Fatalf("got %q, want an error", got)
			}
			if got != (Path{}) {
				t.Errorf("an error came with a path")
			}
			for _, word := range []string{"pay", "NAME", "SALARI", "files"} {
				if strings.Contains(err.Error(), word) {
					t.Errorf("the error repeats the path: %v", err)
				}
			}
		})
	}
	other := posix
	if !onWindows {
		other = windows
	}
	if _, err := Clean("~/x", other); err == nil {
		t.Error("home was used with a folder of another system")
	}
}

func TestBoth(t *testing.T) {
	if got := (Path{"/a", "/a"}).Both(); len(got) != 1 {
		t.Errorf("repeated: %q", got)
	}
	if got := (Path{"/a", "/b"}).Both(); len(got) != 2 || got[0] != "/a" || got[1] != "/b" {
		t.Errorf("got %q", got)
	}
}

func TestLowerIsStable(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		once := lower(string(r))
		if lower(once) != once || len([]rune(once)) != 1 {
			t.Fatalf("%U is not stable", r)
		}
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"**/hr/**", "C:/work/hr/pay.csv", true},
		{"**/hr/**", "C:/work/hr", true},
		{"**/hr/**", "C:/hr/a/b/c", true},
		{"**/hr/**", "C:/work/hrx/a", false},
		{"**/hr/**", "/home/x/hr/pay.csv", true},
		{"**/hr/**", "//files/share/hr/x", true},
		{"**/HR/**", "C:/work/hr/pay.csv", true},
		{`c:\HR\**`, "C:/hr/pay.csv", true},
		{`C:\hr\`, "C:/hr", true},
		{`\\Files\HR\**`, "//files/hr/pay.csv", true},
		{"C:/**", "C:/", true},
		{"C:/**", "D:/x", false},
		{"/**", "/", true},
		{"/**", "/a/b", true},
		{"/**", "//files/hr/x", false},
		{"**", "C:/a", true},
		{"C:/hr/*", "C:/hr/pay.csv", true},
		{"C:/hr/*", "C:/hr/sub/pay.csv", false},
		{"C:/hr/*", "C:/hr", false},
		{"C:/hr/p*y.c?v", "C:/hr/pay.csv", true},
		{"C:/hr/?.csv", "C:/hr/ab.csv", false},
		{"C:/hr/?.csv", "C:/hr/é.csv", true},
		{"**/*.csv", "C:/a/b/c.csv", true},
		{"**/a/**/a/b", "C:/a/a/a/b", true},
		{"C:/hr/[ab].csv", "C:/hr/a.csv", false},
		{"C:/h.", "C:/hr", false},
		{"", "C:/hr", false},
		{"", "", false},
		{"**", "", false},
	}
	for _, c := range cases {
		if got := Match(c.pattern, c.path); got != c.want {
			t.Errorf("Match(%q, %q) = %v", c.pattern, c.path, got)
		}
	}
	if !onMac && Match("/home/x/hr/**", "/home/x/HR/pay.csv") {
		t.Error("case has to count on POSIX paths")
	}
}

func TestMatchTime(t *testing.T) {
	start := time.Now()
	path := "C:" + strings.Repeat("/a", maxPoints/2)
	if Match(strings.Repeat("**/a/", 100)+"b", path) {
		t.Error("matched parts that are not there")
	}
	if Match("C:/"+strings.Repeat("*a", 100)+"b", "C:/"+strings.Repeat("a", maxPoints)) {
		t.Error("matched letters that are not there")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestInside(t *testing.T) {
	cases := []struct {
		folder, path string
		want         bool
	}{
		{"C:/hr", "C:/hr", true},
		{"C:/hr", "C:/hr/pay.csv", true},
		{"C:/hr", "C:/hr2", false},
		{"C:/hr", "C:/", false},
		{"C:/", "C:/hr", true},
		{"C:/", "C:/", true},
		{"C:/", "D:/hr", false},
		{"/", "/home", true},
		{"/", "/", true},
		{"/", "//files/hr", false},
		{"//files/hr", "//files/hr/x", true},
		{"//files/hr", "//files/hr2/x", false},
		{"", "/home", false},
		{"", "", false},
	}
	for _, c := range cases {
		if got := Inside(c.folder, c.path); got != c.want {
			t.Errorf("Inside(%q, %q) = %v", c.folder, c.path, got)
		}
	}
}

func FuzzPaths(f *testing.F) {
	for _, seed := range []string{
		"", "/", `\`, "~", "C:", `\\?\`, `\\?\UNC\`, "//a/b", "//a", "$HOME", "/c/x", "../..", "a:b:c", "::1",
		"[::1]", "example.com", "**/a*?", "/mnt/c/../d", `\\--1.ipv6-literal.net\c$`, "x~1", "\xff", "/proc/cygdrive/",
	} {
		f.Add(seed, "C:/no-such-folder")
		f.Add(seed, "/no-such-folder")
		f.Add(seed, seed)
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if got, err := Clean(a, b); err == nil {
			for _, p := range got.Both() {
				if !allowed(p) || strings.Contains(p+"/", "/../") || strings.Contains(p+"/", "/./") {
					t.Fatalf("not in the fixed spelling: %q", p)
				}
				if again, err := Clean(p, b); err == nil && again.Written != p {
					t.Fatalf("%q became %q", p, again.Written)
				}
				Inside(b, p)
				Match(b, p)
			}
		}
		if name, err := Domain(a); err == nil {
			if again, err := Domain(name); err != nil || again != name {
				t.Fatalf("%q became %q, %v", name, again, err)
			}
			Trusted([]string{b}, name)
		}
	})
}
