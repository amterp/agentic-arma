package voice

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/amterp/agentic-arma/internal/strictyaml"
	"github.com/amterp/agentic-arma/internal/workspace"
	"go.yaml.in/yaml/v3"
)

const (
	DialogueFormatVersion = 1
	MaxLines              = 500
	MaxTextCharacters     = 1000
	MinSpeedRatio         = 0.5
	MaxSpeedRatio         = 2.0
)

// Identifier is the form of a topic, speaker and line ID. Each becomes an Arma
// config class name, and topics and lines also become file names.
var Identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// Dialogue is one conversation topic: who speaks, and the lines in order.
type Dialogue struct {
	Topic    string
	Speakers map[string]Speaker
	// Pronounce maps a backend name to its lowercase words and their phonemes.
	Pronounce map[string]map[string]string
	Lines     []Line
}

type Speaker struct {
	// Voice is "<backend>/<voice>".
	Voice      string
	SpeedRatio float64
	Radio      bool
	Style      string
}

type Line struct {
	ID      string
	Speaker string
	// Text is the subtitle. Spoken, when set, is what the engine says instead.
	Text   string
	Spoken string
	Style  string
	// FileLine is where the line starts in the dialogue file.
	FileLine int
}

// SplitVoice splits "kokoro/am_michael" into its backend and voice names.
func SplitVoice(voice string) (backend, name string, ok bool) {
	backend, name, ok = strings.Cut(voice, "/")
	return backend, name, ok && BackendName.MatchString(backend) && BackendName.MatchString(name)
}

var (
	dialogueFields = []string{"version", "topic", "speakers", "pronounce", "lines"}
	speakerFields  = []string{"voice", "speed_ratio", "radio", "style"}
	lineFields     = []string{"id", "speaker", "text", "spoken", "style"}
)

// ParseDialogue reads a dialogue file. It returns every problem it finds, in
// file order; the dialogue is usable only when there are none.
func ParseDialogue(data []byte) (Dialogue, []strictyaml.Problem) {
	p := &dialogueParser{}
	root := p.Document(data, "Start with `version: 1`.", "Keep one topic per file and remove the `---`.")
	if root == nil {
		return Dialogue{}, p.Problems
	}
	dialogue := p.dialogue(root)
	return dialogue, p.Sorted()
}

type dialogueParser struct{ strictyaml.Parser }

func (p *dialogueParser) dialogue(root *yaml.Node) Dialogue {
	dialogue := Dialogue{Speakers: map[string]Speaker{}, Pronounce: map[string]map[string]string{}}
	fields, ok := p.Mapping(root, "the file", dialogueFields)
	if !ok {
		return dialogue
	}
	if node, found := p.Required(root, fields, "version", "Start the file with `version: 1`."); found {
		if node.Kind != yaml.ScalarNode || node.Style != 0 || node.Value != "1" {
			p.Problemf(node, "`version` must be 1, the only dialogue file format.")
		}
	}
	if node, found := p.Required(root, fields, "topic", "Name the conversation, such as `topic: m01`."); found {
		dialogue.Topic = p.identifier(node, "topic")
	}
	if node, found := p.Required(root, fields, "speakers", "List who speaks, each with a `voice`."); found {
		p.speakers(node, dialogue.Speakers)
	}
	if node, found := fields["pronounce"]; found {
		p.pronounce(node, dialogue.Pronounce)
	}
	if node, found := p.Required(root, fields, "lines", "List the lines, each with an `id`, `speaker` and `text`."); found {
		dialogue.Lines = p.lines(node, dialogue.Speakers)
	}
	return dialogue
}

func (p *dialogueParser) identifier(node *yaml.Node, what string) string {
	value, ok := p.String(node, what)
	if !ok {
		return ""
	}
	if !Identifier.MatchString(value) || !workspace.WindowsName(value) {
		p.Problemf(node, "`%s` %q must be a letter or underscore, then up to 63 letters, digits or underscores, and not a Windows device name such as CON. It becomes a class name and a file name.", what, value)
		return ""
	}
	return value
}

func (p *dialogueParser) speakers(node *yaml.Node, speakers map[string]Speaker) {
	if !p.Usable(node, "speakers") {
		return
	}
	if node.Kind != yaml.MappingNode || len(node.Content) == 0 {
		p.Problemf(node, "`speakers` must map each speaker's name to its settings, such as `hq: {voice: kokoro/bm_george}`.")
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		name := p.identifier(key, "speaker")
		if name == "" {
			continue
		}
		if _, seen := speakers[name]; seen {
			p.Problemf(key, "the speaker `%s` appears twice. Keep one.", name)
			continue
		}
		speaker, ok := p.speaker(value, name)
		if ok {
			speakers[name] = speaker
		}
	}
}

func (p *dialogueParser) speaker(node *yaml.Node, name string) (Speaker, bool) {
	speaker := Speaker{SpeedRatio: 1}
	what := "speaker `" + name + "`"
	fields, ok := p.Mapping(node, what, speakerFields)
	if !ok {
		return speaker, false
	}
	valid := true
	if voice, found := p.Required(node, fields, "voice", "Give a voice such as `kokoro/am_michael`; `aarma voice list` lists them."); found {
		value, _ := p.String(voice, "voice")
		if _, _, ok := SplitVoice(value); !ok {
			p.Problemf(voice, "`voice` %q must be `<backend>/<voice>`, such as `kokoro/am_michael`; `aarma voice list` lists them.", value)
			valid = false
		}
		speaker.Voice = value
	} else {
		valid = false
	}
	if speed, found := fields["speed_ratio"]; found {
		speaker.SpeedRatio = p.Number(speed, "speed_ratio", MinSpeedRatio, true, MaxSpeedRatio)
		if speaker.SpeedRatio == 0 {
			valid = false
		}
	}
	if radio, found := fields["radio"]; found {
		switch {
		case p.Plain(radio, "radio") && radio.Value == "true":
			speaker.Radio = true
		case p.Plain(radio, "radio") && radio.Value == "false":
		default:
			p.Problemf(radio, "`radio` must be true or false.")
			valid = false
		}
	}
	if style, found := fields["style"]; found {
		speaker.Style = p.text(style, "style")
	}
	return speaker, valid
}

func (p *dialogueParser) pronounce(node *yaml.Node, pronounce map[string]map[string]string) {
	if !p.Usable(node, "pronounce") {
		return
	}
	if node.Kind != yaml.MappingNode {
		p.Problemf(node, "`pronounce` must map a backend name to its words, such as `kokoro: {kavala: k ə v ˈɑ l ə}`.")
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, words := node.Content[i], node.Content[i+1]
		backend, _ := p.String(key, "pronounce")
		if !BackendName.MatchString(backend) {
			p.Problemf(key, "`pronounce` key %q must be a backend name such as `kokoro`.", backend)
			continue
		}
		if _, seen := pronounce[backend]; seen {
			p.Problemf(key, "`pronounce.%s` appears twice. Merge its words into one.", backend)
			continue
		}
		if !p.Usable(words, "pronounce."+backend) {
			continue
		}
		if words.Kind != yaml.MappingNode {
			p.Problemf(words, "`pronounce.%s` must map each word to its phonemes.", backend)
			continue
		}
		entries := map[string]string{}
		for j := 0; j+1 < len(words.Content); j += 2 {
			wordNode, phonemeNode := words.Content[j], words.Content[j+1]
			word, _ := p.String(wordNode, "word")
			phonemes, _ := p.String(phonemeNode, "phonemes")
			switch {
			case word == "" || word != strings.ToLower(word) || strings.ContainsFunc(word, unicode.IsSpace) || strings.ContainsFunc(word, unicode.IsControl):
				p.Problemf(wordNode, "the word %q must be one lowercase word, with no spaces.", word)
			case entries[word] != "":
				p.Problemf(wordNode, "the word `%s` appears twice. Keep one.", word)
			case strings.TrimSpace(phonemes) == "" || strings.ContainsFunc(phonemes, unicode.IsControl) || strings.ContainsAny(phonemes, "\t\n"):
				p.Problemf(phonemeNode, "the phonemes for `%s` must be one line of space-separated phonemes.", word)
			default:
				entries[word] = strings.Join(strings.Fields(phonemes), " ")
			}
		}
		pronounce[backend] = entries
	}
}

func (p *dialogueParser) lines(node *yaml.Node, speakers map[string]Speaker) []Line {
	if !p.Usable(node, "lines") {
		return nil
	}
	if node.Kind != yaml.SequenceNode || len(node.Content) == 0 {
		p.Problemf(node, "`lines` must be a list of lines, each starting with `- id:`.")
		return nil
	}
	if len(node.Content) > MaxLines {
		p.Problemf(node, "the file holds %d lines; at most %d fit in one topic. Split it into several topics.", len(node.Content), MaxLines)
		return nil
	}
	var lines []Line
	seen := map[string]bool{}
	for _, item := range node.Content {
		line, ok := p.line(item, speakers)
		if !ok {
			continue
		}
		folded := strings.ToLower(line.ID)
		if seen[folded] {
			p.Problemf(item, "the line id `%s` appears twice, ignoring case. Line ids name files, so each must differ by more than case.", line.ID)
			continue
		}
		seen[folded] = true
		lines = append(lines, line)
	}
	return lines
}

func (p *dialogueParser) line(node *yaml.Node, speakers map[string]Speaker) (Line, bool) {
	line := Line{FileLine: node.Line}
	fields, ok := p.Mapping(node, "a line", lineFields)
	if !ok {
		return line, false
	}
	valid := true
	if id, found := p.Required(node, fields, "id", "Give each line an id such as `order_move`."); found {
		line.ID = p.identifier(id, "id")
		valid = valid && line.ID != ""
	} else {
		valid = false
	}
	if speaker, found := p.Required(node, fields, "speaker", "Name one of the speakers."); found {
		name, _ := p.String(speaker, "speaker")
		if _, known := speakers[name]; !known {
			p.Problemf(speaker, "the speaker %q is not under `speakers`.", name)
			valid = false
		}
		line.Speaker = name
	} else {
		valid = false
	}
	if text, found := p.Required(node, fields, "text", "Give the line's subtitle as `text`."); found {
		line.Text = p.text(text, "text")
		valid = valid && line.Text != ""
	} else {
		valid = false
	}
	if spoken, found := fields["spoken"]; found {
		line.Spoken = p.text(spoken, "spoken")
		valid = valid && line.Spoken != ""
	}
	if style, found := fields["style"]; found {
		line.Style = p.text(style, "style")
	}
	return line, valid
}

// text reads one line of text with no control characters, which would break
// the conversation file and the engine's command line.
func (p *dialogueParser) text(node *yaml.Node, what string) string {
	value, ok := p.String(node, what)
	if !ok {
		return ""
	}
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		p.Problemf(node, "`%s` is empty.", what)
	case strings.ContainsFunc(value, unicode.IsControl):
		p.Problemf(node, "`%s` must be one line, with no tabs or control characters.", what)
	case len([]rune(value)) > MaxTextCharacters:
		p.Problemf(node, "`%s` is longer than %d characters. Split the line.", what, MaxTextCharacters)
	default:
		return value
	}
	return ""
}
