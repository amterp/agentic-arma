package cli

import "testing"

func TestOnlyALocalFolderNamedByARecordingIsLookedUp(t *testing.T) {
	type name struct {
		dir     string
		windows bool
	}
	for dir, want := range map[name]bool{
		{`c:\users\me\missions\m.vr\`, true}:           true,
		{`C:/users/me/m.vr`, true}:                     true,
		{`\\host\share\m.vr`, true}:                    false,
		{`//host/share/m.vr`, true}:                    false,
		{`\/host/share`, true}:                         false,
		{`\\?\UNC\host\share\m.vr`, true}:              false,
		{`\\?\c:\m.vr`, true}:                          false,
		{`\??\UNC\host\share\m.vr`, true}:              false,
		{`\??\GLOBALROOT\Device\Mup\host\share`, true}: false,
		{`c:\a\\host\share`, true}:                     false,
		{`\m.vr`, true}:                                false,
		{`c:m.vr`, true}:                               false,
		{`1:\m.vr`, true}:                              false,
		{`/tmp/m.vr`, true}:                            false,
		{``, true}:                                     false,
		{`/tmp/m.vr`, false}:                           true,
		{`//host/share`, false}:                        false,
		{`relative/m.vr`, false}:                       false,
	} {
		if got := localFolder(dir.dir, dir.windows); got != want {
			t.Errorf("localFolder(%q, windows %t) = %t, want %t", dir.dir, dir.windows, got, want)
		}
	}
}
