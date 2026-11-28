package game

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// A path with one of these cannot be passed safely: the game splits its mod
// list on ';', a quote ends the quoted argument, and Task Scheduler expands
// %NAME% in a task's action.
const forbiddenInPaths = `;"%`

func checkPath(what, path string) error {
	// A backslash before the closing quote would escape it on a Windows
	// command line. An absolute, cleaned path ends in one only at a root.
	if strings.HasSuffix(path, `\`) || strings.HasSuffix(path, "/") {
		return fmt.Errorf("%s %q is the root of a drive, which cannot be passed to the game safely. Use a directory below it", what, path)
	}
	if i := strings.IndexAny(path, forbiddenInPaths); i >= 0 {
		return fmt.Errorf("%s %q contains %q, which cannot be passed to the game safely. Move or rename it", what, path, path[i])
	}
	return nil
}

// quoted wraps a value for a Windows command line. It is only correct for
// values checkPath accepted.
func quoted(value string) string { return `"` + value + `"` }

// taskDefinition is a Task Scheduler 1.2 task with no trigger and one
// action, run as the given user in their own logon session without
// elevation and with no stored password.
func taskDefinition(userSID, command, arguments, directory string) string {
	text := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Principals>
    <Principal id="Author">
      <UserId>` + text(userSID) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + text(command) + `</Command>
      <Arguments>` + text(arguments) + `</Arguments>
      <WorkingDirectory>` + text(directory) + `</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`
}
