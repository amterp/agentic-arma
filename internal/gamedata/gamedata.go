// Package gamedata holds what was dumped from the user's own running game:
// the classes of the loaded modset and what identifies that modset. A dump
// stays in the user's cache and is never part of a mission or a repository.
package gamedata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/amterp/agentic-arma/internal/bridge/protocol"
)

// Mod is one loaded mod as the engine reported it.
type Mod struct {
	Name     string `json:"name"`
	Dir      string `json:"dir"`
	Hash     string `json:"hash"`
	Official bool   `json:"official"`
}

// Identity is what tells one loaded modset from another.
type Identity struct {
	VersionNumber int    `json:"version_number"`
	Build         int    `json:"build"`
	Branch        string `json:"branch"`
	// Language is part of the identity because display names are localized.
	Language string `json:"language"`
	// Mods are in the engine's load order, which can decide whose value wins.
	Mods []Mod `json:"mods"`
}

func IdentityOf(info protocol.GameInfoReply) Identity {
	identity := Identity{VersionNumber: info.VersionNumber, Build: info.Build, Branch: info.Branch, Language: info.Language}
	for _, mod := range info.Mods {
		identity.Mods = append(identity.Mods, Mod(mod))
	}
	return identity
}

// GameVersion is the version as the game's own log and launcher write it.
func (i Identity) GameVersion() string {
	return fmt.Sprintf("%d.%02d.%d", i.VersionNumber/100, i.VersionNumber%100, i.Build)
}

// Fingerprint is a digest of the identity. Two games with one fingerprint
// loaded the same build, language and mods in the same order.
func (i Identity) Fingerprint() string {
	// Branch is left out: the build number already names the binary.
	canonical, _ := json.Marshal(struct {
		Format        string
		VersionNumber int
		Build         int
		Language      string
		Mods          [][2]string
	}{"aarma-modset-1", i.VersionNumber, i.Build, i.Language, i.modKeys()})
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

func (i Identity) modKeys() [][2]string {
	keys := make([][2]string, 0, len(i.Mods))
	for _, mod := range i.Mods {
		keys = append(keys, [2]string{mod.Dir, mod.Hash})
	}
	return keys
}

// Unverified names the mods whose content the fingerprint cannot vouch
// for: the engine gave no hash for them. The engine gives none for the base
// game either, which the build number identifies.
func (i Identity) Unverified() []string {
	var names []string
	for _, mod := range i.Mods {
		if mod.Hash == "" && !mod.Official {
			names = append(names, mod.Name)
		}
	}
	return names
}

// Source says where a dump's data came from.
type Source struct {
	GameVersion       string    `json:"game_version"`
	ModsetFingerprint string    `json:"modset_fingerprint"`
	DumpedAt          time.Time `json:"dumped_at"`
	Identity          Identity  `json:"identity"`
}

func NewSource(identity Identity, now time.Time) Source {
	return Source{GameVersion: identity.GameVersion(), ModsetFingerprint: identity.Fingerprint(),
		DumpedAt: now.UTC().Truncate(time.Second), Identity: identity}
}

// Comparison is how a dump relates to a game that is running now.
type Comparison string

const (
	Match Comparison = "match"
	// Differs means the running game has another build, language or modset.
	Differs Comparison = "differs"
	// Unverified means the fingerprints agree and a mod in them has no hash,
	// so its content may have changed.
	Unverified    Comparison = "unverified"
	NoGameRunning Comparison = "no_game_running"
	// Unavailable means a game may be running and could not be asked.
	Unavailable Comparison = "unavailable"
	// OtherWorld means the running game has another terrain open than the
	// one a terrain dump is of.
	OtherWorld Comparison = "other_world"
)

// Compare relates a dump's source to the identity of a running game.
func (s Source) Compare(running Identity) Comparison {
	switch {
	case running.Fingerprint() != s.ModsetFingerprint:
		return Differs
	case len(running.Unverified()) > 0:
		return Unverified
	}
	return Match
}
