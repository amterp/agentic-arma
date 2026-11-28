package winio

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func PipeName(sid *windows.SID, pid uint32) string {
	return fmt.Sprintf(`\\.\pipe\aarma-%s-%d`, sid, pid)
}

func CurrentUser() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read Windows user: %w", err)
	}
	return user.User.Sid, nil
}
