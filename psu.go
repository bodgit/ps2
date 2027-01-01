package ps2

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// A save is exchanged using the EMS (.psu) format. This is the directory entry
// followed by the "." and ".." entries and then each file, which is another
// directory entry followed by the contents, padded to a multiple of 1 KiB.

const psuAlign = 1024

var (
	errInvalidHeader = errors.New("invalid header")
	errInvalidName   = errors.New("invalid name")
	errNotFile       = errors.New("not a regular file")
)

type saveFile struct {
	entry entry
	data  []byte
}

type save struct {
	dir, dot, dotDot entry
	files            []saveFile
}

// psuFileSize returns the size of a file with length bytes.
func psuFileSize(length int64) int64 {
	return entrySize + (length+psuAlign-1)/psuAlign*psuAlign
}

// psuEntry returns e without its location, which only makes sense on the
// original memory card.
func psuEntry(e entry) io.Reader {
	e.Cluster, e.DirEntry = 0, 0

	return bytes.NewReader(e.append(nil))
}

// psuPadding returns what has to follow a file with length bytes.
func psuPadding(length int64) io.Reader {
	return bytes.NewReader(make([]byte, -length&(psuAlign-1)))
}

func readEntry(r io.Reader) (entry, error) {
	var (
		b [entrySize]byte
		e entry
	)

	if _, err := io.ReadFull(r, b[:]); err != nil {
		return e, fmt.Errorf("unable to read header: %w", err)
	}

	return e, e.unmarshal(b[:])
}

func validName(name string) bool {
	return name != "" && name != dotName && name != dotDotName &&
		len(name) <= maxNameSize && !strings.Contains(name, "/")
}

func (s *save) unmarshalHeader(r io.Reader) error {
	for _, e := range []*entry{&s.dir, &s.dot, &s.dotDot} {
		var err error
		if *e, err = readEntry(r); err != nil {
			return err
		}

		if !e.isDir() {
			return errInvalidHeader
		}
	}

	if s.dir.Length < 2 || s.dot.name() != dotName || s.dotDot.name() != dotDotName {
		return errInvalidHeader
	}

	if !validName(s.dir.name()) {
		return errInvalidName
	}

	return nil
}

func (s *save) unmarshal(b []byte) error {
	r := bytes.NewReader(b)

	if err := s.unmarshalHeader(r); err != nil {
		return err
	}

	for range s.dir.Length - 2 {
		e, err := readEntry(r)
		if err != nil {
			return err
		}

		if !e.isFile() {
			return fmt.Errorf("%s: %w", e.name(), errNotFile)
		}

		if !validName(e.name()) {
			return errInvalidName
		}

		size := psuFileSize(int64(e.Length)) - entrySize
		if size > int64(r.Len()) {
			return errInvalidLength
		}

		data := make([]byte, size)
		_, _ = io.ReadFull(r, data)

		s.files = append(s.files, saveFile{e, data[:e.Length]})
	}

	if r.Len() > 0 {
		return errInvalidLength
	}

	return nil
}
