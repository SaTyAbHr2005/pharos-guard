package local

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// rights returns the access list that Windows really has, as text.
func rights(t *testing.T, path string) string {
	t.Helper()
	found, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return found.String()
}

// share gives a file or folder another access list. The empty text means none at all.
func share(t *testing.T, path, sddl string) {
	t.Helper()
	var list *windows.ACL
	if sddl != "" {
		found, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if list, _, err = found.DACL(); err != nil {
			t.Fatal(err)
		}
	}
	err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, list, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func account(t *testing.T) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid.String()
}

func checkReal(t *testing.T, folder string) {
	t.Helper()
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		list := rights(t, path)
		if path == folder && !strings.HasPrefix(list, "D:P") {
			t.Errorf("the folder takes rights from its parent: %s", list)
		}
		accounts := map[string]bool{"SY": false, "BA": false, account(t): false}
		for _, part := range strings.Split(list, "(")[1:] {
			fields := strings.Split(strings.TrimSuffix(part, ")"), ";")
			if fields[5] == "LA" && strings.HasSuffix(account(t), "-500") {
				fields[5] = account(t) // the short name of the built-in administrator
			}
			if _, known := accounts[fields[5]]; !known || fields[0] != "A" || fields[2] != "FA" {
				t.Errorf("%s has the entry (%s", entry.Name(), part)
			}
			accounts[fields[5]] = true
		}
		for name, found := range accounts {
			if !found {
				t.Errorf("%s has no entry for %s", entry.Name(), name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRealRights(t *testing.T) {
	t.Parallel()
	checkReal(t, open(t).Folder)
}

func TestSharedFolder(t *testing.T) {
	t.Parallel()
	user := account(t)
	for name, sddl := range map[string]string{
		"everyone":                    "D:P(A;OICI;FA;;;" + user + ")(A;OICI;FR;;;WD)",
		"everyone, only in new files": "D:P(A;OICI;FA;;;" + user + ")(A;OICIIO;FR;;;WD)",
		"signed-in users":             "D:P(A;OICI;FA;;;" + user + ")(A;;0x1;;;AU)",
		"an entry of another kind":    "D:P(A;OICI;FA;;;" + user + ")(D;;0x2;;;WD)",
		"no list":                     "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder := open(t).Folder
			share(t, folder, sddl)
			before := rights(t, folder)
			if _, err := Read(folder); err == nil || !strings.Contains(err.Error(), ".pharos: other accounts have rights") {
				t.Errorf("Read: %v", err)
			}
			if rights(t, folder) != before {
				t.Error("Read changed the rights")
			}
			if _, err := Open(folder); err != nil {
				t.Fatalf("Open did not repair the folder: %v", err)
			}
			checkReal(t, folder)
		})
	}
}

func TestSharedFiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"settings.json", "token", "device", "keys", "policies", "policies/base.allow.cedar"} {
		folder := open(t).Folder
		share(t, filepath.Join(folder, name), "D:P(A;;FA;;;"+account(t)+")(A;;FR;;;WD)")
		refused(t, folder, filepath.Base(name)+": other accounts have rights")
	}
}

func TestJunctionIsRefused(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	link := filepath.Join(t.TempDir(), ".pharos")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, folder).CombinedOutput(); err != nil {
		t.Skipf("no junction could be made: %s", out)
	}
	refused(t, link, ".pharos: it is a link")
}

func TestKeysOfAnotherPurpose(t *testing.T) {
	t.Parallel()
	folder := open(t).Folder
	keys := make([]byte, 2*keySize)
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(keys), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		t.Fatal(err)
	}
	sealed := unsafe.Slice(out.Data, out.Size) // a few bytes for the time of one test
	write(t, filepath.Join(folder, "keys"), keysHeader+string(sealed))
	refused(t, folder, "keys: the keys cannot be decrypted")

	short, err := protect(keys[1:])
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "keys"), keysHeader+string(short))
	refused(t, folder, "keys: damaged: the keys have the wrong length")
}
