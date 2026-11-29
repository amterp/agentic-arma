package voice

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// The sample rates a backend may return. Below 8 kHz speech loses the band the
// radio effect keeps; above 96 kHz is no format a TTS engine writes.
const (
	MinSampleRateHz = 8000
	MaxSampleRateHz = 96000
)

// Speech is one synthesized line: mono 16-bit samples at one rate.
type Speech struct {
	PCM          []int16
	SampleRateHz int
}

// Duration is how long the line plays.
func (s Speech) Duration() time.Duration {
	if s.SampleRateHz <= 0 {
		return 0
	}
	return time.Duration(len(s.PCM)) * time.Second / time.Duration(s.SampleRateHz)
}

func (s Speech) check() error {
	switch {
	case s.SampleRateHz < MinSampleRateHz || s.SampleRateHz > MaxSampleRateHz:
		return fmt.Errorf("the audio is at %d Hz; it must be %d-%d Hz", s.SampleRateHz, MinSampleRateHz, MaxSampleRateHz)
	case len(s.PCM) == 0:
		return errors.New("the audio holds no samples")
	}
	return nil
}

// EncodeWAV writes a canonical 44-byte-header PCM WAV.
func EncodeWAV(s Speech) ([]byte, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	dataBytes := len(s.PCM) * 2
	var out bytes.Buffer
	out.Grow(44 + dataBytes)
	le := binary.LittleEndian
	out.WriteString("RIFF")
	_ = binary.Write(&out, le, uint32(36+dataBytes))
	out.WriteString("WAVEfmt ")
	_ = binary.Write(&out, le, uint32(16))               // fmt chunk size
	_ = binary.Write(&out, le, uint16(1))                // PCM
	_ = binary.Write(&out, le, uint16(1))                // mono
	_ = binary.Write(&out, le, uint32(s.SampleRateHz))   // sample rate
	_ = binary.Write(&out, le, uint32(s.SampleRateHz*2)) // byte rate
	_ = binary.Write(&out, le, uint16(2))                // block align
	_ = binary.Write(&out, le, uint16(16))               // bits per sample
	out.WriteString("data")
	_ = binary.Write(&out, le, uint32(dataBytes))
	_ = binary.Write(&out, le, s.PCM)
	return out.Bytes(), nil
}

// DecodeWAV reads a 16-bit PCM mono WAV. It skips chunks it does not need, such
// as LIST and fact, because engines write them before or after the data.
func DecodeWAV(data []byte) (Speech, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return Speech{}, errors.New("not a RIFF WAVE file")
	}
	le := binary.LittleEndian
	var (
		format, channels, bits uint16
		rate                   uint32
		haveFormat             bool
		samples                []byte
		haveData               bool
	)
	rest := data[12:]
	for len(rest) >= 8 {
		id := string(rest[0:4])
		size := le.Uint32(rest[4:8])
		rest = rest[8:]
		if uint64(size) > uint64(len(rest)) {
			// A writer that streams the data and never goes back to fill in
			// its size leaves a placeholder; take what the file holds.
			if id != "data" {
				return Speech{}, fmt.Errorf("the %q chunk runs past the end of the file", id)
			}
			size = uint32(len(rest))
		}
		body := rest[:size]
		switch id {
		case "fmt ":
			if size < 16 {
				return Speech{}, errors.New("the fmt chunk is too short")
			}
			format, channels = le.Uint16(body[0:2]), le.Uint16(body[2:4])
			rate, bits = le.Uint32(body[4:8]), le.Uint16(body[14:16])
			haveFormat = true
		case "data":
			samples, haveData = body, true
		}
		advance := uint64(size) + uint64(size&1) // chunks are padded to even sizes
		if advance > uint64(len(rest)) {
			advance = uint64(len(rest))
		}
		rest = rest[advance:]
	}
	switch {
	case !haveFormat:
		return Speech{}, errors.New("the WAV has no fmt chunk")
	case !haveData:
		return Speech{}, errors.New("the WAV has no data chunk")
	case format != 1:
		return Speech{}, fmt.Errorf("the WAV is format %d; only PCM (1) is read", format)
	case channels != 1:
		return Speech{}, fmt.Errorf("the WAV has %d channels; it must be mono", channels)
	case bits != 16:
		return Speech{}, fmt.Errorf("the WAV has %d-bit samples; it must be 16-bit", bits)
	case len(samples)%2 != 0:
		return Speech{}, errors.New("the WAV data ends in half a sample")
	}
	pcm := make([]int16, len(samples)/2)
	if err := binary.Read(bytes.NewReader(samples), le, pcm); err != nil && !errors.Is(err, io.EOF) {
		return Speech{}, err
	}
	speech := Speech{PCM: pcm, SampleRateHz: int(rate)}
	if err := speech.check(); err != nil {
		return Speech{}, err
	}
	return speech, nil
}
