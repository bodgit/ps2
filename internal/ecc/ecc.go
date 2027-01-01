// Package ecc implements the ECC algorithm used by PlayStation 2 memory cards.
package ecc

import "hash"

const (
	// BlockSize is the preferred block size.
	BlockSize = 1
	// Size is the number of ECC bytes returned.
	Size = 3
	// ChunkSize is the number of bytes covered by each ECC.
	ChunkSize = 128
)

//nolint:gochecknoglobals
var parityTable, columnParityMasks = makeTables()

func parity(b byte) byte {
	b ^= b >> 1
	b ^= b >> 2
	b ^= b >> 4

	return b & 1
}

func makeTables() ([256]byte, [256]byte) {
	var pt, cpm [256]byte

	for i := range pt {
		pt[i] = parity(byte(i))
	}

	for i := range cpm {
		for j, v := range []byte{0x55, 0x33, 0x0f, 0x00, 0xaa, 0xcc, 0xf0} {
			cpm[i] |= pt[i&int(v)] << j
		}
	}

	return pt, cpm
}

type ecc struct {
	cp, lp0, lp1 byte
	n            byte // Position within the chunk
}

func (e *ecc) BlockSize() int { return BlockSize }

func (e *ecc) Reset() {
	e.cp = 0x77
	e.lp0 = 0x7f
	e.lp1 = 0x7f
	e.n = 0
}

func (e *ecc) Size() int { return Size }

func (e *ecc) Sum(data []byte) []byte {
	return append(data, e.cp, e.lp0, e.lp1)
}

func (e *ecc) Write(p []byte) (int, error) {
	for _, b := range p {
		e.cp ^= columnParityMasks[b]

		// Line parity covers the position of the byte, not its value
		if parityTable[b] == 1 {
			e.lp0 ^= ^e.n & (ChunkSize - 1)
			e.lp1 ^= e.n
		}

		e.n = (e.n + 1) % ChunkSize
	}

	return len(p), nil
}

// New returns a hash.Hash implementation that computes the ECC from every
// byte written to it. No more than ChunkSize bytes should be written before
// it is reset.
func New() hash.Hash {
	e := new(ecc)
	e.Reset()

	return e
}
