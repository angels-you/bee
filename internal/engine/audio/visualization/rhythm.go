package visualization

import (
	"context"
	"math"
)

// rhythm retains only peaks of the onset envelope.
type rhythm struct {
	peaks []attack
}

type attack struct {
	ms       int64
	strength float64
}

type events struct {
	Version    int      `json:"version"`
	BPM        *float64 `json:"bpm"`
	Confidence float64  `json:"confidence"`
	Beats      []int64  `json:"beats"`
	Downbeats  []int64  `json:"downbeats"`
	Onsets     []int64  `json:"onsets"`
	Strength   []int    `json:"beat_strength"`
}

// detect refines an attack to the largest local amplitude increase around
// the FFT center. Adjacent detections within 70 ms represent one attack.
func (a *rhythm) detect(pcm *Analyzer, start int64, strength float64) {
	if strength <= 0 {
		return
	}
	rate := int64(pcm.Options.SampleRate)
	radius := int64(pcm.Options.FFTSize / 2)
	pos := start
	var jump float64
	prev := pcm.at(max(0, start-radius) - 1)
	for i := max(0, start-radius); i < min(pcm.count, start+radius); i++ {
		pair := pcm.at(i)
		change := max(math.Abs(pair[0])-math.Abs(prev[0]), math.Abs(pair[1])-math.Abs(prev[1]))
		if change > jump {
			jump = change
			pos = i
		}
		prev = pair
	}
	if jump == 0 {
		return
	}
	p := attack{ms: (pos*1000 + rate/2) / rate, strength: strength}
	if len(a.peaks) > 0 {
		last := &a.peaks[len(a.peaks)-1]
		if p.ms-last.ms < 70 {
			if p.strength > last.strength && p.ms >= last.ms {
				*last = p
			}
			return
		}
	}
	a.peaks = append(a.peaks, p)
}

// track autocorrelates the sparse onset train on a millisecond grid.
// Only attacks supported by a chain of matching intervals become beats.
func (a *rhythm) track(ctx context.Context, fps int, duration int64) (events, error) {
	out := events{Version: 1, Beats: []int64{}, Downbeats: []int64{}, Onsets: []int64{}, Strength: []int{}}
	var corr [1051]float64
	var norm, peak float64
	for i, p := range a.peaks {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if p.ms >= duration {
			a.peaks = a.peaks[:i]
			break
		}
		out.Onsets = append(out.Onsets, p.ms)
		peak = max(peak, p.strength)
		norm += p.strength * p.strength
		for j := i - 1; j >= 0; j-- {
			lag := p.ms - a.peaks[j].ms
			if lag >= int64(len(corr)) {
				break
			}
			corr[lag] += p.strength * a.peaks[j].strength
		}
	}
	if len(a.peaks) < 4 || norm == 0 {
		return out, nil
	}

	// Triangular smoothing tolerates timing jitter without creating events.
	tolerance := int64(max(20, min(50, 1000/fps)))
	var period int64
	for lag := int64(300); lag <= 1000; lag++ {
		var score float64
		for d := -tolerance; d <= tolerance; d++ {
			score += corr[lag+d] * (1 - math.Abs(float64(d))/float64(tolerance))
		}
		score /= norm
		if score > out.Confidence {
			out.Confidence = min(1, score)
			period = lag
		}
	}
	if out.Confidence < 0.35 {
		return out, nil
	}

	// Dynamic programming picks the strongest consistent phase. Allow one
	// missed beat with a penalty, leaving the missing timestamp absent.
	scores := make([]float64, len(a.peaks))
	parent := make([]int, len(a.peaks))
	best := 0
	for i, p := range a.peaks {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		parent[i] = -1
		for j := i - 1; j >= 0; j-- {
			lag := p.ms - a.peaks[j].ms
			if lag > 2*period+tolerance {
				break
			}
			score := scores[j]
			if lag > period+tolerance {
				lag -= period
				score -= 0.5
			}
			if math.Abs(float64(lag-period)) <= float64(tolerance) && score > scores[i] {
				scores[i] = score
				parent[i] = j
			}
		}
		scores[i] += p.strength / peak
		if scores[i] > scores[best] {
			best = i
		}
	}

	var chain []int
	for i := best; i >= 0; i = parent[i] {
		chain = append(chain, i)
	}
	if len(chain) < 4 {
		out.Confidence = 0
		return out, nil
	}
	bpm := 60000 / float64(period)
	out.BPM = &bpm
	for i := len(chain) - 1; i >= 0; i-- {
		p := a.peaks[chain[i]]
		out.Beats = append(out.Beats, p.ms)
		out.Strength = append(out.Strength, int(math.Round(255*p.strength/peak)))
	}
	out.accents(period, tolerance)
	return out, nil
}

// accents accepts a meter only when the same phase is distinctly louder
// across at least three bars. Missing beats or ambiguous accents abstain.
func (a *events) accents(period, tolerance int64) {
	for i := 1; i < len(a.Beats); i++ {
		if a.Beats[i]-a.Beats[i-1] > period+tolerance {
			return
		}
	}
	for _, meter := range []int{3, 4} {
		if len(a.Beats) < 3*meter {
			continue
		}
		for phase := range meter {
			weakest, other := 255, 0
			for i, s := range a.Strength {
				if i%meter == phase {
					weakest = min(weakest, s)
				} else {
					other = max(other, s)
				}
			}
			if weakest < 64 || 2*weakest <= 3*other {
				continue
			}
			for i := phase; i < len(a.Beats); i += meter {
				a.Downbeats = append(a.Downbeats, a.Beats[i])
			}
			return
		}
	}
}
