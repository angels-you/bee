package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/angels-you/bee/internal/testmedia/testaudio"
)

// TestPCM exercises post-gain mono duplication, FFmpeg failure and cancellation
// while the producer is still streaming.
func TestPCM(t *testing.T) {
	testaudio.Skip(t)
	dir := t.TempDir()
	source := testaudio.Generate(t, dir, testaudio.Opts{Name: "mono.wav", Channels: 1, Seconds: 2, Rate: 48000})
	opts := EncodeOptions{GainDB: -6, Bitrates: []int{64}, Channels: 1, SampleRate: 48000, SegmentSeconds: 1, PCMRate: 48000}
	var peak float64
	opts.PCM = func(ctx context.Context, r io.Reader) error {
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if len(data) != 2*48000*8 {
			return errors.New("wrong PCM length")
		}
		for i := 0; i < len(data); i += 8 {
			l := binary.LittleEndian.Uint32(data[i:])
			if l != binary.LittleEndian.Uint32(data[i+4:]) {
				return errors.New("channels differ")
			}
			peak = max(peak, math.Abs(float64(math.Float32frombits(l))))
		}
		return nil
	}
	err := bins.EncodeHLS(t.Context(), source, dir, opts)
	if err != nil || peak < 0.48 || peak > 0.51 {
		t.Fatal(err, peak)
	}

	err = bins.EncodeHLS(t.Context(), source+".missing", dir, opts)
	var toolErr *CommandError
	if !errors.As(err, &toolErr) {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.PCM = func(ctx context.Context, r io.Reader) error {
		_, err := io.CopyN(io.Discard, r, 8)
		if err != nil {
			return err
		}
		cancel()
		_, err = io.Copy(io.Discard, r)
		return err
	}
	err = bins.EncodeHLS(ctx, source, dir, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
