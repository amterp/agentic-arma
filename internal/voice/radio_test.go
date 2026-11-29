package voice

import (
	"math"
	"slices"
	"testing"
)

func tone(frequencyHz float64, rate int, seconds float64) Speech {
	pcm := make([]int16, int(seconds*float64(rate)))
	for i := range pcm {
		pcm[i] = int16(10000 * math.Sin(2*math.Pi*frequencyHz*float64(i)/float64(rate)))
	}
	return Speech{PCM: pcm, SampleRateHz: rate}
}

func rms(pcm []int16) float64 {
	sum := 0.0
	for _, sample := range pcm {
		sum += float64(sample) * float64(sample)
	}
	return math.Sqrt(sum / float64(len(pcm)))
}

// voicePart drops the squelch bursts at each end, which have their own level.
func voicePart(s Speech) []int16 {
	start := int(radioOpenSquelch.Seconds() * float64(s.SampleRateHz))
	end := len(s.PCM) - int(radioCloseSquelch.Seconds()*float64(s.SampleRateHz))
	return s.PCM[start:end]
}

func TestRadioKeepsTheVoiceBandAndCutsTheRest(t *testing.T) {
	for _, rate := range []int{8000, 24000, 44100} {
		kept, err := Radio(tone(1000, rate, 1), 7)
		if err != nil {
			t.Fatal(err)
		}
		if rms(voicePart(kept)) < 0.3*32767 {
			t.Errorf("%d Hz: a 1 kHz tone came out at %.0f RMS", rate, rms(voicePart(kept)))
		}
		if len(kept.PCM) != len(tone(1000, rate, 1).PCM)+int(0.12*float64(rate))+int(0.2*float64(rate)) {
			t.Errorf("%d Hz: %d samples, want the line plus both squelch bursts", rate, len(kept.PCM))
		}
		// The compressor brings every output back to full scale, so the
		// cut is measured on the filter alone.
		filtered := toFloat(tone(60, rate, 1).PCM)
		for range 2 {
			highPass(float64(rate), radioLowCutHz).apply(filtered)
		}
		if ratio := rms(toPCM(filtered)) / rms(tone(60, rate, 1).PCM); ratio > 0.05 {
			t.Errorf("%d Hz: the high-pass left %.3f of a 60 Hz tone", rate, ratio)
		}
	}
}

func TestRadioIsDeterministic(t *testing.T) {
	a, _ := Radio(tone(800, 24000, 0.5), 42)
	b, _ := Radio(tone(800, 24000, 0.5), 42)
	c, _ := Radio(tone(800, 24000, 0.5), 43)
	if !slices.Equal(a.PCM, b.PCM) {
		t.Error("the same seed gave different audio")
	}
	if slices.Equal(a.PCM, c.PCM) {
		t.Error("a different seed gave the same squelch")
	}
}

func TestRadioRefusesAudioBelowEightKilohertz(t *testing.T) {
	if _, err := Radio(tone(800, 6000, 0.1), 1); err == nil {
		t.Fatal("6 kHz audio was accepted")
	}
}
