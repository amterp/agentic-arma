package gamedata

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

const musicFormat = "aarma-music-1"

type Music struct {
	Format string       `json:"format"`
	Source Source       `json:"source"`
	Tracks []MusicTrack `json:"tracks"`
}

type MusicTrack struct {
	ClassName    string   `json:"class_name"`
	DisplayName  string   `json:"display_name"`
	DurationS    *float64 `json:"duration_s"`
	MoodClass    string   `json:"mood_class"`
	MoodName     string   `json:"mood_name"`
	SourceAddons []string `json:"source_addons"`
	SourceMod    string   `json:"source_mod"`
	DLC          string   `json:"dlc"`
	TextCut      bool     `json:"text_cut,omitempty"`
}

func DumpMusic(ctx context.Context, trackPage, configPage Pager, source Source) (*Music, error) {
	rows, err := ReadClasses(ctx, trackPage, []string{protocol.MusicConfigClass},
		[]string{"name", "duration", "musicClass", "dlc", protocol.MusicSourceAddonsField, protocol.MusicSourceModField})
	if err != nil {
		return nil, err
	}
	moods, err := ReadClasses(ctx, configPage, []string{"CfgMusicClasses"}, []string{"displayName"})
	if err != nil && !isNoClass(err) {
		return nil, err
	}
	byClass := make(map[string]protocol.ConfigRow, len(moods))
	for _, mood := range moods {
		byClass[strings.ToLower(mood.ClassName)] = mood
	}
	dump := &Music{Format: musicFormat, Source: source, Tracks: make([]MusicTrack, 0, len(rows))}
	for _, row := range rows {
		values := row.Values
		if values[4].Kind != "a" || values[5].Kind != "s" {
			return nil, fmt.Errorf("the game returned invalid source metadata for music class %q", row.ClassName)
		}
		track := MusicTrack{
			ClassName: row.ClassName, DisplayName: text(values[0]), DurationS: musicDurationS(values[1]),
			MoodClass: text(values[2]), DLC: text(values[3]),
			SourceAddons: make([]string, 0, len(values[4].Items)), SourceMod: text(values[5]), TextCut: row.Cut,
		}
		for _, addon := range values[4].Items {
			if addon.Kind != "s" {
				return nil, fmt.Errorf("the game returned an invalid addon name for music class %q", row.ClassName)
			}
			track.SourceAddons = append(track.SourceAddons, addon.Text)
		}
		if mood, ok := byClass[strings.ToLower(track.MoodClass)]; ok {
			track.MoodClass = mood.ClassName
			track.MoodName = text(mood.Values[0])
			track.TextCut = track.TextCut || mood.Cut
		}
		dump.Tracks = append(dump.Tracks, track)
	}
	slices.SortFunc(dump.Tracks, func(a, b MusicTrack) int {
		return cmp.Compare(strings.ToLower(a.ClassName), strings.ToLower(b.ClassName))
	})
	return dump, nil
}

func musicDurationS(value protocol.Value) *float64 {
	if value.Kind != "n" {
		return nil
	}
	seconds, err := strconv.ParseFloat(value.Text, 64)
	if err != nil || seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return nil
	}
	return &seconds
}

func (m *Music) Find(query, mood string) []MusicTrack {
	needle := strings.ToLower(query)
	found := []MusicTrack{}
	for _, track := range m.Tracks {
		if mood != "" && !strings.EqualFold(track.MoodClass, mood) && !strings.EqualFold(track.MoodName, mood) {
			continue
		}
		if strings.Contains(strings.ToLower(track.ClassName), needle) || strings.Contains(strings.ToLower(track.DisplayName), needle) {
			found = append(found, track)
		}
	}
	return found
}

type MusicMood struct {
	ClassName   string `json:"class_name"`
	DisplayName string `json:"display_name"`
	Tracks      int    `json:"tracks"`
}

func (m *Music) Moods() []MusicMood {
	byClass := map[string]MusicMood{}
	for _, track := range m.Tracks {
		if track.MoodClass == "" {
			continue
		}
		key := strings.ToLower(track.MoodClass)
		mood, found := byClass[key]
		if !found {
			mood = MusicMood{ClassName: track.MoodClass, DisplayName: track.MoodName}
		}
		mood.Tracks++
		byClass[key] = mood
	}
	moods := make([]MusicMood, 0, len(byClass))
	for _, mood := range byClass {
		moods = append(moods, mood)
	}
	slices.SortFunc(moods, func(a, b MusicMood) int {
		return cmp.Compare(strings.ToLower(a.ClassName), strings.ToLower(b.ClassName))
	})
	return moods
}
