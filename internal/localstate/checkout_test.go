package localstate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitCheckoutMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, marker, contents string
		inside                 bool
	}{
		{name: "empty directory", marker: ".git"},
		{name: "empty gitfile", marker: ".git", contents: "gitdir: \r\n"},
		{name: "unrelated file", marker: ".git", contents: "placeholder\n"},
		{name: "checkout", marker: ".git/HEAD", contents: "ref: refs/heads/main\n", inside: true},
		{name: "linked worktree", marker: ".git", contents: "gitdir: ../source/.git/worktrees/linked folder\r\n", inside: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			marker := filepath.Join(root, tc.marker)
			if tc.contents == "" {
				if err := os.Mkdir(marker, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, []byte(tc.contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want := ""
			if tc.inside {
				want = root
			}
			if checkout, inside := GitCheckout(filepath.Join(root, "nested", "cache")); checkout != want || inside != tc.inside {
				t.Fatalf("GitCheckout = (%q, %t), want (%q, %t)", checkout, inside, want, tc.inside)
			}
		})
	}
}
