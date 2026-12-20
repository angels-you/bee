package visualization

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/angels-you/bee/internal/config"
	"github.com/angels-you/bee/pkg/types/audio"
)

type fixture struct{ t *testing.T }

// analyzer uses the production defaults and private scratch directory.
func (a fixture) analyzer() *Analyzer {
	v := &Analyzer{Options: config.Defaults().Audio.Visualization, Dir: a.t.TempDir()}
	for name, p := range v.Paths.Paths {
		*p = "tracks/" + name
	}
	return v
}

// pcm generates float32 samples with a selectable relation between channels.
func (a fixture) pcm(n int, frequency, right float64) []byte {
	data := make([]byte, n*8)
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range n {
		var x float64
		switch frequency {
		case -1:
			x = rng.Float64() - 0.5
		case -2:
			if i%24000 == 5760 {
				x = 1
			}
		default:
			x = 0.5 * math.Sin(2*math.Pi*frequency*float64(i)/48000)
		}
		binary.LittleEndian.PutUint32(data[i*8:], math.Float32bits(float32(x)))
		binary.LittleEndian.PutUint32(data[i*8+4:], math.Float32bits(float32(x*right)))
	}
	return data
}

// run returns the actual artifacts for an independent reader.
func (a fixture) run(v *Analyzer, r io.Reader) map[string][]byte {
	a.t.Helper()
	err := v.Analyze(a.t.Context(), r)
	if err != nil {
		a.t.Fatal(err)
	}
	files := map[string][]byte{}
	for name, f := range v.Files {
		data, err := os.ReadFile(f.Local)
		if err != nil {
			a.t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

// TestSubsets compares the full plan with individual files and checks FFT work.
func TestSubsets(t *testing.T) {
	f := fixture{t}
	data := f.pcm(4411, 440, -1)
	full := f.analyzer()
	all := f.run(full, iotest.OneByteReader(bytes.NewReader(data)))
	if full.fft.transforms != 6 || len(all) != 9 {
		t.Fatal(full.fft.transforms, len(all))
	}
	for name := range all {
		v := f.analyzer()
		for field, key := range v.Paths.Paths {
			if field != name {
				*key = ""
			}
		}
		one := f.run(v, bytes.NewReader(data))
		if len(one) != 1 || !bytes.Equal(one[name], all[name]) {
			t.Errorf("mismatch in %s", name)
		}
		switch name {
		case "waveform", "stereo", "scope":
			if v.fft != nil {
				t.Error("unexpected FFT", name)
			}
		default:
			if v.fft.transforms != 6 {
				t.Error(name)
			}
		}
	}
	v := f.analyzer()
	v.Paths = audio.VisualizationOutput{Waveform: "a", Stereo: "b", Scope: "c"}
	f.run(v, bytes.NewReader(data))
	if v.fft != nil {
		t.Error("unexpected FFT")
	}
	for _, paths := range []audio.VisualizationOutput{{}, {Manifest: "visual"}} {
		v = f.analyzer()
		v.Paths = paths
		if v.NeedsPCM() || v.Analyze(t.Context(), nil) != nil || v.ring != nil {
			t.Fatal("unnecessary PCM")
		}
	}
}

// TestHeader verifies nonstandard frame sizes, offsets and a partial last frame.
func TestHeader(t *testing.T) {
	f := fixture{t}
	v := f.analyzer()
	v.Options.FFTBands = 91
	v.Options.MelBands = 17
	v.Options.ScopeSamples = 7
	v.Options.FPS = 29
	files := f.run(v, bytes.NewReader(f.pcm(4801, 440, 1)))
	data, err := v.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Files    map[string]File
		Duration int64 `json:"duration_ms"`
	}
	err = json.Unmarshal(data, &m)
	if err != nil || m.Duration != 100 || len(m.Files) != 9 || bytes.Contains(data, []byte(v.Dir)) {
		t.Fatal(err, string(data))
	}
	le := binary.LittleEndian
	sizes := []int{3, 91, 17, 9, 14, 7, 12, 8}
	for i, name := range []string{"waveform", "spectrum", "mel_spectrum", "energy", "scope", "stereo", "chroma", "spectral"} {
		raw := files[name]
		meta := m.Files[name]
		fps, count := 29, 3
		if i == 0 {
			fps, count = 100, 11
		}
		size := sizes[i]
		if string(raw[:4]) != "BVIS" || le.Uint16(raw[4:]) != 1 || int(le.Uint16(raw[6:])) != i+1 || int(le.Uint16(raw[8:])) != fps || le.Uint16(raw[10:]) != 2 ||
			int(le.Uint32(raw[12:])) != size || int(le.Uint32(raw[16:])) != count || le.Uint32(raw[20:]) != 48000 || le.Uint32(raw[24:]) != 100 || le.Uint32(raw[28:]) != 0 {
			t.Fatal(name, raw[:32])
		}
		if len(raw) != 32+count*size || meta.Size != int64(len(raw)) || meta.FrameSize != size || int(meta.Frames) != count || meta.FPS != fps || meta.Type != i+1 {
			t.Fatal(name, meta)
		}
	}
	if len(m.Files["spectrum"].Edges) != 92 || len(m.Files["mel_spectrum"].Peaks) != 17 {
		t.Fatal("band metadata")
	}
}

// TestSignals checks RMS calibration, pitch, signed fields and frequency bands.
func TestSignals(t *testing.T) {
	f := fixture{t}
	for freq, band := range map[int]int{50: 0, 440: 2, 1000: 3, 10000: 6} {
		v := f.analyzer()
		files := f.run(v, bytes.NewReader(f.pcm(12000, float64(freq), -1)))
		energy := files["energy"][32+27 : 32+36]
		if slices.Index(energy[2:], slices.Max(energy[2:])) != band || energy[0] < 225 || energy[0] > 227 || energy[1] != 236 || energy[2+band] < 224 {
			t.Fatal(freq, energy)
		}
		spec := files["spectrum"][32+192 : 32+256]
		idx := slices.Index(spec, slices.Max(spec))
		edges := v.Files["spectrum"].Edges
		if edges[idx] > float64(freq)+12 || edges[idx+1] < float64(freq)-12 {
			t.Fatal(freq, idx)
		}
		if freq == 440 {
			notes := files["chroma"][32+36 : 32+48]
			if slices.Index(notes, slices.Max(notes)) != 9 {
				t.Fatal(notes)
			}
		}
		stereo := files["stereo"][32:39]
		if stereo[2] != 0 || stereo[4] != 255 || int8(stereo[6]) != -127 {
			t.Fatal(stereo)
		}
		wave := files["waveform"][32:35]
		if int8(wave[0]) >= 0 || int8(wave[1]) <= 0 || wave[2] == 0 {
			t.Fatal(wave)
		}
	}
	mono := f.run(f.analyzer(), bytes.NewReader(f.pcm(5000, 440, 1)))
	if mono["stereo"][38] != 127 || mono["stereo"][36] != 0 {
		t.Fatal("mono correlation")
	}
	noise := f.run(f.analyzer(), bytes.NewReader(f.pcm(12000, -1, 0)))
	if int8(noise["stereo"][37]) != -127 || noise["spectral"][32+24+3] < 80 {
		t.Fatal("noise balance or flatness")
	}
}

// TestEvents checks silence, sparse attacks and true impulse times at 120 BPM.
func TestEvents(t *testing.T) {
	f := fixture{t}
	for _, n := range []int{512, 48000, 480000} {
		v := f.analyzer()
		files := f.run(v, bytes.NewReader(f.pcm(n, -2, 1)))
		var r events
		err := json.Unmarshal(files["rhythm"], &r)
		if err != nil || r.Downbeats == nil || len(r.Downbeats) != 0 || r.Confidence < 0 || r.Confidence > 1 {
			t.Fatal(err, r)
		}
		if n == 512 {
			for name, data := range files {
				if name != "rhythm" && !bytes.Equal(data[32:], make([]byte, len(data)-32)) {
					t.Errorf("silence: %s", name)
				}
			}
		}
		if n < 480000 {
			if r.BPM != nil || len(r.Beats) != 0 || len(r.Onsets) != n/24000 {
				t.Fatal(r)
			}
			continue
		}
		if r.BPM == nil || *r.BPM != 120 || len(r.Beats) != 20 || len(r.Strength) != 20 || !slices.Equal(r.Beats, r.Onsets) {
			t.Fatal(r)
		}
		for i, ms := range r.Beats {
			if ms != 120+500*int64(i) || r.Strength[i] > 255 {
				t.Fatal(r)
			}
		}
	}
}

// repeatedPCM is a bounded source with a deterministic signed sample at every index.
type repeatedPCM struct {
	index     int64
	remaining int64
}

func (a *repeatedPCM) Read(p []byte) (int, error) {
	if a.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p)/8, int(a.remaining))
	for i := range n {
		x := float32(a.index%127) / 127
		binary.LittleEndian.PutUint32(p[8*i:], math.Float32bits(x))
		binary.LittleEndian.PutUint32(p[8*i+4:], math.Float32bits(-x))
		a.index++
	}
	a.remaining -= int64(n)
	return 8 * n, nil
}

// TestLongClock reads the first, middle and last scope frames after 15 minutes.
func TestLongClock(t *testing.T) {
	f := fixture{t}
	v := f.analyzer()
	v.Paths = audio.VisualizationOutput{Scope: "scope"}
	v.Options.FPS = 29
	n := int64(48000*900 + 1)
	raw := f.run(v, &repeatedPCM{remaining: n})["scope"]
	count := (n*29 + 47999) / 48000
	if int64(len(raw)) != 32+512*count {
		t.Fatal(len(raw))
	}
	for _, i := range []int64{0, count / 2, count - 1} {
		off := 32 + 512*i + 256
		want := int8((i * 48000 / 29) % 127)
		if int8(raw[off]) != want || int8(raw[off+1]) != -want {
			t.Fatal(i, raw[off:off+2], want)
		}
	}
	if raw[32] != 0 || raw[len(raw)-1] != 0 {
		t.Fatal("padding")
	}
}

// TestSizes verifies the specified 180 s file lengths using real writes.
func TestSizes(t *testing.T) {
	f := fixture{t}
	v := f.analyzer()
	files := f.run(v, &repeatedPCM{remaining: 48000 * 180})
	for name, size := range map[string]int{"waveform": 54032, "spectrum": 345632, "mel_spectrum": 345632, "energy": 48632, "scope": 2764832, "stereo": 37832, "chroma": 64832, "spectral": 43232} {
		if len(files[name]) != size {
			t.Fatal(name, len(files[name]), size)
		}
	}
}

// TestReadErrors checks cancellation, a truncated pair and a broken pipe.
func TestReadErrors(t *testing.T) {
	f := fixture{t}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := f.analyzer().Analyze(ctx, bytes.NewReader(nil))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, reader := range []io.Reader{bytes.NewReader([]byte{1}), iotest.ErrReader(io.ErrClosedPipe)} {
		v := f.analyzer()
		err = v.Analyze(t.Context(), reader)
		if err == nil {
			t.Fatal("accepted incomplete PCM")
		}
		for _, file := range v.Files {
			if file.fd != nil {
				t.Fatal("unclosed writer")
			}
		}
	}
}

// TestAccents requires evidence for the meter and its phase.
func TestAccents(t *testing.T) {
	for _, meter := range []int{3, 4} {
		var r rhythm
		var want []int64
		for i := range 24 {
			p := attack{ms: int64(i * 500), strength: 0.5}
			if i%meter == 1 {
				p.strength = 1
				want = append(want, p.ms)
			}
			r.peaks = append(r.peaks, p)
		}
		out, err := r.track(t.Context(), 30, 12000)
		if err != nil || !slices.Equal(out.Downbeats, want) {
			t.Fatal(err, out)
		}
	}
}

// TestFinite checks PCM sanitization and analysis state before quantization.
func TestFinite(t *testing.T) {
	f := fixture{t}
	v := f.analyzer()
	data := make([]byte, 800)
	for i, bits := range []uint32{0x7fc00000, 0xff800000, 0x7f800000} {
		binary.LittleEndian.PutUint32(data[4*i:], bits)
	}
	files := f.run(v, bytes.NewReader(data))
	for _, pair := range v.ring {
		if pair != (sample{}) {
			t.Fatal(pair)
		}
	}
	for _, p := range v.fft.power {
		if math.IsNaN(p) || math.IsInf(p, 0) || p != 0 {
			t.Fatal(p)
		}
	}
	if v.fft.average != 0 || files["spectral"][33] != 0 {
		t.Fatal("nonzero initial flux")
	}
}

// TestLowBands verifies that partial bins contribute even below one bin width.
func TestLowBands(t *testing.T) {
	f := fixture{t}
	v := f.analyzer()
	v.Options.FFTBands = 256
	v.Options.MelBands = 512
	f.run(v, bytes.NewReader(f.pcm(2400, 50, 1)))
	for _, bank := range []bank{v.fft.log, v.fft.mel} {
		for i, filter := range bank.bands {
			if len(filter.weights) == 0 || !(slices.Max(filter.weights) > 0) {
				t.Fatal("empty filter", i)
			}
		}
	}
}
