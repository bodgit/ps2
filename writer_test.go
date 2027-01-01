package ps2_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/bodgit/ps2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewWriter(t *testing.T) {
	t.Parallel()

	b, err := os.ReadFile(cards[0])
	if err != nil {
		t.Fatal(err)
	}

	blank := newCard(t, nil)

	assert.Len(t, blank, len(b))
	// A card formatted by the console has an identical superblock and
	// indirect FAT
	assert.Equal(t, b[:9*1024], blank[:9*1024])
}

func TestCopy(t *testing.T) {
	t.Parallel()

	for _, card := range cards {
		for _, ecc := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s ECC=%t", card, ecc), func(t *testing.T) {
				t.Parallel()

				rc, err := ps2.OpenReader(card)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = rc.Close() }()

				saves := make([][]byte, 0, len(rc.File))
				for _, f := range rc.File {
					saves = append(saves, readSave(t, f))
				}

				b := newCard(t, saves, ps2.CardSize(rc.CardSize), ps2.ECC(ecc))

				r, err := ps2.NewReader(bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}

				if !assert.Len(t, r.File, len(rc.File)) {
					return
				}

				for i, f := range r.File {
					assert.Equal(t, rc.File[i].FileHeader, f.FileHeader)
					assert.True(t, bytes.Equal(saves[i], readSave(t, f)), f.Name)
				}
			})
		}
	}
}

func TestCardSize(t *testing.T) {
	t.Parallel()

	save := newSave(saveName, testFile{fileName, nil}, testFile{"large", bytes.Repeat([]byte("x"), 9<<20)})

	for _, size := range []int64{16 << 20, 128 << 20} {
		b := newCard(t, [][]byte{save}, ps2.CardSize(size))
		assert.Len(t, b, int(size))

		r, err := ps2.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}

		assert.Equal(t, size, r.CardSize)
		assert.True(t, bytes.Equal(save, readSave(t, r.File[0])))
	}

	for _, size := range []int64{0, -1, 4 << 20, 12 << 20, 1 << 40} {
		_, err := ps2.NewWriter(io.Discard, ps2.CardSize(size))
		assert.Error(t, err)
	}
}

func TestNoFreeSpace(t *testing.T) {
	t.Parallel()

	buf := new(bytes.Buffer)

	w, err := ps2.NewWriter(buf)
	if err != nil {
		t.Fatal(err)
	}

	require.NoError(t, add(w, newSave("FIRST", testFile{fileName, make([]byte, 5<<20)})))
	require.Error(t, add(w, newSave("SECOND", testFile{fileName, make([]byte, 5<<20)})))
	// The failure shouldn't have used any space
	assert.NoError(t, add(w, newSave("THIRD", testFile{fileName, make([]byte, 2<<20)})))
	assert.NoError(t, w.Close())

	r, err := ps2.NewReader(buf)
	if err != nil {
		t.Fatal(err)
	}

	assert.Len(t, r.File, 2)
}

func TestInvalidSave(t *testing.T) {
	t.Parallel()

	w, err := ps2.NewWriter(io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	save := newSave(saveName, testFile{fileName, []byte("data")})
	require.NoError(t, add(w, save))

	directory := newSave("DIR", testFile{fileName, nil})
	directory[3*entrySize] = 0x27

	for name, b := range map[string][]byte{
		"empty":       nil,
		"duplicate":   save,
		truncatedName: newSave("SHORT", testFile{fileName, []byte("data")})[:4*entrySize+4],
		"trailing":    append(newSave("LONG"), 0),
		"name":        newSave("A/B"),
		"directory":   directory,
		"zeroes":      make([]byte, 4096),
	} {
		assert.Error(t, add(w, b), name)
	}
}

func TestWriterCloseOpenFile(t *testing.T) {
	t.Parallel()

	buf := new(bytes.Buffer)

	w, err := ps2.NewWriter(buf)
	if err != nil {
		t.Fatal(err)
	}

	fw, err := w.Create()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fw.Write(newSave(saveName)); err != nil {
		t.Fatal(err)
	}

	// The file is still open
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := ps2.NewReader(buf)
	if err != nil {
		t.Fatal(err)
	}

	assert.Len(t, r.File, 1)
}

func ExampleWriter() {
	buf := new(bytes.Buffer)

	w, err := ps2.NewWriter(buf)
	if err != nil {
		panic(err)
	}

	if err := w.Close(); err != nil {
		panic(err)
	}

	fmt.Println(buf.Len())
	// Output: 8388608
}
