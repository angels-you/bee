package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/angels-you/bee/internal/testmedia/testbee"
	"github.com/angels-you/bee/pkg/types/audio"
	"github.com/angels-you/bee/pkg/types/code"
)

// visualPaths selects the regular feed or every output, including PCM excerpts.
func (a fixture) visualPaths(all bool) *audio.VisualizationOutput {
	p := &audio.VisualizationOutput{Manifest: "visual.json", Waveform: "wave.bin", Spectrum: "spectrum.bin", Energy: "level", Stereo: "stereo.bin", Chroma: "chroma.bin", Spectral: "spectral.bin", Rhythm: "rhythm"}
	if all {
		p.Scope = "scope.bin"
		p.MelSpectrum = "mel.bin"
	}
	return p
}

// TestAudioVisualization exercises the actual HLS graph and publication order.
func TestAudioVisualization(t *testing.T) {
	f := fixture{}
	f.init(t)
	b := f.bench
	j := b.Audio("visual", "track")
	j.Options.Normalize = true
	j.Visualization = &audio.VisualizationOutput{Energy: "track/64/init.mp4"}
	_, err := b.Engine.Audio(t.Context(), j)
	if f.codeOf(err) != code.InvalidPath || b.Store.Puts() != 0 {
		t.Fatal(err)
	}

	j.Visualization = &audio.VisualizationOutput{Manifest: "visual.json"}
	baseline, err := b.Engine.Audio(t.Context(), j)
	if err != nil {
		t.Fatal(err)
	}
	if baseline.Visualization == nil || *baseline.Visualization != *j.Visualization {
		t.Fatal("manifest-only result", baseline.Visualization)
	}
	previous, _ := b.Store.Get("visual.json")
	if !bytes.Contains(previous.Data, []byte(`"files":{}`)) {
		t.Fatal(string(previous.Data))
	}
	segment, _ := b.Store.Get("track/64/seg_0000.m4s")

	j.Visualization = f.visualPaths(true)
	b.Store.Fail = map[string]error{"level": errors.New("disk full")}
	failed, err := b.Engine.Audio(t.Context(), j)
	if failed.Visualization != nil || f.codeOf(err) != code.StorageUnavailable || !strings.Contains(failed.Error.Message, "visualization.energy") {
		t.Fatal(err)
	}
	current, _ := b.Store.Get("visual.json")
	if !bytes.Equal(previous.Data, current.Data) {
		t.Fatal("manifest changed on failure")
	}

	b.Store.Fail = nil
	res, err := b.Engine.Audio(t.Context(), j)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := b.Store.Get("track/64/seg_0000.m4s")
	if len(segment.Data) == 0 || !bytes.Equal(encoded.Data, segment.Data) || !bytes.Equal(res.Waveform, baseline.Waveform) {
		t.Fatal("HLS or legacy waveform changed")
	}
	if b.Store.LastPut != "visual.json" {
		t.Fatal("last upload", b.Store.LastPut)
	}

	current, _ = b.Store.Get("visual.json")
	var m struct {
		Duration int `json:"duration_ms"`
		Files    map[string]struct {
			Path string
			Size int
		}
	}
	err = json.Unmarshal(current.Data, &m)
	if err != nil || m.Duration != 3000 || len(m.Files) != 9 {
		t.Fatal(err, string(current.Data))
	}
	for name, file := range m.Files {
		obj, ok := b.Store.Get(file.Path)
		mime := "application/octet-stream"
		if name == "rhythm" {
			mime = "application/json"
		}
		if !ok || len(obj.Data) != file.Size || obj.ContentType != mime {
			t.Fatal(name, file)
		}
	}
	var size int64
	for _, key := range b.Store.Keys() {
		obj, _ := b.Store.Get(key)
		size += int64(len(obj.Data))
	}
	if size != res.Size {
		t.Fatal(size, res.Size)
	}
	files, err := os.ReadDir(b.Config.TempDir)
	if err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	f.noSecret()
}

// BenchmarkAudioVisualization includes download, FFmpeg, verification and storage.
func BenchmarkAudioVisualization(b *testing.B) {
	f := fixture{}
	bench := &testbee.Bench{T: b}
	bench.Start()
	j := bench.Audio("bench", "track")
	for _, profile := range []struct {
		name  string
		paths *audio.VisualizationOutput
	}{
		{"Base", nil}, {"Energy", &audio.VisualizationOutput{Energy: "energy.bin"}}, {"Feed", f.visualPaths(false)}, {"All", f.visualPaths(true)},
	} {
		b.Run(profile.name, func(b *testing.B) {
			j.Visualization = profile.paths
			b.ReportAllocs()
			for b.Loop() {
				_, err := bench.Engine.Audio(context.Background(), j)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
