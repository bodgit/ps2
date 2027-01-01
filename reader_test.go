package ps2_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bodgit/ps2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	allocOffset = 41 * 1024
	fatOffset   = 9 * 1024
)

func TestFS(t *testing.T) {
	t.Parallel()

	expected := map[string][]string{
		cards[0]: {"BESLES-50383000G000/icon.sys", "BWNETCNF/BWNETCNF"},
		cards[1]: {"BOOT/BOOT.ELF", "SYS-CONF/FREEMCB.CNF"},
	}

	for _, card := range cards {
		t.Run(card, func(t *testing.T) {
			t.Parallel()

			rc, err := ps2.OpenReader(card)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rc.Close() }()

			if err := fstest.TestFS(rc, expected[card]...); err != nil {
				t.Fatal(err)
			}

			// This has been deleted
			_, err = rc.Open("BWNETCNF/BWNETCNF.tmp")
			assert.ErrorIs(t, err, fs.ErrNotExist)
		})
	}
}

func TestReader(t *testing.T) {
	t.Parallel()

	rc, err := ps2.OpenReader(cards[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()

	assert.Equal(t, ps2.MemoryCard8MB, rc.CardSize)
	assert.False(t, rc.ECC)
	assert.Len(t, rc.File, 20)

	files := make(map[string]*ps2.File)

	for _, f := range rc.File {
		files[f.Name] = f

		assert.Len(t, readSave(t, f), int(f.Size), f.Name)
	}

	f := files["BEPSCD-20001sloginBE"]
	assert.Equal(t, "BE", f.CountryCode)
	assert.Equal(t, "PSCD-20001", f.ProductCode)
	assert.Equal(t, "sloginBE", f.Identifier)
	assert.Equal(t, time.Date(2005, 5, 22, 1, 1, 29, 0, time.UTC), f.Modified)

	// Not named after a game
	assert.Empty(t, files["BEDATA-SYSTEM"].ProductCode)
	assert.Empty(t, files["BWNETCNF"].ProductCode)
}

func TestNotReaderAt(t *testing.T) {
	t.Parallel()

	b := newCard(t, [][]byte{newSave(saveName, testFile{fileName, []byte("data")})})

	r, err := ps2.NewReader(io.MultiReader(bytes.NewReader(b)))
	if err != nil {
		t.Fatal(err)
	}

	assert.Len(t, r.File, 1)
}

type countingReaderAt struct {
	*bytes.Reader

	n int
}

func (r *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.n += len(p)

	return r.Reader.ReadAt(p, off) //nolint:wrapcheck
}

func TestReadOnDemand(t *testing.T) {
	t.Parallel()

	save := newSave(saveName, testFile{"large", make([]byte, 4<<20)})
	b := newCard(t, [][]byte{save}, ps2.CardSize(32<<20))

	cr := &countingReaderAt{Reader: bytes.NewReader(b)}

	r, err := ps2.NewReader(cr)
	if err != nil {
		t.Fatal(err)
	}

	f, err := r.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}

	// Little more than the FAT, and none of the contents
	assert.Less(t, cr.n, 256<<10)

	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}

	assert.Len(t, got, len(save))
}

func TestECC(t *testing.T) {
	t.Parallel()

	save := newSave(saveName, testFile{fileName, bytes.Repeat([]byte("data"), 1000)})
	b := newCard(t, [][]byte{save}, ps2.ECC(true))

	// Find the contents
	page := bytes.Index(b, []byte("datadata")) / 528 * 528

	tables := map[string]struct {
		offsets []int
		ok      bool
	}{
		"none":     {nil, true},
		"data":     {[]int{page + 300}, true},
		"ecc":      {[]int{page + 512 + 4}, true},
		"multiple": {[]int{page + 300, page + 301}, false},
	}

	for name, table := range tables {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			damaged := bytes.Clone(b)
			for _, offset := range table.offsets {
				damaged[offset] ^= 0x10
			}

			r, err := ps2.NewReader(bytes.NewReader(damaged))
			if err != nil {
				t.Fatal(err)
			}

			assert.True(t, r.ECC)

			f, err := r.File[0].Open()
			if err != nil {
				t.Fatal(err)
			}

			got, err := io.ReadAll(f)
			if !table.ok {
				assert.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, save, got)
		})
	}
}

func TestDamagedSave(t *testing.T) {
	t.Parallel()

	good := newSave("GOOD", testFile{fileName, make([]byte, 4096)})
	b := newCard(t, [][]byte{newSave("BAD", testFile{fileName, make([]byte, 4096)}), good})

	// The first save uses clusters 1 to 6, with the contents from 3 onwards
	link := fatOffset + 4*4
	assert.Equal(t, uint32(0x80000005), binary.LittleEndian.Uint32(b[link:]))

	for name, value := range map[string]uint32{
		truncatedName:  0xffffffff,
		"free":         0x7fffffff,
		"out of range": 0x80ffffff,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			damaged := bytes.Clone(b)
			binary.LittleEndian.PutUint32(damaged[link:], value)

			r, err := ps2.NewReader(bytes.NewReader(damaged))
			if err != nil {
				t.Fatal(err)
			}

			_, err = r.File[0].Open()
			require.Error(t, err)

			assert.Equal(t, good, readSave(t, r.File[1]))
		})
	}
}

func TestDamagedCard(t *testing.T) {
	t.Parallel()

	b := newCard(t, nil)

	for name, damage := range map[string]func([]byte){
		"magic":      func(b []byte) { b[0]++ },
		"indirect":   func(b []byte) { b[0x53] = 0xff },
		"fat":        func(b []byte) { b[8*1024+3] = 0xff },
		"root":       func(b []byte) { b[allocOffset+64] = 'x' },
		"root count": func(b []byte) { b[allocOffset+7] = 0xff },
		"cluster":    func(b []byte) { b[0x2a], b[0x2b] = 0, 0 },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			damaged := bytes.Clone(b)
			damage(damaged)

			_, err := ps2.NewReader(bytes.NewReader(damaged))
			assert.Error(t, err)
		})
	}
}

func TestWrongSize(t *testing.T) {
	t.Parallel()

	b := newCard(t, nil)

	for _, damaged := range [][]byte{nil, b[:len(b)-1], append(bytes.Clone(b), 0)} {
		_, err := ps2.NewReader(bytes.NewReader(damaged))
		assert.Error(t, err)
	}
}
