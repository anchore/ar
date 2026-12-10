package ar

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
)

// sources returns the archive as a seekable and a non-seekable reader, since
// the Reader skips members differently for each.
func sources(data []byte) map[string]func() io.Reader {
	return map[string]func() io.Reader{
		"seekable":     func() io.Reader { return bytes.NewReader(data) },
		"non-seekable": func() io.Reader { return onlyReader{bytes.NewReader(data)} },
	}
}

func TestReadTruncatedMember(t *testing.T) {
	// declares 10 bytes, holds 4
	data := archive(memberHeader("data.txt", "0", "0", "0", "644", "10") + "data")

	for name, src := range sources(data) {
		t.Run(name, func(t *testing.T) {
			rd := mustNewReader(t, src())
			if _, err := rd.Next(); err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, rd)
			if n != 4 {
				t.Errorf("should read the 4 bytes present, read %d", n)
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("expected io.ErrUnexpectedEOF, got %v", err)
			}
		})
	}
}

func TestSkipTruncatedMember(t *testing.T) {
	data := archive(memberHeader("data.txt", "0", "0", "0", "644", "10") + "data")

	for name, src := range sources(data) {
		t.Run(name, func(t *testing.T) {
			rd := mustNewReader(t, src())
			if _, err := rd.Next(); err != nil {
				t.Fatal(err)
			}
			// skip the member without reading it
			if _, err := rd.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("expected io.ErrUnexpectedEOF, got %v", err)
			}
		})
	}
}

func TestMissingFinalPaddingIsTolerated(t *testing.T) {
	// a 3-byte member should be followed by one padding byte; at the end of the
	// archive, a missing one is not an error
	data := archive(memberHeader("data.txt", "0", "0", "0", "644", "3") + "abc")

	for name, src := range sources(data) {
		for _, read := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, read=%v", name, read), func(t *testing.T) {
				rd := mustNewReader(t, src())
				if _, err := rd.Next(); err != nil {
					t.Fatal(err)
				}
				if read {
					if b, err := io.ReadAll(rd); err != nil || string(b) != "abc" {
						t.Fatalf("read %q, %v; expected \"abc\", nil", b, err)
					}
				}
				if _, err := rd.Next(); !errors.Is(err, io.EOF) {
					t.Errorf("expected io.EOF, got %v", err)
				}
			})
		}
	}
}

func TestSkipMembers(t *testing.T) {
	// odd and even sizes, skipped without reading, then the last one read
	data := archive(
		memberHeader("one", "0", "0", "0", "644", "3")+"abc\n",
		memberHeader("two", "0", "0", "0", "644", "4")+"defg",
		memberHeader("three", "0", "0", "0", "644", "5")+"hijkl\n",
	)

	for name, src := range sources(data) {
		t.Run(name, func(t *testing.T) {
			rd := mustNewReader(t, src())
			var names []string
			var last []byte
			for {
				hdr, err := rd.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				names = append(names, hdr.Name)
				if hdr.Name == "three" {
					if last, err = io.ReadAll(rd); err != nil {
						t.Fatal(err)
					}
				}
			}
			if len(names) != 3 || names[2] != "three" || string(last) != "hijkl" {
				t.Errorf("got members %v and last body %q", names, last)
			}
		})
	}
}

// noEndSeeker can seek relative to the current position but not the end.
type noEndSeeker struct{ *bytes.Reader }

func (s noEndSeeker) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return 0, errors.New("cannot seek from end")
	}
	return s.Reader.Seek(offset, whence)
}

func TestSkipWithSeekerThatCannotSeekToEnd(t *testing.T) {
	data := archive(
		memberHeader("one", "0", "0", "0", "644", "3")+"abc\n",
		memberHeader("two", "0", "0", "0", "644", "4")+"defg",
	)
	rd := mustNewReader(t, noEndSeeker{bytes.NewReader(data)})
	if _, err := rd.Next(); err != nil {
		t.Fatal(err)
	}
	hdr, err := rd.Next()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(rd); hdr.Name != "two" || err != nil || string(b) != "defg" {
		t.Errorf("got %q %q %v", hdr.Name, b, err)
	}
}
