package config

import (
	"errors"
	"math"
	"time"
)

// Visualization holds the worker-wide BVIS v1 analysis settings.
type Visualization struct {
	FPS          int     `env:"FPS"`
	WaveformFPS  int     `env:"WAVEFORM_FPS"`
	SampleRate   int     `env:"SAMPLE_RATE"`
	FFTSize      int     `env:"FFT_SIZE"`
	FFTBands     int     `env:"FFT_BANDS"`
	MelBands     int     `env:"MEL_BANDS"`
	ScopeSamples int     `env:"SCOPE_SAMPLES"`
	MinFreq      float64 `env:"MIN_FREQ"`
	MaxFreq      float64 `env:"MAX_FREQ"`
	MinDB        float64 `env:"MIN_DB"`
	MaxDB        float64 `env:"MAX_DB"`
}

// defaults selects the standard BVIS profile.
func (a *Visualization) defaults() {
	a.FPS = 30
	a.WaveformFPS = 100
	a.SampleRate = 48000
	a.FFTSize = 4096
	a.FFTBands = 64
	a.MelBands = 64
	a.ScopeSamples = 256
	a.MinFreq = 20
	a.MaxFreq = 20000
	a.MinDB = -80
}

// validate bounds working buffers and checks that a whole track fits BVIS.
func (a Visualization) validate(duration time.Duration) (errs []error) {
	if a.SampleRate < 1 || a.SampleRate > 768000 {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_SAMPLE_RATE must be 1..768000 Hz"))
	}
	if a.FPS < 1 || a.FPS > min(math.MaxUint16, a.SampleRate) {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_FPS must be 1..65535 and at most the sample rate"))
	}
	if a.WaveformFPS < 1 || a.WaveformFPS > min(math.MaxUint16, a.SampleRate) {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_WAVEFORM_FPS must be 1..65535 and at most the sample rate"))
	}
	if a.FFTSize < 4 || a.FFTSize > 1<<20 || a.FFTSize&(a.FFTSize-1) != 0 {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_FFT_SIZE must be a power of two in 4..1048576"))
	}
	if a.FFTBands < 1 || a.FFTBands > 65535 {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_FFT_BANDS must be 1..65535"))
	}
	if a.MelBands < 1 || a.MelBands > 65535 {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_MEL_BANDS must be 1..65535"))
	}
	if a.ScopeSamples < 1 || a.ScopeSamples > 1<<20 {
		errs = append(errs, errors.New("config: BEE_AUDIO_VIS_SCOPE_SAMPLES must be 1..1048576"))
	}
	if !(0 < a.MinFreq && a.MinFreq < a.MaxFreq && a.MaxFreq <= float64(a.SampleRate)/2) {
		errs = append(errs, errors.New("config: require 0 < BEE_AUDIO_VIS_MIN_FREQ < BEE_AUDIO_VIS_MAX_FREQ <= sample rate / 2"))
	}
	if !(a.MinDB < a.MaxDB) || math.IsInf(a.MaxDB-a.MinDB, 0) {
		errs = append(errs, errors.New("config: require finite BEE_AUDIO_VIS_MIN_DB < BEE_AUDIO_VIS_MAX_DB"))
	}

	fps := max(1000, a.FPS, a.WaveformFPS)
	if duration > time.Duration(math.MaxUint32)*time.Second/time.Duration(fps) {
		errs = append(errs, errors.New("config: BEE_AUDIO_MAX_DURATION at the configured visualization FPS exceeds BVIS uint32 limits"))
	}
	return
}
