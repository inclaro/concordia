//go:build windows

package cli

import (
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func denyDirectoryWrites(t *testing.T, dir string) {
	t.Helper()

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}

	// FILE_WRITE_DATA means FILE_ADD_FILE on a directory. Leave other rights,
	// including stat and deletion of the test directory, available to this user.
	sid := user.User.Sid.String()
	sddl := fmt.Sprintf("D:P(D;;0x%x;;;%s)(A;;FA;;;%s)", windows.FILE_WRITE_DATA, sid, sid)

	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}

	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}

	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}
