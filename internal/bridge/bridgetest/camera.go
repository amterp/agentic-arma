package bridgetest

import (
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

type cameraShot struct {
	ticket, fileName    string
	deadline, switchAt  time.Time
	requested, accepted bool
	reply               func(bool, string)
	reject              func(string)
}

func (g *Game) advanceCameraShot() {
	shot := g.cameraShot
	if shot == nil {
		return
	}
	now := g.Clock.Now()
	switch {
	case !now.Before(shot.deadline):
		g.finishCameraShot("screenshot deadline elapsed")
	case g.Paused || g.missionStopped():
		g.finishCameraShot(protocol.CameraViewUnavailable)
	case g.AgentCameraActive:
		if shot.requested {
			g.finishCameraShot("")
			return
		}
		shot.requested = true
		shot.accepted = g.Eden.OnScreenshot == nil || g.Eden.OnScreenshot(shot.fileName)
	case shot.switchAt.IsZero():
		switchAt := now.Add(protocol.CameraWarningMs * time.Millisecond)
		if !switchAt.Before(shot.deadline) {
			g.finishCameraShot(protocol.CameraWarningDeadline)
			return
		}
		shot.switchAt = switchAt
	case !now.Before(shot.switchAt):
		if _, claimed := g.Extension.Call("claim", []string{shot.ticket}, g.OutputBytes); claimed {
			g.AgentCameraActive = true
		} else {
			g.cameraShot = nil
		}
	}
}

func (g *Game) finishCameraShot(reason string) {
	shot := g.cameraShot
	if shot == nil {
		return
	}
	g.cameraShot = nil
	g.AgentCameraActive = false
	if reason != "" && shot.switchAt.IsZero() {
		shot.reject(reason)
		return
	}
	if shot.accepted {
		reason = ""
	}
	shot.reply(shot.accepted, reason)
}
