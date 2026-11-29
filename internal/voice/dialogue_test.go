package voice

import (
	"strings"
	"testing"
)

const sampleDialogue = `version: 1
topic: m01
speakers:
  hq: {voice: kokoro/bm_george, radio: true, style: calm}
  lead: {voice: kokoro/am_michael, speed_ratio: 1.1}
pronounce:
  kokoro:
    kavala: k ə v ˈɑ l ə
lines:
  - id: order_move
    speaker: hq
    text: Bravo Two, move to grid 047 132.
    spoken: Bravo Two, move to grid zero four seven, one three two.
  - id: moving
    speaker: lead
    text: "Moving to Kavala, \"now\"."
    style: urgent
`

func TestParseDialogue(t *testing.T) {
	dialogue, problems := ParseDialogue([]byte(sampleDialogue))
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if dialogue.Topic != "m01" || len(dialogue.Lines) != 2 {
		t.Fatalf("parsed %+v", dialogue)
	}
	hq, lead := dialogue.Speakers["hq"], dialogue.Speakers["lead"]
	if hq.Voice != "kokoro/bm_george" || !hq.Radio || hq.SpeedRatio != 1 || hq.Style != "calm" {
		t.Errorf("hq = %+v", hq)
	}
	if lead.SpeedRatio != 1.1 || lead.Radio {
		t.Errorf("lead = %+v", lead)
	}
	if got := dialogue.Pronounce["kokoro"]["kavala"]; got != "k ə v ˈɑ l ə" {
		t.Errorf("pronounce = %q", got)
	}
	first, second := dialogue.Lines[0], dialogue.Lines[1]
	if first.Spoken == "" || first.FileLine != 10 || second.Text != `Moving to Kavala, "now".` || second.Style != "urgent" {
		t.Errorf("lines = %+v", dialogue.Lines)
	}
}

func TestParseDialogueProblems(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"bad topic":      {strings.Replace(sampleDialogue, "topic: m01", "topic: 1st-mission", 1), "line 2: `topic` \"1st-mission\""},
		"device name":    {strings.Replace(sampleDialogue, "id: moving", "id: CON", 1), "Windows device name"},
		"unknown field":  {strings.Replace(sampleDialogue, "style: urgent", "volume: 2", 1), "unknown field \"volume\""},
		"bad voice":      {strings.Replace(sampleDialogue, "kokoro/bm_george", "george", 1), "must be `<backend>/<voice>`"},
		"slow":           {strings.Replace(sampleDialogue, "speed_ratio: 1.1", "speed_ratio: 3", 1), "at most 2"},
		"radio yes":      {strings.Replace(sampleDialogue, "radio: true", "radio: yes", 1), "true or false"},
		"stranger":       {strings.Replace(sampleDialogue, "speaker: lead", "speaker: nobody", 1), "\"nobody\" is not under `speakers`"},
		"case clash":     {strings.Replace(sampleDialogue, "id: moving", "id: Order_Move", 1), "ignoring case"},
		"upper word":     {strings.Replace(sampleDialogue, "kavala:", "Kavala:", 1), "one lowercase word"},
		"no version":     {strings.Replace(sampleDialogue, "version: 1\n", "", 1), "`version` is missing"},
		"version 2":      {strings.Replace(sampleDialogue, "version: 1", "version: 2", 1), "must be 1"},
		"number as text": {strings.Replace(sampleDialogue, "text: Bravo Two, move to grid 047 132.", "text: 12", 1), "must be text"},
		"empty":          {"", "the file is empty"},
		"backend twice":  {strings.Replace(sampleDialogue, "    kavala: k ə v ˈɑ l ə\n", "    kavala: k ə v ˈɑ l ə\n  kokoro:\n    agia: ˈɑ ɡ i ə\n", 1), "`pronounce.kokoro` appears twice"},
	}
	for name, c := range cases {
		_, problems := ParseDialogue([]byte(c.file))
		var all []string
		for _, problem := range problems {
			all = append(all, problem.String())
		}
		if !strings.Contains(strings.Join(all, "\n"), c.want) {
			t.Errorf("%s: problems %q, want one containing %q", name, all, c.want)
		}
	}
}

func TestSplitVoice(t *testing.T) {
	if backend, name, ok := SplitVoice("kokoro/am_michael"); !ok || backend != "kokoro" || name != "am_michael" {
		t.Errorf("SplitVoice = %q %q %v", backend, name, ok)
	}
	for _, bad := range []string{"kokoro", "/x", "a/b/c", "Kokoro/x"} {
		if _, _, ok := SplitVoice(bad); ok {
			t.Errorf("SplitVoice(%q) accepted", bad)
		}
	}
}
