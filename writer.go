package ps2

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

var (
	errDuplicateName = errors.New("duplicate name")
	errInvalidLength = errors.New("invalid length")
	errNoFreeSpace   = errors.New("no free space")
)

type fileWriter struct {
	buf *bytes.Buffer
	w   *Writer
}

func (w *fileWriter) Write(p []byte) (int, error) {
	// A save can't be larger than the memory card. Empty files take up no
	// space besides their directory entry so this is always big enough
	if int64(len(p)+w.buf.Len()) > w.w.cardSize {
		return 0, errInvalidLength
	}

	return w.buf.Write(p) //nolint:wrapcheck
}

func (w *fileWriter) Close() error {
	w.w.mu.Lock()
	defer w.w.mu.Unlock()

	return w.close()
}

// close adds the save to the memory card. The caller must hold the lock.
func (w *fileWriter) close() error {
	delete(w.w.fw, w)

	s := new(save)
	if err := s.unmarshal(w.buf.Bytes()); err != nil {
		return err
	}

	return w.w.f.add(s)
}

// A Writer is used for creating a new memory card image with files written to
// it.
type Writer struct {
	mu         sync.Mutex
	w          io.Writer
	f          *formatter
	fw         map[*fileWriter]struct{}
	cardSize   int64
	ecc        bool
	formatTime time.Time
}

// NewWriter returns a Writer targeting a new blank memory card which defaults
// to 8 MiB capacity without any ECC bytes, which is what the 8BitMods MemCard
// PRO2 uses. The contents of each save are kept in memory until Close.
func NewWriter(w io.Writer, options ...func(*Writer) error) (*Writer, error) {
	nw := &Writer{
		w:          w,
		fw:         make(map[*fileWriter]struct{}),
		cardSize:   MemoryCard8MB,
		formatTime: time.Now(),
	}

	for _, option := range options {
		if err := option(nw); err != nil {
			return nil, err
		}
	}

	var err error
	if nw.f, err = newFormatter(nw.cardSize, nw.ecc, nw.formatTime); err != nil {
		return nil, err
	}

	return nw, nil
}

// Create returns an io.WriteCloser for writing a new save on the memory card.
// The save should be in the EMS (.psu) format, which is also what is returned
// by File.Open.
func (w *Writer) Create() (io.WriteCloser, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.f.free() == 0 {
		return nil, errNoFreeSpace
	}

	fw := &fileWriter{new(bytes.Buffer), w}
	w.fw[fw] = struct{}{}

	return fw, nil
}

// Close writes out the memory card to the underlying io.Writer. Any in-flight
// open memory card files are closed first.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	for fw := range w.fw {
		if err := fw.close(); err != nil {
			return err
		}
	}

	if err := w.f.write(w.w); err != nil {
		return fmt.Errorf("unable to write memory card: %w", err)
	}

	return nil
}

// MemoryCard8MB is the capacity of an official memory card.
const MemoryCard8MB int64 = 8 << 20

// CardSize sets the memory card capacity in bytes, not including any ECC
// bytes. It must be a power of two and at least MemoryCard8MB.
func CardSize(cardSize int64) func(*Writer) error {
	return func(w *Writer) error {
		w.cardSize = cardSize

		return nil
	}
}

// ECC sets whether the image includes the ECC bytes after each page. Emulators
// such as PCSX2 require them.
func ECC(ecc bool) func(*Writer) error {
	return func(w *Writer) error {
		w.ecc = ecc

		return nil
	}
}

// FormatTime overrides the formatting time, which defaults to the current
// time.
func FormatTime(formatTime time.Time) func(*Writer) error {
	return func(w *Writer) error {
		w.formatTime = formatTime

		return nil
	}
}
