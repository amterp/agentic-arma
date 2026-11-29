package gamedata

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const terrainFormat = "aarma-terrain-locations-1"

// Location is one named place a terrain's config defines.
type Location struct {
	ClassName string `json:"class_name"`
	// Name is the game's own, localized text.
	Name string `json:"name"`
	Type string `json:"type"`
	// PositionWorldXYM is meters east and north of the terrain's south-west
	// corner. The config holds no height. Nil when the config gave no pair.
	PositionWorldXYM *[2]float64 `json:"position_world_xy_m"`
	// The radii are the half-axes of the place's ellipse before it is turned.
	RadiusAM float64 `json:"radius_a_m"`
	RadiusBM float64 `json:"radius_b_m"`
	AngleDeg float64 `json:"angle_deg"`
	Cut      bool    `json:"text_cut,omitempty"`
}

// Terrain is one dump: the named locations of one world under one modset.
type Terrain struct {
	Format     string     `json:"format"`
	Source     Source     `json:"source"`
	World      string     `json:"world"`
	WorldSizeM float64    `json:"world_size_m"`
	Locations  []Location `json:"locations"`
}

var worldName = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// WorldKey is a world's name as dumps are filed under it.
func WorldKey(world string) (string, error) {
	key := strings.ToLower(world)
	if !worldName.MatchString(key) {
		return "", fmt.Errorf("%q is not a world name a dump can be filed under", world)
	}
	return key, nil
}

func number(value protocol.Value) float64 {
	if value.Kind != "n" {
		return 0
	}
	parsed, err := strconv.ParseFloat(value.Text, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0
	}
	return parsed
}

// DumpTerrain reads the named locations of the world the game has open.
// A world that defines none gives an empty dump.
func DumpTerrain(ctx context.Context, page Pager, source Source, world string, worldSizeM float64) (*Terrain, error) {
	key, err := WorldKey(world)
	if err != nil {
		return nil, err
	}
	dump := &Terrain{Format: terrainFormat, Source: source, World: key, WorldSizeM: worldSizeM, Locations: []Location{}}
	rows, err := ReadClasses(ctx, page, []string{"CfgWorlds", world, "Names"}, []string{"name", "position", "type", "radiusA", "radiusB", "angle"})
	if isNoClass(err) {
		return dump, nil
	}
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		v := row.Values
		location := Location{ClassName: row.ClassName, Name: text(v[0]), Type: text(v[2]),
			RadiusAM: number(v[3]), RadiusBM: number(v[4]), AngleDeg: number(v[5]), Cut: row.Cut}
		if v[1].Kind == "a" && len(v[1].Items) >= 2 && v[1].Items[0].Kind == "n" && v[1].Items[1].Kind == "n" {
			location.PositionWorldXYM = &[2]float64{number(v[1].Items[0]), number(v[1].Items[1])}
		}
		dump.Locations = append(dump.Locations, location)
	}
	return dump, nil
}

// LocationQuery filters a terrain's locations. Empty fields match all.
type LocationQuery struct {
	// Name is part of a location's name or class name, in any case.
	Name string
	Type string
	// Near and RadiusM keep the locations whose position is within the
	// radius of the point, nearest first.
	Near    *[2]float64
	RadiusM float64
}

// Found is a location that matched, with its distance when one was asked.
type Found struct {
	Location
	DistanceM *float64 `json:"distance_m,omitempty"`
}

// Find returns the matching locations: nearest first when a point was
// given, otherwise in name order.
func (t *Terrain) Find(query LocationQuery) []Found {
	needle := strings.ToLower(query.Name)
	found := []Found{}
	for _, location := range t.Locations {
		if !strings.Contains(strings.ToLower(location.Name), needle) && !strings.Contains(strings.ToLower(location.ClassName), needle) {
			continue
		}
		if query.Type != "" && !strings.EqualFold(location.Type, query.Type) {
			continue
		}
		match := Found{Location: location}
		if query.Near != nil {
			if location.PositionWorldXYM == nil {
				continue
			}
			distance := math.Hypot(location.PositionWorldXYM[0]-query.Near[0], location.PositionWorldXYM[1]-query.Near[1])
			if distance > query.RadiusM {
				continue
			}
			distance = math.Round(distance*10) / 10
			match.DistanceM = &distance
		}
		found = append(found, match)
	}
	slices.SortStableFunc(found, func(a, b Found) int {
		if query.Near != nil {
			return cmp.Compare(*a.DistanceM, *b.DistanceM)
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ClassName, b.ClassName))
	})
	return found
}

// Types counts the dump's locations by type, for a summary.
func (t *Terrain) Types() map[string]int {
	types := map[string]int{}
	for _, location := range t.Locations {
		types[location.Type]++
	}
	return types
}
