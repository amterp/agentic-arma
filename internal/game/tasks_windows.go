//go:build windows

package game

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// Task Scheduler constants, from its TASK_CREATION, TASK_LOGON_TYPE,
// TASK_RUN_FLAGS and TASK_STATE enumerations and its result codes.
const (
	taskCreate                = 2 // fails if the name is taken, unlike create-or-update
	taskLogonInteractiveToken = 3
	taskRunUseSessionID       = 4
	taskStateRunning          = 4
	taskHasNotRun             = 0x41303
	taskIsRunning             = 0x41301
	taskIsQueued              = 0x41325
	alreadyExists             = 0x800700B7
)

// withRootFolder calls use with the scheduler's root task folder. COM is
// set up and torn down around each call on one OS thread, so nothing COM
// outlives the call and callers need no thread of their own.
func withRootFolder(use func(folder *ole.IDispatch) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE means the thread already had COM started; it still counts
	// as a start that must be balanced.
	const sFalse = 1
	var already *ole.OleError
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil && !(errors.As(err, &already) && already.Code() == sFalse) {
		return fmt.Errorf("starting COM: %w", err)
	}
	defer ole.CoUninitialize()

	unknown, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		return fmt.Errorf("reaching the Task Scheduler service: %w", err)
	}
	defer unknown.Release()
	service, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return fmt.Errorf("reaching the Task Scheduler service: %w", err)
	}
	defer service.Release()
	if _, err := oleutil.CallMethod(service, "Connect"); err != nil {
		return fmt.Errorf("connecting to the Task Scheduler service: %w", comError(err))
	}
	folder, err := oleutil.CallMethod(service, "GetFolder", `\`)
	if err != nil {
		return fmt.Errorf("opening the root task folder: %w", comError(err))
	}
	defer folder.Clear()
	return use(folder.ToIDispatch())
}

// comError puts the scheduler's own code and text in place of go-ole's
// "Exception occurred.", which is all its error prints.
func comError(err error) error {
	var failure *ole.OleError
	if !errors.As(err, &failure) {
		return err
	}
	if info, ok := failure.SubError().(ole.EXCEPINFO); ok && info.SCODE() != 0 {
		if info.SCODE() == alreadyExists {
			return ErrTaskExists
		}
		return fmt.Errorf("Task Scheduler error %#x: %s", info.SCODE(), failure.Description())
	}
	return err
}

func (windowsHost) RunTask(_ context.Context, name, definition string, session uint32) (TaskRun, error) {
	var actionPID uint32
	err := withRootFolder(func(folder *ole.IDispatch) error {
		registered, err := oleutil.CallMethod(folder, "RegisterTask", name, definition,
			taskCreate, nil, nil, taskLogonInteractiveToken, nil)
		if err != nil {
			return fmt.Errorf("registering: %w", comError(err))
		}
		defer registered.Clear()
		running, err := oleutil.CallMethod(registered.ToIDispatch(), "RunEx", nil, taskRunUseSessionID, int(session), "")
		if err == nil {
			// Measured on Windows 11: for a task with one Exec action this
			// is the action's own process, already started when RunEx returns.
			if pid, pidErr := oleutil.GetProperty(running.ToIDispatch(), "EnginePID"); pidErr == nil {
				actionPID = uint32(pid.Val)
				_ = pid.Clear()
			}
			_ = running.Clear()
		} else {
			err = fmt.Errorf("%w: %w", ErrTaskStartUnknown, comError(err))
			if _, deleteErr := oleutil.CallMethod(folder, "DeleteTask", name, 0); deleteErr != nil {
				err = fmt.Errorf("%w; the task is still registered, remove it with: schtasks /Delete /TN %s /F", err, name)
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return scheduledTask{name, actionPID}, nil
}

type scheduledTask struct {
	name      string
	actionPID uint32
}

func (task scheduledTask) ActionPID() uint32 { return task.actionPID }

func (task scheduledTask) ExitCode(ctx context.Context, limit time.Duration) (uint32, bool, error) {
	const interval = 100 * time.Millisecond
	for {
		var state, result int64
		err := withRootFolder(func(folder *ole.IDispatch) error {
			registered, err := oleutil.CallMethod(folder, "GetTask", task.name)
			if err != nil {
				return comError(err)
			}
			defer registered.Clear()
			stateValue, err := oleutil.GetProperty(registered.ToIDispatch(), "State")
			if err != nil {
				return comError(err)
			}
			resultValue, err := oleutil.GetProperty(registered.ToIDispatch(), "LastTaskResult")
			if err != nil {
				return comError(err)
			}
			state, result = stateValue.Val, resultValue.Val
			return nil
		})
		if err != nil {
			return 0, false, err
		}
		// A task that was told to run reports "ready" until its action
		// starts, so the result codes decide, not the state alone.
		code := uint32(result)
		if state != taskStateRunning && code != taskHasNotRun && code != taskIsRunning && code != taskIsQueued {
			return code, true, nil
		}
		if limit -= interval; limit < 0 {
			return 0, false, nil
		}
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-time.After(interval):
		}
	}
}

func (task scheduledTask) Delete() error {
	return withRootFolder(func(folder *ole.IDispatch) error {
		_, err := oleutil.CallMethod(folder, "DeleteTask", task.name, 0)
		return comError(err)
	})
}
