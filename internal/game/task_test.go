package game

import "testing"

// The whole definition is pinned because every element of it is a promise
// the design's Trust rules make about what the scheduled task can do.
func TestTaskDefinition(t *testing.T) {
	got := taskDefinition("S-1-5-21-1000", `C:\Games\A & B\arma3_x64.exe`, `-mod="C:\m\@a;C:\m\@b" "C:\x<y>\mission.sqm"`, `C:\Games\A & B`)
	want := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-21-1000</UserId>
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
      <Command>C:\Games\A &amp; B\arma3_x64.exe</Command>
      <Arguments>-mod=&#34;C:\m\@a;C:\m\@b&#34; &#34;C:\x&lt;y&gt;\mission.sqm&#34;</Arguments>
      <WorkingDirectory>C:\Games\A &amp; B</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`
	if got != want {
		t.Fatalf("task definition changed:\n%s", got)
	}
}

func TestQuotedDropsTrailingBackslashes(t *testing.T) {
	// A backslash before the closing quote would escape it on a Windows
	// command line and run the next argument into this one.
	for value, want := range map[string]string{`C:\a b`: `"C:\a b"`, `C:\a b\`: `"C:\a b"`, `C:\a\\`: `"C:\a"`} {
		if got := quoted(value); got != want {
			t.Errorf("quoted(%q) = %s, want %s", value, got, want)
		}
	}
}
