package ecc_test

import (
	"bytes"
	"testing"

	"github.com/bodgit/ps2/internal/ecc"
	"github.com/stretchr/testify/assert"
)

func TestECC(t *testing.T) {
	t.Parallel()

	sequence := make([]byte, ecc.ChunkSize)
	for i := range sequence {
		sequence[i] = byte(i)
	}

	position := make([]byte, ecc.ChunkSize)
	position[5] = 0x01

	// The expected values come from mymcplusplus
	tables := map[string]struct {
		data []byte
		want []byte
	}{
		"erased":   {bytes.Repeat([]byte{0xff}, ecc.ChunkSize), []byte{0x77, 0x7f, 0x7f}},
		"sequence": {sequence, []byte{0x77, 0x7f, 0x7f}},
		"position": {position, []byte{0x70, 0x05, 0x7a}},
		"text":     {[]byte("Sony PS2 Memory Card Format "), []byte{0x66, 0x76, 0x76}},
	}

	for name, table := range tables {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := ecc.New()

			// The result shouldn't depend on how the writes are split
			for _, b := range table.data {
				_, _ = h.Write([]byte{b})
			}

			assert.Equal(t, table.want, h.Sum(nil))

			h.Reset()

			_, _ = h.Write(table.data)

			assert.Equal(t, table.want, h.Sum(nil))
		})
	}
}
