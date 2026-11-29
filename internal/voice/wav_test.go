package voice

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWAVRoundTrip(t *testing.T) {
	speech := Speech{PCM: []int16{0, 1000, -1000, 32767, -32768}, SampleRateHz: 24000}
	data, err := EncodeWAV(speech)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 44+2*len(speech.PCM) {
		t.Fatalf("encoded %d bytes, want a 44-byte header and the samples", len(data))
	}
	back, err := DecodeWAV(data)
	if err != nil {
		t.Fatal(err)
	}
	if back.SampleRateHz != 24000 || !slices.Equal(back.PCM, speech.PCM) {
		t.Fatalf("decoded %+v, want %+v", back, speech)
	}
}

func TestDecodeWAVSkipsChunksBeforeData(t *testing.T) {
	canonical, _ := EncodeWAV(Speech{PCM: []int16{5, 6, 7}, SampleRateHz: 22050})
	// Insert an odd-sized LIST chunk, with its pad byte, between fmt and data.
	var out bytes.Buffer
	out.Write(canonical[:36])
	out.WriteString("LIST")
	_ = binary.Write(&out, binary.LittleEndian, uint32(3))
	out.Write([]byte{'a', 'b', 'c', 0})
	out.Write(canonical[36:])
	speech, err := DecodeWAV(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(speech.PCM, []int16{5, 6, 7}) {
		t.Fatalf("decoded %v", speech.PCM)
	}
}

func TestDecodeWAVRefusesWhatItCannotPlay(t *testing.T) {
	good, _ := EncodeWAV(Speech{PCM: []int16{1, 2}, SampleRateHz: 24000})
	patch := func(offset int, value uint16) []byte {
		data := slices.Clone(good)
		binary.LittleEndian.PutUint16(data[offset:], value)
		return data
	}
	cases := map[string]struct {
		data []byte
		want string
	}{
		"not RIFF":    {[]byte("garbage that is long enough"), "not a RIFF"},
		"stereo":      {patch(22, 2), "channels"},
		"float":       {patch(20, 3), "format 3"},
		"24-bit":      {patch(34, 24), "24-bit"},
		"6 kHz":       {patch(24, 6000), "6000 Hz"},
		"no samples":  {good[:44], "no samples"},
		"no data":     {good[:36], "no data chunk"},
		"half sample": {append(slices.Clone(good[:40]), 3, 0, 0, 0, 1, 2, 3), "half a sample"},
	}
	for name, c := range cases {
		_, err := DecodeWAV(c.data)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
}

func TestSpeechDuration(t *testing.T) {
	speech := Speech{PCM: make([]int16, 36000), SampleRateHz: 24000}
	if got := speech.Duration(); got != 1500*time.Millisecond {
		t.Fatalf("Duration() = %v, want 1.5s", got)
	}
}
