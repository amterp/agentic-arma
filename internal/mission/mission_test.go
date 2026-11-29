package mission_test

import (
	"encoding/json"
	"testing"

	"github.com/amterp/agentic-arma/internal/mission"
	snap "github.com/amterp/go-snap"
)

func TestSeed(t *testing.T) {
	suite := snap.Suite{
		Inputs:  []snap.Input{{Name: "NAME"}, {Name: "WORLD"}, {Name: "PLAYER_ASL_M"}},
		Outputs: []snap.Output{{Name: "SQM"}, {Name: "ERROR"}},
		Run: func(t *testing.T, c *snap.Case) {
			position := mission.DefaultPlayerASL
			if c.Has("PLAYER_ASL_M") {
				if err := json.Unmarshal([]byte(c.Text("PLAYER_ASL_M")), &position); err != nil {
					t.Fatal(err)
				}
			}
			sqm, err := mission.Seed(c.Text("NAME"), c.Text("WORLD"), position)
			if err != nil {
				c.Out("ERROR", err.Error())
				return
			}
			c.Out("SQM", string(sqm))
		},
	}
	snap.Run(t, "testdata", &suite)
}
