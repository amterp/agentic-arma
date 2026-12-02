package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/bridgetest"
	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

func startCameraScreenshot(w *watched, timeout string) string {
	w.game.Enter(protocol.Preview)
	w.deps.NewID = func() string { return "camera" }
	screenshotsDir := w.t.TempDir()
	w.command("screenshot", "--screenshots-dir", screenshotsDir, "--timeout", timeout,
		"--camera-position-asl-m", "[4000,3980,12]", "--aim-at-asl-m", "[4010,4000,4]")
	return screenshotsDir
}

func TestCameraScreenshotRestoresBeforeReportingSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatched(t)
		captures := 0
		screenshotsDir := startCameraScreenshot(w, "4s")
		w.game.Eden.OnScreenshot = func(fileName string) bool {
			captures++
			if !w.game.AgentCameraActive {
				t.Fatal("the game took a screenshot after restoring the player's view")
			}
			path := filepath.Join(screenshotsDir, filepath.FromSlash(strings.ReplaceAll(fileName, `\`, "/")))
			writeFeedbackPNG(t, path)
			return true
		}
		w.waitForAgentCamera()
		w.pass(50 * time.Millisecond)
		if captures != 1 || !w.game.AgentCameraActive {
			t.Fatalf("after the capture frame: captures %d, agent camera %t", captures, w.game.AgentCameraActive)
		}
		w.game.FramesStopped = true
		w.pass(500 * time.Millisecond)
		w.running()
		w.game.FramesStopped = false
		if code := w.finished(); code != 0 || captures != 1 || w.game.AgentCameraActive {
			t.Fatalf("exit %d, captures %d, agent camera %t:\n%s%s",
				code, captures, w.game.AgentCameraActive, w.stdout.String(), w.stderr.String())
		}
	})
}

func (w *watched) waitForAgentCamera() {
	w.t.Helper()
	for range 40 {
		w.pass(50 * time.Millisecond)
		if w.game.AgentCameraActive {
			return
		}
	}
	w.t.Fatalf("the game never switched cameras:\n%s%s", w.stdout.String(), w.stderr.String())
}

func TestCameraScreenshotRestoresOnSceneChanges(t *testing.T) {
	for _, scene := range []protocol.Mode{protocol.Eden, bridgetest.MainMenu} {
		for _, phase := range []string{"warning", "capture"} {
			t.Run(string(scene)+"/"+phase, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWatched(t)
					captures := 0
					w.game.Eden.OnScreenshot = func(string) bool {
						captures++
						return true
					}
					startCameraScreenshot(w, "4s")
					w.pass(500 * time.Millisecond)
					w.running()
					if w.game.AgentCameraActive {
						t.Fatal("the camera switched before the warning finished")
					}
					if phase == "capture" {
						w.waitForAgentCamera()
					}
					w.game.Enter(scene)
					if code := w.finished(); code == 0 || captures != 0 || w.game.AgentCameraActive {
						t.Fatalf("interrupted capture: exit %d, captures %d, agent camera %t",
							code, captures, w.game.AgentCameraActive)
					}
					if scene == protocol.Eden &&
						(!strings.Contains(w.stderr.String(), protocol.CameraSceneChanged) || strings.Contains(w.stderr.String(), "did nothing")) {
						t.Fatalf("the report should give the reason and account for the warning:\n%s", w.stderr.String())
					}
				})
			})
		}
	}
}

func TestCameraScreenshotRestoresWhenFramesResumeAfterTimeout(t *testing.T) {
	for _, phase := range []string{"warning", "capture"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatched(t)
				captures := 0
				w.game.Eden.OnScreenshot = func(string) bool {
					captures++
					return true
				}
				startCameraScreenshot(w, "2s")
				if phase == "warning" {
					w.pass(500 * time.Millisecond)
					if w.game.AgentCameraActive {
						t.Fatal("the camera switched before the warning finished")
					}
				} else {
					w.waitForAgentCamera()
				}
				w.game.FramesStopped = true
				w.pass(2 * time.Second)
				if code := w.finished(); code != 4 {
					t.Fatalf("exit %d, want indeterminate:\n%s%s", code, w.stdout.String(), w.stderr.String())
				}
				w.game.FramesStopped = false
				w.pass(50 * time.Millisecond)
				if w.game.AgentCameraActive || captures != 0 {
					t.Fatalf("the expired request was not cleared: agent camera %t, captures %d", w.game.AgentCameraActive, captures)
				}
			})
		})
	}
}
