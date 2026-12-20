package visualization

import "math"

// features shares positive spectral flux and its adaptive threshold with rhythm.
func (a *spectrum) features(pcm *Analyzer, v levels, start int64) {
	var delta float64
	for k := a.first; k <= a.last; k++ {
		magnitude := math.Sqrt(a.power[k])
		diff := max(0, magnitude-a.previous[k])
		delta += diff * diff
		a.previous[k] = magnitude
	}

	flux := math.Sqrt(delta)
	onset := max(0, flux-2*a.average-0.0001)
	a.average += (flux - a.average) * (1 - math.Exp(-2/float64(pcm.Options.FPS)))
	if pcm.Paths.Rhythm != "" {
		pcm.rhythm.detect(pcm, start, onset)
	}
	if pcm.Paths.Spectral == "" {
		return
	}

	a.frame = [8]byte{}
	if pcm.index != 0 {
		a.frame[1] = pcm.linear(flux)
	}
	a.frame[5] = pcm.linear(v.zcr)
	a.frame[6] = pcm.linear(onset)
	a.frame[7] = pcm.linear(pcm.ratio(v.peak, math.Sqrt(v.mean)) / 16)
	a.shape(pcm)
}

// shape measures power-weighted frequencies and flatness of the selected bins.
func (a *spectrum) shape(pcm *Analyzer) {
	var total, moment, logSum float64
	zero := false
	for k := a.first; k <= a.last; k++ {
		p := a.power[k]
		total += p
		moment += p * float64(k) * a.step
		if p == 0 {
			zero = true
		} else {
			logSum += math.Log(p)
		}
	}
	if total == 0 {
		return
	}

	centroid := moment / total
	var cumulative, variance, rolloff float64
	for k := a.first; k <= a.last; k++ {
		freq := float64(k) * a.step
		distance := freq - centroid
		variance += distance * distance * a.power[k]
		cumulative += a.power[k]
		if rolloff == 0 && cumulative >= 0.85*total {
			rolloff = freq
		}
	}

	limit := pcm.Options.MaxFreq
	a.frame[0] = pcm.linear(centroid / limit)
	a.frame[2] = pcm.linear(rolloff / limit)
	if !zero {
		n := float64(a.last - a.first + 1)
		a.frame[3] = pcm.linear(math.Exp(logSum/n) / (total / n))
	}
	a.frame[4] = pcm.linear(math.Sqrt(variance/total) / limit)
}
