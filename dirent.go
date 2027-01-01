package ps2

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"time"
)

const (
	entrySize   = 512
	maxNameSize = 32
)

const (
	dfRead uint16 = 1 << iota
	dfWrite
	dfExecute
	dfProtected
	dfFile
	dfDirectory
	_
	_
	_
	_ // os.O_CREATE
	df0400
	dfPocketStation
	dfPSX
	dfHidden
	_
	dfExists
)

const (
	dotName    = "."
	dotDotName = ".."

	dotMode        = dfRead | dfWrite | dfExecute | dfDirectory | df0400 | dfExists
	rootDotDotMode = dfWrite | dfExecute | dfDirectory | df0400 | dfHidden | dfExists
)

// Memory cards always use Japan Standard Time, which has no daylight saving.
var jst = time.FixedZone("JST", 9*60*60) //nolint:gochecknoglobals

type date struct {
	_       byte
	Seconds byte
	Minutes byte
	Hours   byte
	Day     byte
	Month   byte
	Year    uint16
}

func newDate(t time.Time) date {
	t = t.In(jst)

	//nolint:gosec
	return date{
		Seconds: byte(t.Second()),
		Minutes: byte(t.Minute()),
		Hours:   byte(t.Hour()),
		Day:     byte(t.Day()),
		Month:   byte(t.Month()),
		Year:    uint16(t.Year()),
	}
}

func (d *date) time() time.Time {
	if *d == (date{}) {
		return time.Time{}
	}

	return time.Date(int(d.Year), time.Month(d.Month), int(d.Day),
		int(d.Hours), int(d.Minutes), int(d.Seconds), 0, jst).UTC()
}

type entry struct {
	Mode     uint16
	_        [2]byte
	Length   uint32 // Number of bytes in a file or entries in a directory
	Created  date
	Cluster  uint32
	DirEntry uint32
	Modified date
	Attr     uint32
	_        [28]byte
	Name     [entrySize - 64]byte
}

func newEntry(name string, mode uint16, length uint32, d date) entry {
	e := entry{
		Mode:     mode,
		Length:   length,
		Created:  d,
		Modified: d,
	}
	copy(e.Name[:], name)

	return e
}

func (e *entry) append(b []byte) []byte {
	b, _ = binary.Append(b, binary.LittleEndian, e)

	return b
}

func (e *entry) unmarshal(b []byte) error {
	_, err := binary.Decode(b, binary.LittleEndian, e)

	return err //nolint:wrapcheck
}

func (e *entry) name() string {
	name, _, _ := bytes.Cut(e.Name[:], []byte{0x00})

	return string(name)
}

func (e *entry) exists() bool {
	return e.Mode&dfExists != 0
}

func (e *entry) isDir() bool {
	return e.Mode&(dfFile|dfDirectory|dfExists) == dfDirectory|dfExists
}

func (e *entry) isFile() bool {
	return e.Mode&(dfFile|dfDirectory|dfExists) == dfFile|dfExists
}

func (e *entry) isDot() bool {
	return e.name() == dotName || e.name() == dotDotName
}

func (e *entry) fileMode() fs.FileMode {
	if e.isDir() {
		return fs.ModeDir | 0o555
	}

	return 0o444
}
