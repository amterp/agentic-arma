package voice

import (
	"math"
	"math/rand/v2"
	"time"
)

const (
	radioLowCutHz         = 300
	radioHighCutHz        = 3000
	radioThresholdDB      = -20
	radioRatio            = 4
	radioAttack           = 5 * time.Millisecond
	radioRelease          = 50 * time.Millisecond
	radioDrive            = 2.0
	radioOpenSquelch      = 120 * time.Millisecond
	radioCloseSquelch     = 200 * time.Millisecond
	radioSquelchAmplitude = 0.15
)

// Radio makes a line sound as if heard over a field radio: a band limited to
// what a voice channel carries, compression, light saturation, and a burst of
// noise as the channel opens and closes. seed fixes the noise, so the same
// line always produces the same file.
func Radio(s Speech, seed uint64) (Speech, error) {
	if err := s.check(); err != nil {
		return Speech{}, err
	}
	rate := float64(s.SampleRateHz)
	voice := toFloat(s.PCM)
	band := func(samples []float64) {
		for range 2 {
			highPass(rate, radioLowCutHz).apply(samples)
			lowPass(rate, radioHighCutHz).apply(samples)
		}
	}
	band(voice)
	compress(voice, rate)
	for i, x := range voice {
		voice[i] = math.Tanh(radioDrive*x) / math.Tanh(radioDrive)
	}

	random := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	noise := func(length time.Duration) []float64 {
		samples := make([]float64, int(length.Seconds()*rate))
		for i := range samples {
			samples[i] = (random.Float64()*2 - 1) * radioSquelchAmplitude
		}
		band(samples)
		return samples
	}
	out := append(noise(radioOpenSquelch), voice...)
	out = append(out, noise(radioCloseSquelch)...)
	return Speech{PCM: toPCM(out), SampleRateHz: s.SampleRateHz}, nil
}

// biquad is a second-order filter from the Audio EQ Cookbook
// (https://www.w3.org/TR/audio-eq-cookbook/), with coefficients normalized by a0.
type biquad struct{ b0, b1, b2, a1, a2 float64 }

func lowPass(rate, cutoff float64) biquad {
	w, alpha := cookbook(rate, cutoff)
	cos := math.Cos(w)
	return normalized((1-cos)/2, 1-cos, (1-cos)/2, 1+alpha, -2*cos, 1-alpha)
}

func highPass(rate, cutoff float64) biquad {
	w, alpha := cookbook(rate, cutoff)
	cos := math.Cos(w)
	return normalized((1+cos)/2, -(1 + cos), (1+cos)/2, 1+alpha, -2*cos, 1-alpha)
}

// butterworthQ gives the flattest pass band a second-order filter can have.
const butterworthQ = 1 / math.Sqrt2

func cookbook(rate, cutoff float64) (w, alpha float64) {
	w = 2 * math.Pi * cutoff / rate
	return w, math.Sin(w) / (2 * butterworthQ)
}

func normalized(b0, b1, b2, a0, a1, a2 float64) biquad {
	return biquad{b0 / a0, b1 / a0, b2 / a0, a1 / a0, a2 / a0}
}

func (f biquad) apply(samples []float64) {
	var x1, x2, y1, y2 float64
	for i, x := range samples {
		y := f.b0*x + f.b1*x1 + f.b2*x2 - f.a1*y1 - f.a2*y2
		x2, x1, y2, y1 = x1, x, y1, y
		samples[i] = y
	}
}

// compress lowers what is above the threshold by the ratio, following the
// level with a fast attack and a slower release, then brings the peak back to
// full scale.
func compress(samples []float64, rate float64) {
	attack := math.Exp(-1 / (radioAttack.Seconds() * rate))
	release := math.Exp(-1 / (radioRelease.Seconds() * rate))
	threshold := math.Pow(10, radioThresholdDB/20.0)
	envelope, peak := 0.0, 0.0
	for i, x := range samples {
		level := math.Abs(x)
		coefficient := release
		if level > envelope {
			coefficient = attack
		}
		envelope = coefficient*envelope + (1-coefficient)*level
		gain := 1.0
		if envelope > threshold {
			gain = math.Pow(envelope/threshold, 1.0/radioRatio-1)
		}
		samples[i] = x * gain
		peak = math.Max(peak, math.Abs(samples[i]))
	}
	if peak > 0 {
		for i := range samples {
			samples[i] /= peak
		}
	}
}

func toFloat(pcm []int16) []float64 {
	out := make([]float64, len(pcm))
	for i, sample := range pcm {
		out[i] = float64(sample) / 32768
	}
	return out
}

func toPCM(samples []float64) []int16 {
	out := make([]int16, len(samples))
	for i, x := range samples {
		out[i] = int16(math.Round(math.Max(-1, math.Min(1, x)) * 32767))
	}
	return out
}
