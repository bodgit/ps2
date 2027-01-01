/*
Package ps2 implements support for reading and writing Sony PlayStation 2
memory card images.
*/
package ps2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Based on http://www.csclub.uwaterloo.ca:11068/mymc/ps2mcfs.html

// Every allocated cluster has the top bit set in the FAT, with the remaining
// bits being the next cluster in the chain.
const fatAllocated = 1 << 31

var (
	errInvalidSuperblock = errors.New("invalid superblock")
	errInvalidSize       = errors.New("invalid memory card size")
	errCorruptedFAT      = errors.New("corrupted FAT")
	errCorruptedFATChain = errors.New("corrupted FAT chain")
	errCorruptedDir      = errors.New("corrupted directory")
)

type memoryCard struct {
	s   superblock
	ecc bool
	r   io.ReaderAt
	// The FAT is the only part kept in memory, which is a tiny fraction of
	// the size of the memory card.
	fat []uint32
}

// readPage returns page n with any errors corrected.
func (mc *memoryCard) readPage(n int) ([]byte, error) {
	page := make([]byte, mc.s.rawPageSize(mc.ecc))

	if err := readFullAt(mc.r, page, int64(n)*int64(len(page))); err != nil {
		return nil, fmt.Errorf("unable to read page %d: %w", n, err)
	}

	if !mc.ecc {
		return page, nil
	}

	page, spare := page[:mc.s.PageSize], page[mc.s.PageSize:]

	if err := repairPage(page, spare); err != nil {
		return nil, fmt.Errorf("page %d: %w", n, err)
	}

	return page, nil
}

// readFullAt reads exactly len(b) bytes. An io.ReaderAt may return io.EOF even
// if the read was successful.
func readFullAt(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}

	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err //nolint:wrapcheck
}

func (mc *memoryCard) readCluster(n int) ([]byte, error) {
	b := make([]byte, 0, mc.s.clusterSize())

	for i := range int(mc.s.PagesPerCluster) {
		page, err := mc.readPage(n*int(mc.s.PagesPerCluster) + i)
		if err != nil {
			return nil, err
		}

		b = append(b, page...)
	}

	return b, nil
}

// A chain provides access to the contents of a file, reading each cluster only
// when it is needed. The last one is kept as most reads are sequential and can
// be much smaller than a cluster, so it must not be used concurrently.
type chain struct {
	mc       *memoryCard
	clusters []uint32

	last int64
	b    []byte
}

func (c *chain) ReadAt(p []byte, off int64) (int, error) {
	size := int64(c.mc.s.clusterSize())
	n := 0

	for n < len(p) {
		i := off / size
		if i >= int64(len(c.clusters)) {
			return n, io.EOF
		}

		if c.b == nil || c.last != i {
			b, err := c.mc.readCluster(int(c.mc.s.AllocOffset + c.clusters[i]))
			if err != nil {
				return n, err
			}

			c.last, c.b = i, b
		}

		m := copy(p[n:], c.b[off%size:])
		n += m
		off += int64(m)
	}

	return n, nil
}

// openFile follows the FAT chain from cluster and returns a reader for the
// length bytes of contents. Each reader is independent of any others.
func (mc *memoryCard) openFile(cluster uint32, length int64) (*io.SectionReader, error) {
	size := int64(mc.s.clusterSize())

	count := (length + size - 1) / size
	if count > int64(len(mc.fat)) {
		return nil, errCorruptedFATChain
	}

	c := &chain{mc: mc, clusters: make([]uint32, 0, count)}

	next := cluster | fatAllocated

	for range count {
		// Also catches the end of the chain
		n := next &^ fatAllocated
		if next&fatAllocated == 0 || int64(n) >= int64(len(mc.fat)) {
			return nil, errCorruptedFATChain
		}

		c.clusters = append(c.clusters, n)
		next = mc.fat[n]
	}

	return io.NewSectionReader(c, 0, length), nil
}

func (mc *memoryCard) readFile(cluster uint32, length int64) ([]byte, error) {
	r, err := mc.openFile(cluster, length)
	if err != nil {
		return nil, err
	}

	b := make([]byte, length)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, fmt.Errorf("unable to read file: %w", err)
	}

	return b, nil
}

// readRoot returns every entry in the root directory.
func (mc *memoryCard) readRoot() ([]entry, error) {
	b, err := mc.readFile(mc.s.ClusterRootDir, entrySize)
	if err != nil {
		return nil, err
	}

	// The number of entries is only recorded in the first one
	var dot entry
	if err := dot.unmarshal(b); err != nil {
		return nil, err
	}

	if !dot.isDir() || dot.name() != dotName {
		return nil, errCorruptedDir
	}

	return mc.readDirectory(mc.s.ClusterRootDir, dot.Length)
}

// readDirectory returns every entry, including any that have been deleted.
func (mc *memoryCard) readDirectory(cluster, length uint32) ([]entry, error) {
	b, err := mc.readFile(cluster, int64(length)*entrySize)
	if err != nil {
		return nil, err
	}

	entries := make([]entry, length)
	for i := range entries {
		if err := entries[i].unmarshal(b[i*entrySize:]); err != nil {
			return nil, err
		}
	}

	if len(entries) < 2 || entries[0].name() != dotName || entries[1].name() != dotDotName {
		return nil, errCorruptedDir
	}

	return entries, nil
}

func (mc *memoryCard) readFATCluster(n uint32) ([]uint32, error) {
	if n >= mc.s.Clusters {
		return nil, errCorruptedFAT
	}

	b, err := mc.readCluster(int(n))
	if err != nil {
		return nil, err
	}

	fat := make([]uint32, len(b)/4)
	if _, err := binary.Decode(b, binary.LittleEndian, fat); err != nil {
		return nil, fmt.Errorf("unable to read FAT: %w", err)
	}

	return fat, nil
}

func (mc *memoryCard) readFAT() error {
	entries := mc.s.fatEntries()

	mc.fat = nil

	for _, i := range mc.s.IndirectFAT {
		if len(mc.fat) >= entries {
			break
		}

		indirect, err := mc.readFATCluster(i)
		if err != nil {
			return err
		}

		for _, j := range indirect {
			if len(mc.fat) >= entries {
				break
			}

			fat, err := mc.readFATCluster(j)
			if err != nil {
				return err
			}

			mc.fat = append(mc.fat, fat...)
		}
	}

	if len(mc.fat) < entries {
		return errCorruptedFAT
	}

	mc.fat = mc.fat[:entries]

	return nil
}

// hasSize returns if the image is exactly size bytes.
func hasSize(r io.ReaderAt, size int64) bool {
	b := make([]byte, 1)

	return readFullAt(r, b, size-1) == nil && readFullAt(r, b, size) != nil
}

func (mc *memoryCard) open(r io.Reader) error {
	var ok bool

	if mc.r, ok = r.(io.ReaderAt); !ok {
		// There's no alternative to buffering everything
		b, err := io.ReadAll(r)
		if err != nil {
			return fmt.Errorf("unable to read memory card: %w", err)
		}

		mc.r = bytes.NewReader(b)
	}

	sr := io.NewSectionReader(mc.r, 0, int64(binary.Size(mc.s)))

	if err := binary.Read(sr, binary.LittleEndian, &mc.s); err != nil {
		return fmt.Errorf("unable to read superblock: %w", err)
	}

	if !mc.s.isValid() {
		return errInvalidSuperblock
	}

	switch {
	case hasSize(mc.r, mc.s.size(false)):
		mc.ecc = false
	case hasSize(mc.r, mc.s.size(true)):
		mc.ecc = true
	default:
		return errInvalidSize
	}

	return mc.readFAT()
}

// DetectMemoryCard works out if the io.ReaderAt r pointing to the data of size
// bytes looks sufficiently like a PlayStation 2 memory card image.
func DetectMemoryCard(r io.ReaderAt, size int64) (bool, error) {
	s := new(superblock)

	if size < int64(binary.Size(s)) {
		return false, nil
	}

	sr := io.NewSectionReader(r, 0, int64(binary.Size(s)))

	if err := binary.Read(sr, binary.LittleEndian, s); err != nil {
		return false, fmt.Errorf("unable to read superblock: %w", err)
	}

	// Size with or without ECC bytes
	return s.isValid() && (size == s.size(true) || size == s.size(false)), nil
}
