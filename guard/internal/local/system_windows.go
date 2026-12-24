package local

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const protection = "dpapi"

// privateRights gives full control to the current user, SYSTEM and
// Administrators. New files take it over, and nothing comes from the parent folder.
func privateRights() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString(
		"D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
}

func makeFolder(path string) error {
	rights, err := privateRights()
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// The rights are there from the first moment, not added afterwards.
	return windows.CreateDirectory(name, &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: rights,
	})
}

func makePrivate(folder string) error {
	rights, err := privateRights()
	if err != nil {
		return err
	}
	list, _, err := rights.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(folder, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, list, nil)
}

func checkRights(path string, _ fs.FileInfo) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	allowed := func(account *windows.SID) bool {
		return account.Equals(user.User.Sid) || account.IsWellKnown(windows.WinLocalSystemSid) ||
			account.IsWellKnown(windows.WinBuiltinAdministratorsSid)
	}
	rights, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := rights.Owner()
	if err != nil {
		return err
	}
	// An owner can always change the rights.
	if !allowed(owner) {
		return errOwner
	}
	list, _, err := rights.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || err == nil && list == nil {
		return errShared // without a list everybody has every right
	}
	if err != nil {
		return err
	}
	for i := range uint32(list.AceCount) {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &entry); err != nil {
			return err
		}
		// Only this kind of entry has its account in this place.
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			!allowed((*windows.SID)(unsafe.Pointer(&entry.SidStart))) {
			return errShared
		}
	}
	return nil
}

// rename never replaces anything.
func rename(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(source, target, windows.MOVEFILE_WRITE_THROUGH)
}

// Windows encrypts the keys for the current user. The header goes in as well, so
// other data that the same user protected is refused here.
func protect(keys []byte) ([]byte, error) {
	var out windows.DataBlob
	err := windows.CryptProtectData(blob(keys), nil, blob([]byte(keysHeader)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	return take(out, err)
}

func unprotect(sealed []byte) ([]byte, error) {
	var out windows.DataBlob
	err := windows.CryptUnprotectData(blob(sealed), nil, blob([]byte(keysHeader)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	return take(out, err)
}

func blob(data []byte) *windows.DataBlob {
	return &windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
}

// take copies what Windows returned and gives its memory back.
func take(out windows.DataBlob, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	data := bytes.Clone(unsafe.Slice(out.Data, out.Size))
	_, err = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return data, err
}

// OnlyAdmins says whether only an administrator can change a program. Windows
// protects this folder, and nobody asked for the rights of single files in it.
func OnlyAdmins(program string) bool {
	path, err := filepath.EvalSymlinks(program)
	return err == nil && strings.HasPrefix(strings.ToLower(path), `c:\program files\`)
}

// Full rights for SYSTEM and Administrators, reading for all others, and
// nothing from the parent folder.
const adminRights = "O:BAD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)"

// MakeAdminFolder makes a folder that everybody can read and only an
// administrator can change. An older one has to be like that already. In
// C:\ProgramData everybody may make folders, so somebody could have been faster.
func MakeAdminFolder(path string) error {
	rights, err := windows.SecurityDescriptorFromString(adminRights)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(name, &windows.SecurityAttributes{
		Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: rights,
	})
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return &fs.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return OnlyAdminsChange(path)
}

// OnlyAdminsChange returns nothing when only an administrator can change this folder.
func OnlyAdminsChange(path string) error {
	installer, err := windows.StringToSid("S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464") // TrustedInstaller
	if err != nil {
		return err
	}
	admin := func(account *windows.SID) bool {
		return account.IsWellKnown(windows.WinLocalSystemSid) || account.IsWellKnown(windows.WinBuiltinAdministratorsSid) || account.Equals(installer)
	}
	rights, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := rights.Owner()
	if err != nil {
		return err
	}
	list, _, err := rights.DACL()
	if err != nil || list == nil || !admin(owner) {
		return errNotAdmin
	}
	const reading = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_EXECUTE | windows.GENERIC_READ | windows.GENERIC_EXECUTE
	for i := range uint32(list.AceCount) {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &entry); err != nil {
			return err
		}
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			uint32(entry.Mask)&^uint32(reading) != 0 && !admin((*windows.SID)(unsafe.Pointer(&entry.SidStart))) {
			return errNotAdmin
		}
	}
	return nil
}

func systemHome() (string, error) { return windows.GetCurrentProcessToken().GetUserProfileDirectory() }
