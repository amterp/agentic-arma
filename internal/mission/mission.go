// Package mission writes the one mission.sqm the CLI generates: a player
// unit on a named terrain and nothing else. It is a seed for Eden to open,
// not a way to author mission content as text; everything else is placed
// through Eden afterwards. Its text follows the fixture mission that the game
// has loaded, previewed and saved.
package mission

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// PlayerClass is a base-game soldier from A3_Characters_F, the class the
// fixture mission's player uses.
const PlayerClass = "B_Soldier_F"

// DefaultPlayerASL is the fixture player's position on VR, whose terrain is
// flat at 5 meters above sea level.
var DefaultPlayerASL = [3]float64{4000, 4000, 5}

var worldName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// ValidWorld reports whether world can name a terrain in an Eden mission
// folder, `<name>.<world>`. Whether the game has such a terrain is not known
// here.
func ValidWorld(world string) bool { return worldName.MatchString(world) }

// Folder is the mission folder name Eden gives a mission on world.
func Folder(name, world string) string { return name + "." + world }

// Seed returns the text of a mission.sqm holding one playable unit of
// PlayerClass at playerASL: east, north and height above sea level, in
// meters, which is the frame mission.sqm stores object heights in.
func Seed(name, world string, playerASL [3]float64) ([]byte, error) {
	if !ValidWorld(world) {
		return nil, fmt.Errorf("invalid world name %q: use the terrain's world name, such as VR or Stratis, in letters, digits and underscores", world)
	}
	if name == "" || strings.ContainsAny(name, "\"\r\n") {
		return nil, fmt.Errorf("invalid mission name %q", name)
	}
	for _, axis := range playerASL {
		if math.IsNaN(axis) || math.IsInf(axis, 0) {
			return nil, errors.New("the player position must be three finite numbers")
		}
	}
	east, height, north := number(playerASL[0]), number(playerASL[2]), number(playerASL[1])
	camera := fmt.Sprintf("%s,%s,%s", east, number(playerASL[2]+10), number(playerASL[1]-10))
	return []byte(strings.NewReplacer(
		"@NAME@", name,
		"@CAMERA@", camera,
		// mission.sqm orders a position as east, height, north.
		"@POSITION@", east+","+height+","+north,
		"@CLASS@", PlayerClass,
	).Replace(seedTemplate)), nil
}

// number prints v in plain decimal: the game's config parser is not known to
// read an exponent, and Go's shortest form uses one for large values.
func number(v float64) string {
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

const seedTemplate = `version=54;
class EditorData
{
	moveGridStep=1;
	angleGridStep=0.2617994;
	scaleGridStep=1;
	autoGroupingDist=10;
	toggles=1;
	class ItemIDProvider
	{
		nextID=2;
	};
	class Camera
	{
		pos[]={@CAMERA@};
		dir[]={0,-0.5,0.86};
		up[]={0,0.86,0.5};
		aside[]={1,0,0};
	};
};
binarizationWanted=0;
sourceName="@NAME@";
addons[]=
{
	"A3_Characters_F"
};
class AddonsMetaData
{
	class List
	{
		items=1;
		class Item0
		{
			className="A3_Characters_F";
			name="Arma 3 Alpha - Characters and Clothing";
			author="Bohemia Interactive";
			url="https://www.arma3.com";
		};
	};
};
randomSeed=1;
class ScenarioData
{
	author="agentic-arma";
};
class Mission
{
	class Intel
	{
		timeOfChanges=1800;
		startWeather=0;
		startWind=0.1;
		startWaves=0.1;
		forecastWeather=0;
		forecastWind=0.1;
		forecastWaves=0.1;
		forecastLightnings=0.1;
		year=2035;
		day=28;
		hour=12;
		minute=0;
		startFogDecay=0.014;
		forecastFogDecay=0.014;
	};
	class Entities
	{
		items=1;
		class Item0
		{
			dataType="Group";
			side="West";
			class Entities
			{
				items=1;
				class Item0
				{
					dataType="Object";
					class PositionInfo
					{
						position[]={@POSITION@};
					};
					side="West";
					flags=7;
					class Attributes
					{
						isPlayer=1;
					};
					id=1;
					type="@CLASS@";
				};
			};
			class Attributes
			{
			};
			id=0;
		};
	};
};
`
