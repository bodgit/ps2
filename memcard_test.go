package ps2_test

import (
	"bytes"
	"testing"

	"github.com/bodgit/ps2"
	"github.com/stretchr/testify/assert"
)

func TestDetectMemoryCard(t *testing.T) {
	t.Parallel()

	blank := newCard(t, nil)
	withECC := newCard(t, nil, ps2.ECC(true))

	tables := map[string]struct {
		data []byte
		want bool
	}{
		"without ECC": {blank, true},
		"with ECC":    {withECC, true},
		truncatedName: {blank[:len(blank)-1], false},
		"short":       {blank[:16], false},
		"zeroes":      {make([]byte, len(blank)), false},
	}

	for name, table := range tables {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ok, err := ps2.DetectMemoryCard(bytes.NewReader(table.data), int64(len(table.data)))
			if err != nil {
				t.Fatal(err)
			}

			assert.Equal(t, table.want, ok)
		})
	}
}
