# Audio visualization · BVIS v1

Send an [Audio Job](docs/jobs-audio.md) with explicit storage keys. For a minimal energy meter, use this request.

```json
{
  "id": "1001",
  "input": "https://example.org/song.flac",
  "playlist_path": "songs/1001/master.m3u8",
  "visualization": {"energy": "songs/1001/energy.bin"}
}
```

For the full set, replace the job's `visualization` value with this object.

```json
{
  "manifest": "songs/1001/visual.json",
  "waveform": "songs/1001/waveform.bin",
  "spectrum": "songs/1001/spectrum.bin",
  "mel_spectrum": "songs/1001/mel.bin",
  "energy": "songs/1001/energy.bin",
  "scope": "songs/1001/scope.bin",
  "stereo": "songs/1001/stereo.bin",
  "chroma": "songs/1001/chroma.bin",
  "rhythm": "songs/1001/rhythm.json",
  "spectral": "songs/1001/spectral.bin"
}
```

Omitted, null, empty and whitespace-only selections use the existing pipeline. Every nonblank key selects exactly one file. Keys must pass normal Bee validation, be distinct from all other job destinations and stay outside HLS rendition directories. A file cannot also be a parent directory of a visualization object or vice versa. The existing `wave_path` JSON and `result.waveform` peaks are independent. Existing duration and digital silence checks still apply.

**Protect scope as audio content.** It contains short, signed PCM excerpts. Bee uses the same configured store and permissions as for the track. Segment encryption covers HLS segments only. Restrict access to scope objects in storage and at the delivery layer, or omit the key. For a feed, omit both scope and Mel to reduce transfer.

## Worker settings

All values come from the worker environment. The job selects files only.

| Variable | Default | Range or meaning |
|---|---:|---|
| BEE_AUDIO_VIS_FPS | 30 | Frames/s for types 2–8 |
| BEE_AUDIO_VIS_WAVEFORM_FPS | 100 | Frames/s for type 1 |
| BEE_AUDIO_VIS_SAMPLE_RATE | 48000 | Stereo pairs/s, 1–768000 |
| BEE_AUDIO_VIS_FFT_SIZE | 4096 | Power of two, 4–1048576 |
| BEE_AUDIO_VIS_FFT_BANDS | 64 | Log bands N, 1–65535 |
| BEE_AUDIO_VIS_MEL_BANDS | 64 | Mel bands M, 1–65535 |
| BEE_AUDIO_VIS_SCOPE_SAMPLES | 256 | Pairs S, 1–1048576 |
| BEE_AUDIO_VIS_MIN_FREQ | 20 | Lower bound in Hz, positive |
| BEE_AUDIO_VIS_MAX_FREQ | 20000 | Above lower bound and at most half the sample rate |
| BEE_AUDIO_VIS_MIN_DB | -80 | Finite dB floor |
| BEE_AUDIO_VIS_MAX_DB | 0 | Finite dB ceiling above floor |

Both frame rates are positive integers up to 65535 and at most the sample rate. At the configured maximum duration, milliseconds and frame counts must fit uint32. The buffer limits bound individual allocations. Budget temporary space using the file length formula below, especially for high FPS and large scope windows.

## Timing and publication

One branch of the HLS FFmpeg graph supplies stereo float32 little-endian pairs after gain and rendition format conversion, before AAC padding. The branch uses the same mix as playback, duplicates a mono rendition and resamples to the visualization rate. All spectral outputs share one FFT per channel per frame. Waveform, stereo and scope alone skip FFT. Bee keeps a ring of PCM, writes buffered frames to job-local files and patches their headers at EOF. Rhythm retains a compact sequence of attacks.

Time zero is the beginning of playback. For T real pairs, rate R and frame rate F, the number of frames is `ceil(T*F/R)`. Frame i covers `[floor(i*R/F), min(T, floor((i+1)*R/F)))`. Only actual pairs contribute to interval metrics. FFT and scope windows of W pairs start at `floor(i*R/F) - floor(W/2)`, with zero padding outside the recording. Duration is `round(1000*T/R)` ms. Use the stored count even if the duration rounds down.

For every seek and playback update compute `clamp(floor(seconds*F), 0, count-1)` from the player clock. Skip empty files. For streaming, read the header once, check the total object length and use a byte range for the target frame. Interpolation, sensitivity, attack and release are client choices. Scope windows need not be contiguous.

The optional manifest is the last upload, after data files, rhythm and HLS have been published and verified. A manifest-only job uses probe duration, the configured analysis parameters and `"files":{}`, with no PCM branch. On success, `result.visualization` carries the cleaned storage keys for the selected files. It is omitted on failure or when no keys were requested. See [Go clients](docs/clients.md#audio-visualization). Total published bytes include visualization outputs. Analysis time is included in `encode`. The optional `visualization_manifest` metric covers final publication.

The JSON contains `version`, `duration_ms`, `sample_rate`, `channels`, `byte_order`, `header_size`, `min_db`, `max_db`, `fft_size`, `min_frequency`, `max_frequency`, window and normalization descriptions, and `files` keyed by selected field. Binary entries give `path`, `version`, `type`, `size`, `fps`, `frames`, `frame_size` plus applicable band or sample parameters. Rhythm gives `path`, `size`, `version` and `time_unit` of `ms`. The manifest excludes itself. Storage keys contain no generated credentials.

Failure of a required file fails the job. A failed data upload leaves any previous manifest in place. Temporary files are removed on exit. Storage writes are individual overwrites, with no rollback. Use fresh keys per version if an older manifest must continue pointing at an unchanged set during retries.

## Binary layout

Each file begins with exactly 32 bytes. Multibyte values are unsigned little-endian.

| Byte offset | Bytes | Field | v1 value |
|---:|---:|---|---|
| 0 | 4 | Magic | ASCII BVIS |
| 4 | 2 | Version | 1 |
| 6 | 2 | Type | 1–8 |
| 8 | 2 | FPS | F |
| 10 | 2 | Channels | 2 |
| 12 | 4 | FrameSize | Bytes per frame |
| 16 | 4 | FrameCount | Number of frames |
| 20 | 4 | SampleRate | R |
| 24 | 4 | DurationMS | Rounded milliseconds |
| 28 | 4 | Flags | 0 |

File length is `32 + FrameCount * FrameSize`. Frame i starts at `32 + i * FrameSize`. Offsets below are relative to this start, in bytes. Fields are uint8 except **signed** int8 values encoded in two's complement.

| Type and key | Size | Frame fields by offset | Typical use |
|---|---:|---|---|
| 1 waveform | 3 | 0 **min**, 1 **max**, 2 RMS | Seek bars and zoom |
| 2 spectrum | N | 0…N−1 log bands, low to high | Bars, rings, tunnels |
| 3 mel_spectrum | M | 0…M−1 Mel bands, low to high | Smooth surfaces |
| 4 energy | 9 | 0 RMS, 1 peak, 2 sub bass, 3 bass, 4 low mid, 5 mid, 6 high mid, 7 treble, 8 brilliance | Particles and camera |
| 5 scope | 2S | 2j **L**, 2j+1 **R** for j=0…S−1 | Oscilloscope and Lissajous figures |
| 6 stereo | 7 | 0 left, 1 right, 2 mid, 3 side, 4 width, 5 **balance**, 6 **correlation** | Parallax and width |
| 7 chroma | 12 | 0…11 C, C#, D, D#, E, F, F#, G, G#, A, A#, B | Harmonic color |
| 8 spectral | 8 | 0 centroid, 1 flux, 2 rolloff, 3 flatness, 4 bandwidth, 5 ZCR, 6 onset, 7 crest | Brightness and shaders |

## Signal and quantization

Unsigned linear values use `round(255 * clamp(x,0,1))`. Signed values use `round(127 * clamp(x,-1,1))`. Levels use the unsigned mapping on `(dB-minDB)/(maxDB-minDB)` with `20 log10(amplitude)` or `10 log10(power)`. Zero energy and zero-denominator ratios yield zero. All spectrum levels share the configured dB scale across frames.

* **Waveform and energy** use RMS `sqrt(mean((L²+R²)/2))`. Waveform extrema and the energy peak (largest absolute value) include both channels. Extrema and scope use the signed linear scale. RMS and peak use dB.
* **Stereo** uses dB RMS of L, R, mid `U=(L+R)/2` and side `V=(L-R)/2`. Width is linear `mean(V²)/(mean(U²)+mean(V²))`. Balance is `(r-l)/(r+l)` with channel RMS l and r. Correlation is `sum(L*R)/sqrt(sum(L²)*sum(R²))`.
* **FFT** uses a periodic Hann `w[j]=0.5-0.5*cos(2πj/W)`. Each channel's one-sided bin power is `|FFT(w*x)[k]|² / (W * sum(w²))`, doubled except DC and Nyquist. P is the average of the two powers. Bin k spans half a bin either side of `k*R/W`, clipped at DC and Nyquist. Bands integrate response over each bin and divide by its width before weighting P. Clip to the configured frequency range, then convert each power sum to dB.
* **Spectrum** uses log-spaced `edges_hz` between the configured limits. **Mel** uses M+2 equally spaced points on `2595 log10(1+Hz/700)`, stored in Hz as `edges_hz`. Consecutive triples define triangles linear in Hz with unit height at the middle point (`peaks_hz`), without area normalization.
* **Energy** uses rectangular bands with edges 20, 60, 250, 500, 2000, 4000, 6000 and 20000 Hz, left inclusive and right exclusive except the final inclusive upper bound. Unavailable bands yield zero.
* **Chroma** assigns each in-range positive bin center f to `round(69+12 log2(f/440)) mod 12`. Sum P across octaves, divide by total in-range power and encode linearly. Silence gives twelve zeros.

### Spectral descriptors

Use in-range bin centers f in Hz, weights P and total power E. All eight values use the unsigned linear mapping after the scaling below.

| Field | Computation | Input to quantizer |
|---|---|---|
| Centroid | C = sum(f P)/E in Hz | C/maxFreq |
| Flux | D = sqrt(sum(max(0, sqrt(P) − sqrt(previous P))²)), amplitude | D, first frame zero |
| Rolloff | First frequency reaching 85% of E | Hz/maxFreq |
| Flatness | Geometric mean of P divided by arithmetic mean, zero for any zero bin | Ratio |
| Bandwidth | sqrt(sum(P (f−C)²)/E) in Hz | Hz/maxFreq |
| ZCR | Sign changes within the interval across both channels divided by twice the number of adjacent pairs, zero counts as nonnegative | Fraction |
| Onset | max(0, D − 2A − 0.0001), A is the preceding exponential mean of D with 0.5 s time constant | Amplitude |
| Crest | Peak/RMS | Ratio/16 |

The attack detector starts with a zero spectrum and A=0 to allow an onset at time zero. The stored first flux byte is always zero.

### Rhythm JSON

`version` is 1. `onsets`, `beats` and `downbeats` are ordered millisecond timestamps. Each positive attack is refined to the largest increase of absolute channel amplitude inside the centered FFT window. Detections within 70 ms merge. This uses sample positions rather than the time the FFT window became available.

The detector searches a smoothed autocorrelation of onset strengths at 300–1000 ms lags (60–200 BPM). `confidence` is the peak score divided by total squared strength, limited to [0,1]. A score below 0.35 or fewer than four consistent attacks gives `bpm: null` and empty beat arrays. Onsets remain available. A weighted chain of actual attacks allows a missing beat without synthesizing it. `beat_strength` has one integer per beat, scaled to 0–255 relative to the strongest attack. Downbeats require a consistent accent phase across at least three complete groups of three or four beats, with every accent over 1.5 times the strongest offbeat and at least 64/255. Ambiguous meter or gaps leave the array empty. Tempo is a single estimate for the recording.

## Go reader

Pass a complete file and a fresh player time after every seek. The example checks the type-specific layout and bounds before multiplying. Convert signed fields with `int8(frame[offset])`.

```go
package bvis

import (
    "encoding/binary"
    "math"
)

func Frame(data []byte, seconds float64) ([]byte, bool) {
    if len(data) < 32 || string(data[:4]) != "BVIS" || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
        return nil, false
    }
    le := binary.LittleEndian
    kind, fps := le.Uint16(data[6:]), le.Uint16(data[8:])
    size, count := uint64(le.Uint32(data[12:])), uint64(le.Uint32(data[16:]))
    rate := le.Uint32(data[20:])
    if le.Uint16(data[4:]) != 1 || le.Uint16(data[10:]) != 2 || le.Uint32(data[28:]) != 0 ||
        fps == 0 || uint32(fps) > rate || size == 0 || count == 0 {
        return nil, false
    }
    widths := [...]uint64{0, 3, 0, 0, 9, 0, 7, 12, 8}
    if kind < 1 || int(kind) >= len(widths) || (kind == 5 && size%2 != 0) ||
        (widths[kind] != 0 && widths[kind] != size) {
        return nil, false
    }
    payload := uint64(len(data) - 32)
    if payload%size != 0 || payload/size != count {
        return nil, false
    }
    i := uint64(min(float64(count-1), math.Floor(max(0.0, seconds)*float64(fps))))
    offset := 32 + i*size
    return data[offset:offset+size:offset+size], true
}
```

## Swift reader

This version uses byte access and handles an unaligned Data slice. Use `Int8(bitPattern: frame[frame.startIndex + offset])` for signed fields.

```swift
import Foundation

func frame(_ data: Data, seconds: Double) -> Data? {
    guard seconds.isFinite, data.count >= 32,
          data.prefix(4).elementsEqual("BVIS".utf8) else { return nil }
    func u16(_ i: Int) -> UInt64 {
        let p = data.startIndex + i
        return UInt64(data[p]) | (UInt64(data[p + 1]) << 8)
    }
    func u32(_ i: Int) -> UInt64 {
        u16(i) | (u16(i + 2) << 16)
    }
    let kind = Int(u16(6)), fps = u16(8)
    let size = u32(12), count = u32(16)
    let widths: [UInt64] = [0, 3, 0, 0, 9, 0, 7, 12, 8]
    guard u16(4) == 1, u16(10) == 2, u32(28) == 0,
          fps > 0, fps <= u32(20), size > 0, count > 0,
          (1...8).contains(kind), kind != 5 || size % 2 == 0,
          widths[kind] == 0 || widths[kind] == size else { return nil }
    let payload = UInt64(data.count - 32)
    guard payload % size == 0, payload / size == count else { return nil }
    let target = floor(max(0, seconds) * Double(fps))
    let i = UInt64(min(Double(count - 1), target))
    let start = data.startIndex + Int(32 + i * size)
    return data.subdata(in: start..<(start + Int(size)))
}
```

## Measurements

Darwin arm64, Apple M1 Pro, Go 1.27.5, FFmpeg 8.1.1. Five jobs per profile, 3 s stereo WAV, two 64/128 kbit/s renditions, legacy waveform, loopback HTTP and in-memory storage. Feed selects all except scope and Mel. Per-job columns come from Go. CPU seconds (user + system) and peak RSS in bytes come from macOS `time -l` for the entire test invocation per profile including fixture setup and child processes. RSS is the reported maximum, not a sum of simultaneous process sizes. Small timing differences on this short fixture are noisy.

| Profile | ms/job | Go bytes/job | Allocations/job | CPU s/run | Peak RSS bytes |
|---|---:|---:|---:|---:|---:|
| Base | 390.2 | 1089289 | 4858 | 6.03 | 45072384 |
| Energy | 394.2 | 1509032 | 4916 | 6.05 | 44908544 |
| Feed | 398.3 | 1776369 | 5298 | 5.90 | 45039616 |
| All | 395.9 | 2006544 | 5455 | 6.00 | 44974080 |

```sh
for profile in Base Energy Feed All
do
  go test ./internal/engine -exec '/usr/bin/time -l' -run '^$' \
    -bench "^BenchmarkAudioVisualization$/^$profile$" -benchmem -benchtime=5x -count=1
done
```
