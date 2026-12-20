package visualization

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"os"
)

// File describes one published artifact. Local paths never enter the manifest.
type File struct {
	Path          string    `json:"path"`
	Local         string    `json:"-"`
	Size          int64     `json:"size"`
	Version       int       `json:"version"`
	Type          int       `json:"type,omitempty"`
	FPS           int       `json:"fps,omitempty"`
	Frames        uint32    `json:"frames,omitzero"`
	FrameSize     int       `json:"frame_size,omitempty"`
	Bands         int       `json:"bands,omitempty"`
	Scale         string    `json:"scale,omitempty"`
	Edges         []float64 `json:"edges_hz,omitempty"`
	Peaks         []float64 `json:"peaks_hz,omitempty"`
	Normalization string    `json:"normalization,omitempty"`
	Samples       int       `json:"samples,omitempty"`
	Channels      int       `json:"channels,omitempty"`
	TimeUnit      string    `json:"time_unit,omitempty"`

	fd     *os.File
	writer *bufio.Writer
	frame  []byte
}

// open reserves the header until the PCM sample count is known.
func (a *File) open() error {
	f, err := os.OpenFile(a.Local, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	a.fd = f
	a.writer = bufio.NewWriterSize(f, 32768)
	a.frame = make([]byte, a.FrameSize)
	_, err = a.writer.Write(make([]byte, 32))
	return err
}

// write emits exactly one fixed-size frame.
func (a *File) write() error {
	if a.Frames == math.MaxUint32 {
		return fmt.Errorf("frame count exceeds BVIS uint32")
	}
	_, err := a.writer.Write(a.frame)
	if err != nil {
		return err
	}
	a.Frames++
	return nil
}

// finish backfills the little-endian header after checking the payload length.
func (a *File) finish(rate int, duration int64) error {
	err := a.writer.Flush()
	if err != nil {
		return err
	}

	info, err := a.fd.Stat()
	if err != nil {
		return err
	}
	a.Size = 32 + int64(a.Frames)*int64(a.FrameSize)
	if info.Size() != a.Size {
		return fmt.Errorf("unexpected BVIS length %d, expected %d", info.Size(), a.Size)
	}

	var h [32]byte
	le := binary.LittleEndian
	copy(h[:], "BVIS")
	le.PutUint16(h[4:], uint16(a.Version))
	le.PutUint16(h[6:], uint16(a.Type))
	le.PutUint16(h[8:], uint16(a.FPS))
	le.PutUint16(h[10:], 2)
	le.PutUint32(h[12:], uint32(a.FrameSize))
	le.PutUint32(h[16:], a.Frames)
	le.PutUint32(h[20:], uint32(rate))
	le.PutUint32(h[24:], uint32(duration))
	le.PutUint32(h[28:], 0)
	_, err = a.fd.WriteAt(h[:], 0)
	if err != nil {
		return err
	}
	err = a.fd.Close()
	a.fd = nil
	return err
}
