// Package visualization streams stereo float32 PCM into selected BVIS v1 files.
package visualization

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/angels-you/bee/internal/config"
	"github.com/angels-you/bee/pkg/types/audio"
)

// Analyzer belongs to one audio run. The engine owns and removes Dir.
type Analyzer struct {
	Options    config.Visualization
	Paths      audio.VisualizationOutput
	Dir        string
	DurationMS int64
	Files      map[string]*File

	ring             []sample
	count            int64
	waveIndex, index int64
	lookahead        int
	fft              *spectrum
	rhythm           rhythm
}

// NeedsPCM skips the entire analysis for metadata-only requests.
func (a *Analyzer) NeedsPCM() bool {
	paths := a.Paths
	paths.Manifest = ""
	return paths != (audio.VisualizationOutput{})
}

// Manifest describes only generated data files, using probe duration when
// no PCM was requested.
func (a *Analyzer) Manifest() ([]byte, error) {
	o := a.Options
	files := a.Files
	if files == nil {
		files = map[string]*File{}
	}
	return json.Marshal(map[string]any{
		"version":         1,
		"duration_ms":     a.DurationMS,
		"sample_rate":     o.SampleRate,
		"channels":        2,
		"byte_order":      "little",
		"header_size":     32,
		"min_db":          o.MinDB,
		"max_db":          o.MaxDB,
		"fft_size":        o.FFTSize,
		"min_frequency":   o.MinFreq,
		"max_frequency":   o.MaxFreq,
		"window":          "periodic Hann",
		"window_position": "centered on frame start, zero padded",
		"power":           "one-sided, divided by FFT size and sum of squared window, mean of L/R",
		"amplitude":       "20 log10, zero maps to zero",
		"chroma":          "nearest MIDI, A4=440 Hz, L1 normalized",
		"files":           files,
	})
}

// Analyze consumes the FFmpeg pipe, including a possible short final block.
func (a *Analyzer) Analyze(ctx context.Context, r io.Reader) error {
	if !a.NeedsPCM() {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	defer a.close()
	err := a.prepare()
	if err != nil {
		return err
	}

	var block [8192]byte
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, readErr := io.ReadFull(r, block[:])
		switch readErr {
		case nil, io.EOF, io.ErrUnexpectedEOF:
		default:
			return readErr
		}
		if n%8 != 0 {
			return errors.New("truncated stereo PCM pair")
		}

		for i := 0; i < n; i += 8 {
			var pair sample
			for ch := range pair {
				raw := binary.LittleEndian.Uint32(block[i+4*ch:])
				// Treat a non-finite float32 (all exponent bits set) as silence.
				if raw&0x7f800000 != 0x7f800000 {
					pair[ch] = float64(math.Float32frombits(raw))
				}
			}
			a.ring[a.count%int64(len(a.ring))] = pair
			a.count++
		}

		rate := int64(a.Options.SampleRate)
		a.DurationMS = (a.count*1000 + rate/2) / rate
		if a.DurationMS > math.MaxUint32 {
			return errors.New("duration exceeds BVIS uint32")
		}
		err = a.drain(ctx, readErr != nil)
		if err != nil {
			return err
		}
		if readErr != nil {
			break
		}
	}

	if a.count == 0 {
		return errors.New("no visualization PCM")
	}
	for name, f := range a.Files {
		err = f.finish(a.Options.SampleRate, a.DurationMS)
		if err != nil {
			return fmt.Errorf("visualization.%s: %w", name, err)
		}
	}
	if a.Paths.Rhythm != "" {
		err = a.writeRhythm(ctx)
		if err != nil {
			return fmt.Errorf("visualization.rhythm: %w", err)
		}
	}
	return nil
}

// needsFFT excludes the outputs computed entirely in the time domain.
func (a *Analyzer) needsFFT() bool {
	p := a.Paths
	return p.Spectrum != "" || p.MelSpectrum != "" || p.Energy != "" ||
		p.Chroma != "" || p.Spectral != "" || p.Rhythm != ""
}

// prepare selects the dependencies once and keeps only enough PCM for
// the largest window, one pending interval and the next block.
func (a *Analyzer) prepare() error {
	o := a.Options
	a.Files = make(map[string]*File)
	var window int
	if a.Paths.Scope != "" {
		window = o.ScopeSamples
	}
	if a.needsFFT() {
		window = max(window, o.FFTSize)
		a.fft = &spectrum{}
		a.fft.init(o, a.Paths)
	}
	a.lookahead = (window + 1) / 2
	interval := (o.SampleRate-1)/min(o.FPS, o.WaveformFPS) + 1
	a.ring = make([]sample, window+interval+1024)

	return a.openFiles()
}

// openFiles maps each requested binary field to its BVIS layout.
func (a *Analyzer) openFiles() error {
	o := a.Options

	for name, key := range a.Paths.Paths {
		if *key == "" || name == "manifest" || name == "rhythm" {
			continue
		}
		f := &File{Path: *key, Local: filepath.Join(a.Dir, name+".bin"), Version: 1, FPS: o.FPS}
		switch name {
		case "waveform":
			f.Type, f.FrameSize, f.FPS = 1, 3, o.WaveformFPS
		case "spectrum":
			f.Type, f.FrameSize, f.Bands = 2, o.FFTBands, o.FFTBands
			f.Scale, f.Edges = "log", a.fft.log.edges
		case "mel_spectrum":
			f.Type, f.FrameSize, f.Bands = 3, o.MelBands, o.MelBands
			f.Scale, f.Normalization = "mel-htk", "unit peak triangles, integrated over FFT bins"
			f.Edges = a.fft.mel.edges
			f.Peaks = f.Edges[1 : len(f.Edges)-1]
		case "energy":
			f.Type, f.FrameSize = 4, 9
			f.Edges = a.fft.energy.edges
		case "scope":
			f.Type, f.FrameSize = 5, 2*o.ScopeSamples
			f.Samples, f.Channels = o.ScopeSamples, 2
		case "stereo":
			f.Type, f.FrameSize = 6, 7
		case "chroma":
			f.Type, f.FrameSize = 7, 12
		case "spectral":
			f.Type, f.FrameSize = 8, 8
		}
		a.Files[name] = f
		err := f.open()
		if err != nil {
			return fmt.Errorf("visualization.%s: %w", name, err)
		}
	}
	return nil
}

// close releases any unfinished files on cancellation or failure.
func (a *Analyzer) close() {
	for _, f := range a.Files {
		if f.fd != nil {
			f.fd.Close()
			f.fd = nil
		}
	}
}

// writeRhythm saves the compact event list after full-track tempo estimation.
func (a *Analyzer) writeRhythm(ctx context.Context) error {
	result, err := a.rhythm.track(ctx, a.Options.FPS, a.DurationMS)
	if err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	f := &File{Path: a.Paths.Rhythm, Local: filepath.Join(a.Dir, "rhythm.json"), Size: int64(len(data)), TimeUnit: "ms", Version: 1}
	a.Files["rhythm"] = f
	return os.WriteFile(f.Local, data, 0600)
}
