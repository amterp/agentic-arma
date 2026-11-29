package playthrough

import "time"

// The CLI removes recordings of previews a bridge request started, which is
// every `aarma test`, so an agent's test runs cannot fill the store and keep
// a person's next playthrough from being recorded. One is removed only when
// it is both beyond the newest TestRecordingsKept of its origin and older
// than TestRecordingMaxAge, and never when it holds feedback.
const (
	TestRecordingsKept  = 200
	TestRecordingMaxAge = 14 * 24 * time.Hour
)

// Removed counts what a pruning pass took away.
type Removed struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// PruneTestRecordings removes old recordings of bridge-started previews. It
// reads no file unless the store holds a recording that is both old and
// beyond the newest TestRecordingsKept of all origins, and then only first
// lines, plus the whole of each file it is about to remove, to look for
// feedback. A recording that cannot be read or removed is left alone.
func (s Store) PruneTestRecordings(now time.Time) Removed {
	entries, err := s.Entries()
	if err != nil {
		return Removed{}
	}
	old := func(entry Entry) bool { return now.Sub(entry.StartedAt) > TestRecordingMaxAge }
	candidates := false
	for i := TestRecordingsKept; i < len(entries) && !candidates; i++ {
		candidates = old(entries[i])
	}
	if !candidates {
		return Removed{}
	}
	var removed Removed
	rank := 0
	for _, entry := range entries {
		_, open, err := s.Header(entry.ID)
		if err != nil || Origin(open) != OriginBridgePreview {
			continue
		}
		if rank++; rank <= TestRecordingsKept || !old(entry) {
			continue
		}
		if has, err := s.HasFeedback(entry.ID); err != nil || has {
			continue
		}
		if s.Remove(entry.ID) == nil {
			removed.Count++
			removed.Bytes += entry.SizeBytes
		}
	}
	return removed
}
