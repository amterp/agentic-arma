package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/amterp/agentic-arma/internal/gamelog"
	"github.com/amterp/agentic-arma/internal/playthrough"
	"github.com/amterp/ra"
)

func feedbackScreenshotsFlag(cmd *ra.Cmd) *string {
	return must(ra.NewString("screenshots-dir").SetOptional(true).SetFlagOnly(true).
		SetUsage("The game's Screenshots folder, if the feedback images are in a profile outside the usual locations.").Register(cmd))
}

type feedbackScreenshots struct {
	deps     Dependencies
	explicit string
	id       string
	dirs     []string
}

func (s *feedbackScreenshots) attach(events []playthrough.TimelineEvent) {
	for i := range events {
		s.resolve(&events[i])
	}
}

func (s *feedbackScreenshots) resolve(event *playthrough.TimelineEvent) {
	if event.ScreenshotSeq == 0 {
		return
	}
	fileName := s.id + "-" + strconv.FormatUint(uint64(event.ScreenshotSeq), 10) + ".png"
	event.Screenshot = &playthrough.FeedbackScreenshot{File: fileName}
	if s.dirs == nil {
		s.dirs = findScreenshotsDirs(s.deps, s.explicit)
	}
	relative := filepath.Join("aarma", "feedback", fileName)
	for _, dir := range s.dirs {
		if hasFeedbackPNG(dir, relative) {
			event.Screenshot.Path = filepath.Join(dir, relative)
			return
		}
	}
}

func findScreenshotsDirs(deps Dependencies, explicit string) []string {
	dirs := []string{}
	add := func(dir string) {
		if absolute, err := filepath.Abs(dir); err == nil && !slices.Contains(dirs, absolute) {
			dirs = append(dirs, absolute)
		}
	}
	if explicit != "" {
		add(explicit)
		return dirs
	}
	if local, err := deps.appData(); err == nil {
		profiles := []string{gamelog.ProfilePath(local, false), gamelog.PlayProfilePath(local)}
		if launch, err := readLaunchRecord(local); err == nil && launch != nil && launch.ManagedProfile &&
			!slices.Contains(profiles, launch.ReportDir) {
			profiles = append(profiles, launch.ReportDir)
		}
		if parallel, err := parallelProfiles(local); err == nil {
			profiles = append(profiles, parallel...)
		}
		for _, profile := range profiles {
			users := filepath.Join(profile, "Users")
			entries, _ := os.ReadDir(users)
			for _, entry := range entries {
				if entry.IsDir() {
					add(filepath.Join(users, entry.Name(), "Screenshots"))
				}
			}
		}
	}
	if deps.Game != nil {
		if documents, err := deps.Game.Documents(); err == nil {
			for _, profile := range gamelog.OwnProfileDirs(documents) {
				add(filepath.Join(profile, "Screenshots"))
			}
		}
	}
	return dirs
}

// The game creates the file before writing the PNG. Check the start and end
// of the file so a live watch can report a ready image without decoding it.
func hasFeedbackPNG(dir, relative string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	const pngStart = "\x89PNG\r\n\x1a\n"
	if err != nil || !info.Mode().IsRegular() || info.Size() < int64(len(pngStart)+len(pngEnd)) {
		return false
	}
	file, err := root.Open(relative)
	if err != nil {
		return false
	}
	defer file.Close()
	var start [len(pngStart)]byte
	if _, err := file.ReadAt(start[:], 0); err != nil || string(start[:]) != pngStart {
		return false
	}
	end := make([]byte, len(pngEnd))
	_, err = file.ReadAt(end, info.Size()-int64(len(end)))
	return err == nil && bytes.Equal(end, pngEnd)
}
