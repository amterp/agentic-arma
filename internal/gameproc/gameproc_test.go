package gameproc

import "testing"

func TestOnly(t *testing.T) {
	mine, theirs := "S-1-5-21-1", "S-1-5-21-2"
	processes := []Process{{PID: 10, OwnerSID: theirs}, {PID: 11, OwnerSID: mine}}

	if got, err := Only(processes, mine); err != nil || got.PID != 11 {
		t.Fatalf("got pid %d, %v; another user's game must not count", got.PID, err)
	}
	if _, err := Only(processes[:1], mine); err != ErrNoGame {
		t.Fatalf("got %v, want ErrNoGame when only another user's game runs", err)
	}
	two := append(processes, Process{PID: 12, OwnerSID: mine})
	if _, err := Only(two, mine); err == nil || err.Error() !=
		"multiple Arma 3 processes are running for this user (pids 11, 12); select one with --pid" {
		t.Fatalf("got %v, want an error naming both pids", err)
	}
}
