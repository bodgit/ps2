package ps2

import (
	"errors"
	"math/bits"

	"github.com/bodgit/ps2/internal/ecc"
)

var (
	errWrongSizes         = errors.New("wrong sizes to repair")
	errUnrecoverableError = errors.New("unrecoverable ECC error")
)

// repairChunk compares the actual ECC computed from chunk with the expected
// ECC read from the memory card and corrects any single bit error in place.
func repairChunk(chunk, actual, expected []byte) error {
	if len(chunk) != ecc.ChunkSize || len(actual) != ecc.Size || len(expected) != ecc.Size {
		return errWrongSizes
	}

	// The remaining bits are unused; erased pages have them set
	cpDiff := (actual[0] ^ expected[0]) & 0x77
	lp0Diff := (actual[1] ^ expected[1]) & 0x7f
	lp1Diff := (actual[2] ^ expected[2]) & 0x7f

	if cpDiff|lp0Diff|lp1Diff == 0 {
		return nil
	}

	lpComp := lp0Diff ^ lp1Diff
	cpComp := cpDiff>>4 ^ cpDiff&0x07

	if lpComp == 0x7f && cpComp == 0x07 {
		chunk[lp1Diff] ^= 1 << (cpDiff >> 4)

		return nil
	}

	// A single bit error in the ECC itself, the data is fine
	if bits.OnesCount8(lpComp)+bits.OnesCount8(cpComp) == 1 {
		return nil
	}

	return errUnrecoverableError
}

// repairPage corrects any errors in page using the ECC bytes in spare.
func repairPage(page, spare []byte) error {
	h := ecc.New()

	for len(page) > 0 {
		h.Reset()
		_, _ = h.Write(page[:ecc.ChunkSize])

		if err := repairChunk(page[:ecc.ChunkSize], h.Sum(nil), spare[:ecc.Size]); err != nil {
			return err
		}

		page, spare = page[ecc.ChunkSize:], spare[ecc.Size:]
	}

	return nil
}

// appendSpare appends the ECC bytes for page to b, including the padding.
func appendSpare(b, page []byte) []byte {
	h := ecc.New()

	size := len(b) + len(page)/ecc.ChunkSize*spareSize

	for len(page) > 0 {
		h.Reset()
		_, _ = h.Write(page[:ecc.ChunkSize])
		b = h.Sum(b)
		page = page[ecc.ChunkSize:]
	}

	return append(b, make([]byte, size-len(b))...)
}
