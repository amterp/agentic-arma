//go:build windows

package game

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type windowsHost struct{}

// NewHost returns the machine this program runs on.
func NewHost() Host { return windowsHost{} }

func (windowsHost) UserSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// Lock holds a named mutex object for as long as the launch runs. The object
// existing is the lock, so it is released even if this process is killed,
// and it is in the Global namespace because an ssh login and the desktop
// are different sessions.
func (host windowsHost) Lock(context.Context) (func(), error) {
	sid, err := host.UserSID()
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(`Global\aarma-launch-` + sid)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(handle)
		return nil, errors.New("another launch holds it")
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

var (
	wtsapi32                   = windows.NewLazySystemDLL("wtsapi32.dll")
	wtsQuerySessionInformation = wtsapi32.NewProc("WTSQuerySessionInformationW")
	user32                     = windows.NewLazySystemDLL("user32.dll")
	getWindow                  = user32.NewProc("GetWindow")
	postMessage                = user32.NewProc("PostMessageW")
)

const (
	noConsoleSession = 0xFFFFFFFF
	wtsUserName      = 5
	wtsDomainName    = 7
	gwOwner          = 4
	wmClose          = 0x0010
)

func (windowsHost) DesktopSession(context.Context) (Session, error) {
	session := Session{ID: windows.WTSGetActiveConsoleSessionId()}
	if session.ID == noConsoleSession {
		return session, nil
	}
	user, err := sessionString(session.ID, wtsUserName)
	if err != nil {
		return session, fmt.Errorf("reading the user of session %d: %w", session.ID, err)
	}
	if user == "" {
		return session, nil
	}
	domain, err := sessionString(session.ID, wtsDomainName)
	if err != nil {
		return session, fmt.Errorf("reading the domain of session %d: %w", session.ID, err)
	}
	sid, _, _, err := windows.LookupSID("", domain+`\`+user)
	if err != nil {
		return session, fmt.Errorf("looking up the user of session %d: %w", session.ID, err)
	}
	session.LoggedOn = true
	session.UserSID = sid.String()

	err = eachProcess(func(entry *windows.ProcessEntry32) {
		var in uint32
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), "steam.exe") &&
			windows.ProcessIdToSessionId(entry.ProcessID, &in) == nil && in == session.ID {
			session.SteamRunning = true
		}
	})
	return session, err
}

func sessionString(session uint32, class uintptr) (string, error) {
	var buffer *uint16
	var size uint32
	ok, _, err := wtsQuerySessionInformation.Call(0, uintptr(session), class,
		uintptr(unsafe.Pointer(&buffer)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "", err
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(buffer)))
	return windows.UTF16PtrToString(buffer), nil
}

func eachProcess(visit func(*windows.ProcessEntry32)) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return fmt.Errorf("listing processes: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		visit(&entry)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return fmt.Errorf("listing processes: %w", err)
	}
	return nil
}

func (host windowsHost) Games(_ context.Context, image string) ([]Process, error) {
	userSID, err := host.UserSID()
	if err != nil {
		return nil, err
	}
	var games []Process
	err = eachProcess(func(entry *windows.ProcessEntry32) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(image)) {
			return
		}
		// A process that cannot be opened or read belongs to someone else
		// or has just exited; either way it is not this user's game.
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			return
		}
		defer windows.CloseHandle(handle)
		process, err := describe(handle, entry.ProcessID)
		if err == nil && sameFile(process.Image, image) && ownedBy(handle, userSID) {
			games = append(games, process)
		}
	})
	return games, err
}

func describe(handle windows.Handle, pid uint32) (Process, error) {
	process := Process{PID: pid}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return process, err
	}
	process.Image = windows.UTF16ToString(buffer[:size])
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return process, err
	}
	process.CreatedTicks = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	return process, windows.ProcessIdToSessionId(pid, &process.Session)
}

func sameFile(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func ownedBy(handle windows.Handle, userSID string) bool {
	var token windows.Token
	if err := windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	return err == nil && user.User.Sid.String() == userSID
}

// openVerified opens the pid and checks it is still the listed process.
// The checks run on the returned handle, so they hold for as long as it is open.
func (host windowsHost) openVerified(process Process, access uint32) (windows.Handle, error) {
	userSID, err := host.UserSID()
	if err != nil {
		return 0, err
	}
	handle, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, process.PID)
	if err != nil {
		return 0, err
	}
	now, err := describe(handle, process.PID)
	if err != nil || now.CreatedTicks != process.CreatedTicks || !sameFile(now.Image, process.Image) || !ownedBy(handle, userSID) {
		_ = windows.CloseHandle(handle)
		return 0, ErrNotSameProcess
	}
	return handle, nil
}

func (host windowsHost) Open(process Process) (Handle, error) {
	handle, err := host.openVerified(process, windows.SYNCHRONIZE|windows.PROCESS_TERMINATE)
	if err != nil {
		return nil, err
	}
	return processHandle(handle), nil
}

type processHandle windows.Handle

func (handle processHandle) Wait(ctx context.Context, limit time.Duration) (bool, error) {
	const slice = 200 * time.Millisecond
	for {
		step := min(limit, slice)
		event, err := windows.WaitForSingleObject(windows.Handle(handle), uint32(step.Milliseconds()))
		if err != nil {
			return false, err
		}
		if event == windows.WAIT_OBJECT_0 {
			return true, nil
		}
		if limit -= step; limit <= 0 {
			return false, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
}

func (handle processHandle) End() error { return windows.TerminateProcess(windows.Handle(handle), 1) }
func (handle processHandle) Close()     { _ = windows.CloseHandle(windows.Handle(handle)) }

func (windowsHost) GameDir() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Bohemia Interactive\Arma 3`,
		registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return "", err
	}
	defer key.Close()
	dir, _, err := key.GetStringValue("main")
	return dir, err
}

func (windowsHost) Executable() (string, error) { return os.Executable() }

func (windowsHost) LocalAppData() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
}

func (host windowsHost) CloseMainWindow(process Process) int {
	handle, err := host.openVerified(process, 0)
	if err != nil {
		return CloseWrongProcess
	}
	defer windows.CloseHandle(handle)

	// The main window is the first visible top-level window the process
	// owns that no other window owns, which leaves out its dialogs.
	var main windows.HWND
	callback := windows.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
		var pid uint32
		if main != 0 {
			return 1
		}
		if _, err := windows.GetWindowThreadProcessId(window, &pid); err != nil || pid != process.PID {
			return 1
		}
		if owner, _, _ := getWindow.Call(uintptr(window), gwOwner); owner == 0 && windows.IsWindowVisible(window) {
			main = window
		}
		return 1
	})
	if err := windows.EnumWindows(callback, nil); err != nil || main == 0 {
		return CloseNoWindow
	}
	if posted, _, _ := postMessage.Call(uintptr(main), wmClose, 0, 0); posted == 0 {
		return CloseRefused
	}
	return ClosePosted
}
