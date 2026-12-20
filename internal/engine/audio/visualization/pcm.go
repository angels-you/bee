package visualization

import (
	"context"
	"fmt"
	"math"
)

type sample [2]float64

// drain advances both clocks by absolute sample positions. At EOF every
// start < N contributes one frame, including a partial last interval.
func (a *Analyzer) drain(ctx context.Context, eof bool) error {
	rate := int64(a.Options.SampleRate)
	wave := a.Files["waveform"]
	if wave != nil {
		fps := int64(wave.FPS)
		for {
			start := a.waveIndex * rate / fps
			end := (a.waveIndex + 1) * rate / fps
			if start >= a.count || (!eof && end > a.count) {
				break
			}

			a.waveform(wave.frame, start, min(end, a.count))
			err := wave.write()
			if err != nil {
				return fmt.Errorf("visualization.waveform: %w", err)
			}
			a.waveIndex++
		}
	}

	if len(a.Files) == 1 && wave != nil && a.Paths.Rhythm == "" {
		return nil
	}
	fps := int64(a.Options.FPS)
	for {
		start := a.index * rate / fps
		end := (a.index + 1) * rate / fps
		ready := max(end, start+int64(a.lookahead))
		if start >= a.count || (!eof && ready > a.count) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		err := a.process(start, min(end, a.count))
		if err != nil {
			return err
		}
		a.index++
	}
}

// at pads centered windows at the two ends of the track only.
func (a *Analyzer) at(i int64) sample {
	if i < 0 || i >= a.count {
		return sample{}
	}
	return a.ring[i%int64(len(a.ring))]
}

// process shares the interval and the stereo FFT across selected outputs.
func (a *Analyzer) process(start, end int64) error {
	var v levels
	if a.Paths.Energy != "" || a.Paths.Stereo != "" || a.Paths.Spectral != "" {
		v = a.measure(start, end)
	}
	if a.fft != nil {
		a.fft.transform(a, start)
		if a.Paths.Spectral != "" || a.Paths.Rhythm != "" {
			a.fft.features(a, v, start)
		}
	}

	for name, f := range a.Files {
		b := f.frame
		switch name {
		case "waveform":
			continue
		case "scope":
			first := start - int64(f.Samples/2)
			for i := range f.Samples {
				pair := a.at(first + int64(i))
				b[2*i], b[2*i+1] = a.signed(pair[0]), a.signed(pair[1])
			}
		case "stereo":
			a.stereo(b, v)
		case "energy":
			b[0], b[1] = a.power(v.mean), a.power(v.peak*v.peak)
			a.fft.energy.encode(a, b[2:])
		case "spectrum":
			a.fft.log.encode(a, b)
		case "mel_spectrum":
			a.fft.mel.encode(a, b)
		case "chroma":
			a.fft.chroma(a, b)
		case "spectral":
			copy(b, a.fft.frame[:])
		}
		err := f.write()
		if err != nil {
			return fmt.Errorf("visualization.%s: %w", name, err)
		}
	}
	return nil
}

// waveform keeps extrema of both channels even when the mono mix cancels.
func (a *Analyzer) waveform(b []byte, start, end int64) {
	lo, hi := math.MaxFloat64, -math.MaxFloat64
	var sum float64
	for i := start; i < end; i++ {
		pair := a.at(i)
		l, r := pair[0], pair[1]
		lo, hi = min(lo, l, r), max(hi, l, r)
		sum += l*l + r*r
	}
	b[0], b[1] = a.signed(lo), a.signed(hi)
	b[2] = a.power(sum / (2 * float64(end-start)))
}

type levels struct {
	left, right, mid, side, cross float64
	mean, peak, zcr               float64
}

// measure uses real interval samples only, independent of FFT padding.
func (a *Analyzer) measure(start, end int64) levels {
	var v levels
	prev := a.at(start)
	for i := start; i < end; i++ {
		pair := a.at(i)
		l, r := pair[0], pair[1]
		m, s := (l+r)/2, (l-r)/2
		v.left += l * l
		v.right += r * r
		v.mid += m * m
		v.side += s * s
		v.cross += l * r
		v.peak = max(v.peak, math.Abs(l), math.Abs(r))
		for ch, x := range pair {
			if (x < 0) != (prev[ch] < 0) {
				v.zcr++
			}
		}
		prev = pair
	}
	n := float64(end - start)
	v.left /= n
	v.right /= n
	v.mid /= n
	v.side /= n
	v.cross /= n
	v.mean = (v.left + v.right) / 2
	v.zcr /= 2 * max(1, n-1)
	return v
}

// stereo writes four RMS levels, width, signed balance and correlation.
func (a *Analyzer) stereo(b []byte, v levels) {
	b[0], b[1] = a.power(v.left), a.power(v.right)
	b[2], b[3] = a.power(v.mid), a.power(v.side)
	l, r := math.Sqrt(v.left), math.Sqrt(v.right)
	b[4] = a.linear(a.ratio(v.side, v.mid+v.side))
	b[5] = a.signed(a.ratio(r-l, r+l))
	b[6] = a.signed(a.ratio(v.cross, l*r))
}

// ratio defines all silent ratios as zero.
func (a *Analyzer) ratio(x, y float64) float64 {
	if y == 0 {
		return 0
	}
	return x / y
}

// power converts squared amplitude or band energy to dB.
func (a *Analyzer) power(p float64) byte {
	if p <= 0 {
		return 0
	}
	o := &a.Options
	return a.linear((10*math.Log10(p) - o.MinDB) / (o.MaxDB - o.MinDB))
}

// linear quantizes a unit interval.
func (a *Analyzer) linear(x float64) byte {
	return byte(math.Round(255 * max(0, min(1, x))))
}

// signed preserves polarity in a two's complement byte.
func (a *Analyzer) signed(x float64) byte {
	return byte(int8(math.Round(127 * max(-1, min(1, x)))))
}
