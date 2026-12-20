package visualization

import (
	"math"

	"github.com/angels-you/bee/internal/config"
	"github.com/angels-you/bee/pkg/types/audio"
	"gonum.org/v1/gonum/dsp/fourier"
)

// spectrum reuses one real FFT plan for both channels.
type spectrum struct {
	plan                  *fourier.FFT
	window, signal, power []float64
	coeff                 []complex128
	scale, step           float64
	first, last           int
	transforms            int64
	log, mel, energy      bank
	pitch                 []int
	previous              []float64
	average               float64
	frame                 [8]byte
}

// init prepares the periodic Hann window and the requested filter banks.
func (a *spectrum) init(o config.Visualization, p audio.VisualizationOutput) {
	n := o.FFTSize
	a.plan = fourier.NewFFT(n)
	a.window = make([]float64, n)
	a.signal = make([]float64, n)
	a.coeff = make([]complex128, n/2+1)
	a.power = make([]float64, len(a.coeff))
	a.step = float64(o.SampleRate) / float64(n)
	a.first = max(1, int(math.Ceil(o.MinFreq/a.step)))
	a.last = int(math.Floor(o.MaxFreq / a.step))

	var sum float64
	for i := range a.window {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
		a.window[i] = w
		sum += w * w
	}
	// Two channels averaged, positive frequencies doubled except DC/Nyquist.
	a.scale = 1 / (float64(n) * sum)

	if p.Spectrum != "" {
		edges := make([]float64, o.FFTBands+1)
		for i := range edges {
			x := float64(i) / float64(o.FFTBands)
			edges[i] = math.Exp((1-x)*math.Log(o.MinFreq) + x*math.Log(o.MaxFreq))
		}
		edges[0], edges[len(edges)-1] = o.MinFreq, o.MaxFreq
		a.log.build(o, a.step, edges, false)
	}
	if p.MelSpectrum != "" {
		edges := make([]float64, o.MelBands+2)
		lo, hi := math.Log1p(o.MinFreq/700), math.Log1p(o.MaxFreq/700)
		for i := range edges {
			x := float64(i) / float64(len(edges)-1)
			edges[i] = 700 * math.Expm1(lo+x*(hi-lo))
		}
		edges[0], edges[len(edges)-1] = o.MinFreq, o.MaxFreq
		a.mel.build(o, a.step, edges, true)
	}
	if p.Energy != "" {
		a.energy.build(o, a.step, []float64{20, 60, 250, 500, 2000, 4000, 6000, 20000}, false)
	}
	if p.Chroma != "" {
		a.pitch = make([]int, len(a.power))
		for k := a.first; k <= a.last; k++ {
			note := math.Round(69 + 12*math.Log2(float64(k)*a.step/440))
			a.pitch[k] = (int(note)%12 + 12) % 12
		}
	}
	if p.Spectral != "" || p.Rhythm != "" {
		a.previous = make([]float64, len(a.power))
	}
}

// transform combines powers, preserving signals in opposite phase.
func (a *spectrum) transform(pcm *Analyzer, start int64) {
	first := start - int64(len(a.window)/2)
	clear(a.power)
	for ch := range 2 {
		for i, w := range a.window {
			a.signal[i] = pcm.at(first + int64(i))[ch] * w
		}
		a.plan.Coefficients(a.coeff, a.signal)
		a.transforms++
		for k, c := range a.coeff {
			a.power[k] += (real(c)*real(c) + imag(c)*imag(c)) * a.scale
		}
	}
	a.power[0] *= 0.5
	a.power[len(a.power)-1] *= 0.5
}

// chroma folds octaves into pitch classes and normalizes total in-band power.
func (a *spectrum) chroma(pcm *Analyzer, b []byte) {
	var notes [12]float64
	var total float64
	for k := a.first; k <= a.last; k++ {
		notes[a.pitch[k]] += a.power[k]
		total += a.power[k]
	}
	for i, p := range notes {
		b[i] = pcm.linear(pcm.ratio(p, total))
	}
}

// bank stores only bins that overlap a band.
type bank struct {
	edges []float64
	bands []filter
}

type filter struct {
	start   int
	weights []float64
}

// build integrates rectangular or triangular response over each bin.
// Splitting at the Mel peak makes the trapezoid rule exact on both slopes.
func (a *bank) build(o config.Visualization, step float64, edges []float64, mel bool) {
	a.edges = edges
	n := len(edges) - 1
	if mel {
		n--
	}
	a.bands = make([]filter, n)
	for i := range a.bands {
		lo, hi := edges[i], edges[i+1]
		if mel {
			hi = edges[i+2]
		}
		left, right := max(lo, o.MinFreq), min(hi, o.MaxFreq)
		if right <= left {
			continue
		}

		f := &a.bands[i]
		f.start = int(math.Floor(left/step + 0.5))
		last := min(o.FFTSize/2, int(math.Floor(right/step+0.5)))
		f.weights = make([]float64, last-f.start+1)
		for j := range f.weights {
			center := float64(f.start+j) * step
			low := max(0, center-step/2)
			high := min(float64(o.SampleRate)/2, center+step/2)
			x, y := max(low, left), min(high, right)
			if y <= x {
				continue
			}
			area := y - x
			if mel {
				peak := edges[i+1]
				area = 0
				if x < peak && peak > lo {
					z := min(y, peak)
					area += (z - x) * ((x - lo) + (z - lo)) / (2 * (peak - lo))
				}
				if y > peak && hi > peak {
					z := max(x, peak)
					area += (y - z) * ((hi - z) + (hi - y)) / (2 * (hi - peak))
				}
			}
			f.weights[j] = area / (high - low)
		}
	}
}

// encode applies the bank before quantization.
func (a *bank) encode(pcm *Analyzer, b []byte) {
	for i, f := range a.bands {
		var sum float64
		for j, w := range f.weights {
			sum += pcm.fft.power[f.start+j] * w
		}
		b[i] = pcm.power(sum)
	}
}
