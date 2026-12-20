package audio

import (
	"strings"

	"github.com/angels-you/bee/pkg/types/code"
)

// VisualizationOutput selects BVIS v1 files by storage key. No key is implicit.
// Scope contains excerpts of PCM and needs the same access policy as the track.
type VisualizationOutput struct {
	Manifest    string `json:"manifest,omitempty"`
	Waveform    string `json:"waveform,omitempty"`
	Spectrum    string `json:"spectrum,omitempty"`
	MelSpectrum string `json:"mel_spectrum,omitempty"`
	Energy      string `json:"energy,omitempty"`
	Scope       string `json:"scope,omitempty"`
	Stereo      string `json:"stereo,omitempty"`
	Chroma      string `json:"chroma,omitempty"`
	Rhythm      string `json:"rhythm,omitempty"`
	Spectral    string `json:"spectral,omitempty"`
}

// Paths iterates over the storage fields, in BVIS type order then JSON.
func (a *VisualizationOutput) Paths(yield func(string, *string) bool) {
	if a == nil {
		return
	}
	for _, field := range []struct {
		name string
		key  *string
	}{
		{"waveform", &a.Waveform}, {"spectrum", &a.Spectrum}, {"mel_spectrum", &a.MelSpectrum},
		{"energy", &a.Energy}, {"scope", &a.Scope}, {"stereo", &a.Stereo},
		{"chroma", &a.Chroma}, {"spectral", &a.Spectral}, {"rhythm", &a.Rhythm}, {"manifest", &a.Manifest},
	} {
		if !yield(field.name, field.key) {
			return
		}
	}
}

// validateVisualization cleans a private copy so validating a job value
// never changes paths shared with its caller.
func (a *Job) validateVisualization(taken map[string]string) *code.Error {
	if a.Visualization == nil {
		return nil
	}
	v := *a.Visualization
	for name, key := range v.Paths {
		*key = strings.TrimSpace(*key)
		if *key == "" {
			continue
		}

		clean := strings.TrimPrefix(*key, "/")
		for other, field := range taken {
			if strings.HasPrefix(clean, other+"/") || strings.HasPrefix(other, clean+"/") {
				return code.New(code.InvalidPath, "visualization."+name+" conflicts with "+field, nil)
			}
		}
		e := a.cleanKey("visualization."+name, key, taken)
		if e != nil {
			return e
		}
	}

	a.Visualization = nil
	if v != (VisualizationOutput{}) {
		a.Visualization = &v
	}
	return nil
}
