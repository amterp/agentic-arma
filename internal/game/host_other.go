//go:build !windows

package game

import (
	"context"
	"errors"
)

var errNeedsWindows = errors.New("this command runs on the Windows machine that has the game")

type otherHost struct{}

// NewHost returns the machine this program runs on.
func NewHost() Host { return otherHost{} }

func (otherHost) Lock(context.Context) (func(), error)                 { return nil, errNeedsWindows }
func (otherHost) UserSID() (string, error)                             { return "", errNeedsWindows }
func (otherHost) DesktopSession(context.Context) (Session, error)      { return Session{}, errNeedsWindows }
func (otherHost) Processes(context.Context, string) ([]Process, error) { return nil, errNeedsWindows }
func (otherHost) Open(Process) (Handle, error)                         { return nil, errNeedsWindows }
func (otherHost) GameDir() (string, error)                             { return "", errNeedsWindows }
func (otherHost) Executable() (string, error)                          { return "", errNeedsWindows }
func (otherHost) LocalAppData() (string, error)                        { return "", errNeedsWindows }
func (otherHost) CloseMainWindow(Process) int                          { return CloseRefused }
func (otherHost) RunTask(context.Context, string, string, uint32) (TaskRun, error) {
	return nil, errNeedsWindows
}
