package ps2

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

const opOpen = "open"

var (
	errDuplicateEntries = errors.New("duplicate entries in memory card")
	errIsDirectory      = errors.New("is a directory")
)

// Most saves are named after the game disc, i.e. BESLES-50383000G000.
var productName = regexp.MustCompile(`^([A-Z]{2})([A-Z]{4}-[0-9]{5})(.*)$`)

type fileReader struct {
	io.Reader

	fi fs.FileInfo
}

func (fr *fileReader) Close() error               { return nil }
func (fr *fileReader) Stat() (fs.FileInfo, error) { return fr.fi, nil }

// A File is a single save within a memory card. Each save is a directory
// containing one or more files.
type File struct {
	FileHeader

	// These are empty if the save isn't named after a game disc, such as
	// the system configuration.
	CountryCode string
	ProductCode string
	Identifier  string

	r *Reader
	e entry
}

// Open returns an fs.File that provides access to the save as a single file in
// the EMS (.psu) format, suitable for passing to Writer.Create. Multiple files
// may be read concurrently. Use Reader.Open to access the individual files
// within the save.
func (f *File) Open() (fs.File, error) {
	r, err := f.r.openSave(&f.e)
	if err != nil {
		return nil, &fs.PathError{Op: opOpen, Path: f.Name, Err: err}
	}

	return &fileReader{r, headerFileInfo{&f.FileHeader}}, nil
}

// FileHeader describes a file within a memory card.
type FileHeader struct {
	Name     string
	Modified time.Time
	Size     int64
}

// FileInfo returns an fs.FileInfo for the FileHeader.
func (h *FileHeader) FileInfo() fs.FileInfo {
	return headerFileInfo{h}
}

// Mode returns the permission and mode bits for the FileHeader.
func (h *FileHeader) Mode() fs.FileMode {
	return 0o444
}

type headerFileInfo struct {
	fh *FileHeader
}

func (fi headerFileInfo) Name() string       { return path.Base(fi.fh.Name) }
func (fi headerFileInfo) Size() int64        { return fi.fh.Size }
func (fi headerFileInfo) IsDir() bool        { return false }
func (fi headerFileInfo) ModTime() time.Time { return fi.fh.Modified }
func (fi headerFileInfo) Mode() fs.FileMode  { return fi.fh.Mode() }
func (fi headerFileInfo) Sys() any           { return fi.fh }

// entryInfo describes a file or directory as it exists on the memory card.
type entryInfo struct {
	name string
	e    entry
}

func (fi *entryInfo) Name() string               { return fi.name }
func (fi *entryInfo) IsDir() bool                { return fi.e.isDir() }
func (fi *entryInfo) ModTime() time.Time         { return fi.e.Modified.time() }
func (fi *entryInfo) Mode() fs.FileMode          { return fi.e.fileMode() }
func (fi *entryInfo) Type() fs.FileMode          { return fi.e.fileMode().Type() }
func (fi *entryInfo) Sys() any                   { return nil }
func (fi *entryInfo) Info() (fs.FileInfo, error) { return fi, nil }

func (fi *entryInfo) Size() int64 {
	if fi.IsDir() {
		return 0
	}

	return int64(fi.e.Length)
}

// A Reader serves content from a memory card image.
type Reader struct {
	// File is every save on the memory card. Any regular files in the root
	// directory aren't included but are available using Open.
	File []*File

	// CardSize is the capacity in bytes, not including any ECC bytes.
	CardSize int64
	// ECC is whether the image includes ECC bytes.
	ECC bool

	mc   *memoryCard
	root []entry
}

// NewReader returns a new Reader reading from r. If r is also an io.ReaderAt,
// such as an *os.File, then it is read from the start on demand and must remain
// usable for as long as the Reader is. Otherwise, all of r is kept in memory.
func NewReader(r io.Reader) (*Reader, error) {
	mcr := new(Reader)
	if err := mcr.init(r); err != nil {
		return nil, err
	}

	return mcr, nil
}

type openDir struct {
	fi     *entryInfo
	files  []fs.DirEntry
	offset int
}

func (d *openDir) Close() error               { return nil }
func (d *openDir) Stat() (fs.FileInfo, error) { return d.fi, nil }

func (d *openDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.fi.name, Err: errIsDirectory}
}

func (d *openDir) ReadDir(count int) ([]fs.DirEntry, error) {
	n := len(d.files) - d.offset
	if count > 0 && n > count {
		n = count
	}

	if n == 0 && count > 0 {
		return nil, io.EOF
	}

	list := make([]fs.DirEntry, n)
	copy(list, d.files[d.offset:])
	d.offset += n

	return list, nil
}

// Open opens the named file in the memory card image, using the semantics of
// fs.FS.Open: paths are always slash separated, with no leading / or ../
// elements. This provides access to every individual file on the memory card.
func (r *Reader) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: opOpen, Path: name, Err: fs.ErrInvalid}
	}

	f, err := r.open(name)
	if err != nil {
		return nil, &fs.PathError{Op: opOpen, Path: name, Err: err}
	}

	return f, nil
}

func (r *Reader) init(nr io.Reader) error {
	r.mc = new(memoryCard)

	if err := r.mc.open(nr); err != nil {
		return err
	}

	r.CardSize, r.ECC = r.mc.s.size(false), r.mc.ecc

	var err error
	if r.root, err = r.mc.readRoot(); err != nil {
		return fmt.Errorf("unable to read root directory: %w", err)
	}

	for _, e := range r.root {
		if !e.isDir() || e.isDot() {
			continue
		}

		f := &File{r: r, e: e}
		f.Name = e.name()
		f.Modified = e.Modified.time()
		f.Size = r.saveSize(&e)

		if m := productName.FindStringSubmatch(f.Name); m != nil {
			f.CountryCode, f.ProductCode, f.Identifier = m[1], m[2], m[3]
		}

		r.File = append(r.File, f)
	}

	return nil
}

// saveSize returns the size of the save once converted. A damaged save has no
// size, the error is returned when it is opened instead so that the rest of
// the memory card is still usable.
func (r *Reader) saveSize(dir *entry) int64 {
	entries, err := r.mc.readDirectory(dir.Cluster, dir.Length)
	if err != nil {
		return 0
	}

	size := int64(3 * entrySize)

	for _, e := range entries[2:] {
		if e.exists() {
			size += psuFileSize(int64(e.Length))
		}
	}

	return size
}

// openSave returns the save in the EMS (.psu) format. Everything is located
// first but the contents are only read on demand.
func (r *Reader) openSave(dir *entry) (io.Reader, error) {
	entries, err := r.mc.readDirectory(dir.Cluster, dir.Length)
	if err != nil {
		return nil, err
	}

	var (
		files []io.Reader
		count uint32
	)

	for _, e := range entries[2:] {
		if !e.exists() {
			continue
		}

		// The format has no way of storing a directory
		if !e.isFile() {
			return nil, fmt.Errorf("%s: %w", e.name(), errNotFile)
		}

		length := int64(e.Length)

		sr, err := r.mc.openFile(e.Cluster, length)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.name(), err)
		}

		files = append(files, psuEntry(e), sr, psuPadding(length))
		count++
	}

	header := *dir
	header.Length = count + 2

	return io.MultiReader(append([]io.Reader{
		psuEntry(header), psuEntry(entries[0]), psuEntry(entries[1]),
	}, files...)...), nil
}

func (r *Reader) open(name string) (fs.File, error) {
	fi, entries := &entryInfo{dotName, r.root[0]}, r.root

	if name != dotName {
		for elem := range strings.SplitSeq(name, "/") {
			if !fi.IsDir() {
				return nil, fs.ErrNotExist
			}

			var err error
			if fi, err = lookup(entries, elem); err != nil {
				return nil, err
			}

			if !fi.IsDir() {
				continue
			}

			if entries, err = r.mc.readDirectory(fi.e.Cluster, fi.e.Length); err != nil {
				return nil, err
			}
		}
	}

	if fi.IsDir() {
		files, err := list(entries)
		if err != nil {
			return nil, err
		}

		return &openDir{fi: fi, files: files}, nil
	}

	sr, err := r.mc.openFile(fi.e.Cluster, int64(fi.e.Length))
	if err != nil {
		return nil, err
	}

	return &fileReader{sr, fi}, nil
}

func lookup(entries []entry, name string) (*entryInfo, error) {
	for _, e := range entries {
		if e.exists() && !e.isDot() && e.name() == name {
			return &entryInfo{name, e}, nil
		}
	}

	return nil, fs.ErrNotExist
}

// list returns everything that can be opened, which excludes any names that
// can't be used in a path.
func list(entries []entry) ([]fs.DirEntry, error) {
	files := make([]fs.DirEntry, 0, len(entries))
	seen := make(map[string]struct{})

	for _, e := range entries {
		name := e.name()

		if !e.exists() || e.isDot() || !fs.ValidPath(name) || strings.Contains(name, "/") {
			continue
		}

		if _, ok := seen[name]; ok {
			return nil, fmt.Errorf("%s: %w", name, errDuplicateEntries)
		}

		seen[name] = struct{}{}

		files = append(files, &entryInfo{name, e})
	}

	return files, nil
}

// A ReadCloser is a Reader that must be closed when no longer needed.
type ReadCloser struct {
	Reader

	f *os.File
}

// Close closes the memory card image, rendering it unusable for I/O.
func (rc *ReadCloser) Close() error {
	if err := rc.f.Close(); err != nil {
		return fmt.Errorf("unable to close: %w", err)
	}

	return nil
}

// OpenReader will open the memory card image specified by name and return a
// ReadCloser.
func OpenReader(name string) (*ReadCloser, error) {
	f, err := os.Open(name) //nolint:gosec // the caller chooses the file
	if err != nil {
		return nil, fmt.Errorf("unable to open: %w", err)
	}

	r := new(ReadCloser)
	if err := r.init(f); err != nil {
		_ = f.Close()

		return nil, err
	}

	r.f = f

	return r, nil
}
