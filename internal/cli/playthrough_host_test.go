package cli

import "testing"

func TestAFolderOnAnotherHostIsNeverOpened(t *testing.T) {
	for dir, want := range map[string]bool{
		`\\host\share\m.vr`: true, "//host/share/m.vr": true, `\/host/share`: true, `\\?\c:\m.vr`: true,
		`c:\users\m.vr\`: false, "/tmp/m.vr": false, "": false, `\`: false,
	} {
		if got := namesAnotherHost(dir); got != want {
			t.Errorf("namesAnotherHost(%q) = %t, want %t", dir, got, want)
		}
	}
}
