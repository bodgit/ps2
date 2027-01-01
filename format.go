package ps2

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"math/bits"
	"time"
)

// Geometry of the memory cards that are created.
const (
	pageSize         = 512
	pagesPerCluster  = 2
	pagesPerBlock    = 16
	clusterSize      = pageSize * pagesPerCluster
	clustersPerBlock = pagesPerBlock / pagesPerCluster
	entriesPerFAT    = clusterSize / 4
	entriesPerDir    = clusterSize / entrySize

	fatFree     = math.MaxInt32
	fatChainEnd = math.MaxUint32

	erased = 0xff

	// The superblock has the first erase block to itself.
	firstIndirectFAT = clustersPerBlock

	minCardSize = 8 << 20
	maxCardSize = 1 << 30
)

func divRoundUp(n, d int) int {
	return (n + d - 1) / d
}

// formatter builds a new memory card image. Only the contents of the saves are
// kept in memory as the FAT, which comes first, depends on all of them. The layout matches what the
// console itself uses.
type formatter struct {
	s    superblock
	ecc  bool
	fat  []uint32
	data []byte // Only the allocated clusters, nothing is ever deleted

	root         []entry
	rootClusters []uint32
}

func newSuperblock(size int64) superblock {
	clusters := int(size / clusterSize)
	blocks := clusters / clustersPerBlock

	fatClusters := divRoundUp(clusters, entriesPerFAT)
	indirectClusters := divRoundUp(fatClusters, entriesPerFAT)

	offset := firstIndirectFAT + indirectClusters + fatClusters

	// The last two erase blocks are used by the console when writing
	end := (blocks-2)*clustersPerBlock - offset

	//nolint:gosec
	s := superblock{
		PageSize:          pageSize,
		PagesPerCluster:   pagesPerCluster,
		PagesPerBlock:     pagesPerBlock,
		Unknown:           0xff00,
		Clusters:          uint32(clusters),
		AllocOffset:       uint32(offset),
		AllocEnd:          uint32(end),
		BackupBlock:       [2]uint32{uint32(blocks - 1), uint32(blocks - 2)},
		CardType:          cardTypePS2,
		CardFlags:         cardFlags,
		ClusterSize:       clusterSize,
		EntriesPerCluster: entriesPerFAT,
		ClustersPerBlock:  clustersPerBlock,
		CardForm:          math.MaxUint32,
		MaxAllocatable:    uint32(end/1000*1000 + 1),
		Unknown2:          math.MaxUint32,
	}

	copy(s.Magic[:], magic)
	copy(s.Version[:], version)

	for i := range indirectClusters {
		s.IndirectFAT[i] = uint32(firstIndirectFAT + i)
	}

	for i := range s.BadBlockTable {
		s.BadBlockTable[i] = math.MaxUint32
	}

	return s
}

func newFormatter(size int64, withECC bool, t time.Time) (*formatter, error) {
	if size < minCardSize || size > maxCardSize || bits.OnesCount64(uint64(size)) != 1 {
		return nil, errInvalidSize
	}

	f := &formatter{
		s:   newSuperblock(size),
		ecc: withECC,
	}

	f.fat = make([]uint32, divRoundUp(int(f.s.Clusters), entriesPerFAT)*entriesPerFAT)
	for i := range f.fat {
		if i < int(f.s.AllocEnd) {
			f.fat[i] = fatFree
		} else {
			f.fat[i] = fatChainEnd
		}
	}

	d := newDate(t)

	f.root = []entry{
		newEntry(dotName, dotMode, 0, d),
		newEntry(dotDotName, rootDotDotMode, 0, d),
	}
	f.rootClusters = []uint32{f.allocate(1)}

	return f, nil
}

// cluster returns everything from the start of the allocated cluster n.
func (f *formatter) cluster(n uint32) []byte {
	return f.data[int(n)*clusterSize:]
}

func (f *formatter) used() int {
	return len(f.data) / clusterSize
}

func (f *formatter) free() int {
	return int(f.s.MaxAllocatable) - f.used()
}

// allocate returns the first of n contiguous clusters, which are chained
// together. The caller must check there is enough free space.
func (f *formatter) allocate(n int) uint32 {
	first := f.used()

	for i := first; i < first+n-1; i++ {
		f.fat[i] = uint32(i+1) | fatAllocated //nolint:gosec
	}

	f.fat[first+n-1] = fatChainEnd
	f.data = append(f.data, erasedBytes(n*clusterSize)...)

	return uint32(first) //nolint:gosec
}

func erasedBytes(n int) []byte {
	return bytes.Repeat([]byte{erased}, n)
}

// writeData stores b and returns the first cluster.
func (f *formatter) writeData(b []byte) uint32 {
	if len(b) == 0 {
		return fatChainEnd
	}

	first := f.allocate(divRoundUp(len(b), clusterSize))
	copy(f.cluster(first), b)

	return first
}

func (f *formatter) exists(name string) bool {
	for i := range f.root {
		if f.root[i].name() == name {
			return true
		}
	}

	return false
}

// add writes s to the memory card, either completely or not at all.
func (f *formatter) add(s *save) error {
	if f.exists(s.dir.name()) {
		return errDuplicateName
	}

	// The root directory might also need to grow
	growRoot := len(f.root)%entriesPerDir == 0

	needed := divRoundUp(len(s.files)+2, entriesPerDir)
	if growRoot {
		needed++
	}

	for _, file := range s.files {
		needed += divRoundUp(len(file.data), clusterSize)
	}

	if needed > f.free() {
		return errNoFreeSpace
	}

	if growRoot {
		n := f.allocate(1)
		f.fat[f.rootClusters[len(f.rootClusters)-1]] = n | fatAllocated
		f.rootClusters = append(f.rootClusters, n)
	}

	dir, dot, dotDot := s.dir, s.dot, s.dotDot

	dir.Length = uint32(len(s.files) + 2) //nolint:gosec
	dir.Cluster = f.allocate(divRoundUp(len(s.files)+2, entriesPerDir))
	dir.DirEntry = 0

	// This points back to the entry in the parent directory
	dot.Length, dot.Cluster, dot.DirEntry = 0, 0, uint32(len(f.root)) //nolint:gosec
	dotDot.Length, dotDot.Cluster, dotDot.DirEntry = 0, 0, 0

	b := dotDot.append(dot.append(nil))

	for _, file := range s.files {
		e := file.entry
		e.Cluster, e.DirEntry = f.writeData(file.data), 0
		b = e.append(b)
	}

	// The clusters are contiguous
	copy(f.cluster(dir.Cluster), b)

	f.root = append(f.root, dir)

	return nil
}

func (f *formatter) writeRoot() {
	f.root[0].Length = uint32(len(f.root)) //nolint:gosec

	var b []byte
	for i := range f.root {
		b = f.root[i].append(b)
	}

	for _, n := range f.rootClusters {
		b = b[copy(f.cluster(n)[:clusterSize], b):]
	}
}

// header returns everything up to the first allocatable cluster.
func (f *formatter) header() []byte {
	b := erasedBytes(int(f.s.AllocOffset) * clusterSize)
	_, _ = binary.Encode(b, binary.LittleEndian, &f.s)

	fatClusters := len(f.fat) / entriesPerFAT
	first := int(f.s.AllocOffset) - fatClusters

	for i := range fatClusters {
		binary.LittleEndian.PutUint32(b[firstIndirectFAT*clusterSize+i*4:], uint32(first+i)) //nolint:gosec
	}

	for i, v := range f.fat {
		binary.LittleEndian.PutUint32(b[first*clusterSize+i*4:], v)
	}

	return b
}

// writePages writes b, which must be a multiple of the page size.
func (f *formatter) writePages(w io.Writer, b []byte) error {
	if !f.ecc {
		_, err := w.Write(b)

		return err //nolint:wrapcheck
	}

	raw := make([]byte, 0, f.s.rawPageSize(true))

	for ; len(b) > 0; b = b[pageSize:] {
		raw = append(raw[:0], b[:pageSize]...)

		if _, err := w.Write(appendSpare(raw, b[:pageSize])); err != nil {
			return err //nolint:wrapcheck
		}
	}

	return nil
}

// write writes out the complete memory card image.
func (f *formatter) write(w io.Writer) error {
	f.writeRoot()

	bw := bufio.NewWriter(w)

	for _, b := range [][]byte{f.header(), f.data} {
		if err := f.writePages(bw, b); err != nil {
			return err
		}
	}

	blank := erasedBytes(clusterSize)

	for range int(f.s.Clusters-f.s.AllocOffset) - f.used() {
		if err := f.writePages(bw, blank); err != nil {
			return err
		}
	}

	return bw.Flush() //nolint:wrapcheck
}
