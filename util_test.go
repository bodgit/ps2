package ps2_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/bodgit/ps2"
)

const (
	entrySize = 512

	fileName      = "file"
	saveName      = "TEST"
	truncatedName = "truncated"
)

//nolint:gochecknoglobals
var (
	formatTime = time.Date(2024, 3, 27, 23, 30, 15, 0, time.UTC)

	cards = []string{
		filepath.Join("testdata", "mc0.bin"),
		filepath.Join("testdata", "mc1.bin"), // Larger erase block
	}
)

type testFile struct {
	name string
	data []byte
}

func header(name string, mode uint16, length int) []byte {
	b := make([]byte, entrySize)
	binary.LittleEndian.PutUint16(b, mode)
	binary.LittleEndian.PutUint32(b[4:], uint32(length)) //nolint:gosec
	// 2005-05-22 10:01:29 in Japan
	copy(b[24:], []byte{0, 29, 1, 10, 22, 5, 0xd5, 0x07})
	copy(b[64:], name)

	return b
}

// newSave builds a save in the .psu format.
func newSave(name string, files ...testFile) []byte {
	b := header(name, 0x8427, len(files)+2)
	b = append(b, header(".", 0x8427, 0)...)
	b = append(b, header("..", 0x8427, 0)...)

	for _, f := range files {
		b = append(b, header(f.name, 0x8497, len(f.data))...)
		b = append(b, f.data...)
		b = append(b, make([]byte, -len(f.data)&1023)...)
	}

	return b
}

//nolint:wrapcheck
func add(w *ps2.Writer, save []byte) error {
	fw, err := w.Create()
	if err != nil {
		return err
	}

	if _, err := fw.Write(save); err != nil {
		return err
	}

	return fw.Close()
}

func newCard(t *testing.T, saves [][]byte, options ...func(*ps2.Writer) error) []byte {
	t.Helper()

	buf := new(bytes.Buffer)

	w, err := ps2.NewWriter(buf, append([]func(*ps2.Writer) error{ps2.FormatTime(formatTime)}, options...)...)
	if err != nil {
		t.Fatal(err)
	}

	for _, save := range saves {
		if err := add(w, save); err != nil {
			t.Fatal(err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func readSave(t *testing.T, f *ps2.File) []byte {
	t.Helper()

	fr, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fr.Close() }()

	b, err := io.ReadAll(fr)
	if err != nil {
		t.Fatal(err)
	}

	return b
}
