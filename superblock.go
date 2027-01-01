package ps2

import (
	"math/bits"

	"github.com/bodgit/ps2/internal/ecc"
)

const (
	magic   = "Sony PS2 Memory Card Format " // Note trailing space
	version = "1.2.0.0"

	cardTypePS2 = 2
	cardFlags   = 0x2b

	minPageSize    = 512
	maxClusterSize = 65536

	// Number of spare bytes per chunk, i.e. the ECC bytes plus padding.
	spareSize = 4
)

type superblock struct {
	Magic             [28]byte
	Version           [12]byte
	PageSize          uint16
	PagesPerCluster   uint16
	PagesPerBlock     uint16
	Unknown           uint16 // 0xff00
	Clusters          uint32
	AllocOffset       uint32
	AllocEnd          uint32 // Relative to AllocOffset
	ClusterRootDir    uint32 // 0
	BackupBlock       [2]uint32
	_                 [8]byte
	IndirectFAT       [32]uint32
	BadBlockTable     [32]uint32
	CardType          byte
	CardFlags         byte
	_                 [2]byte
	ClusterSize       uint32
	EntriesPerCluster uint32
	ClustersPerBlock  uint32
	CardForm          uint32 // 0xffffffff
	_                 [12]byte
	MaxAllocatable    uint32
	_                 [8]byte
	Unknown2          uint32 // 0xffffffff
}

func (s *superblock) isValid() bool {
	return string(s.Magic[:]) == magic &&
		s.PageSize >= minPageSize &&
		bits.OnesCount16(s.PageSize) == 1 &&
		s.PagesPerCluster > 0 &&
		s.clusterSize() <= maxClusterSize &&
		s.Clusters > 0 &&
		s.AllocOffset < s.Clusters &&
		s.ClusterRootDir == 0 &&
		s.CardType == cardTypePS2
}

// rawPageSize returns the page size including any ECC bytes.
func (s *superblock) rawPageSize(withECC bool) int {
	if withECC {
		return int(s.PageSize) + int(s.PageSize)/ecc.ChunkSize*spareSize
	}

	return int(s.PageSize)
}

// size returns the size of the memory card image.
func (s *superblock) size(withECC bool) int64 {
	return int64(s.Clusters) * int64(s.PagesPerCluster) * int64(s.rawPageSize(withECC))
}

func (s *superblock) clusterSize() int {
	return int(s.PageSize) * int(s.PagesPerCluster)
}

// fatEntries returns the number of clusters that can be allocated.
func (s *superblock) fatEntries() int {
	return int(min(s.AllocEnd, s.Clusters-s.AllocOffset))
}
