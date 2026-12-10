package ar

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// memberHeader builds a 60-byte ar member header from raw field values, so
// tests can put anything (blank, negative, garbage) in each field.
func memberHeader(name, mtime, uid, gid, mode, size string) string {
	return fmt.Sprintf("%-16s%-12s%-6s%-6s%-8s%-10s`\n", name, mtime, uid, gid, mode, size)
}

// mustNewReader returns NewReader(r), failing the test on an error.
func mustNewReader(t *testing.T, r io.Reader) *Reader {
	t.Helper()
	rd, err := NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	return rd
}

func archive(members ...string) []byte {
	return []byte(GLOBAL_HEADER + strings.Join(members, ""))
}

// readAll reads every member of an archive and returns the first error, if
// any. A panic fails the calling test.
func readAll(t *testing.T, data []byte) ([]*Header, error) {
	t.Helper()
	rd := mustNewReader(t, bytes.NewReader(data))
	var headers []*Header
	for {
		hdr, err := rd.Next()
		if errors.Is(err, io.EOF) {
			return headers, nil
		}
		if err != nil {
			return headers, err
		}
		headers = append(headers, hdr)
		if _, err := io.Copy(io.Discard, rd); err != nil {
			return headers, err
		}
	}
}

func TestReadHeaderRejectsMalformedFields(t *testing.T) {
	tests := []struct {
		name   string
		header string
	}{
		{
			// https://github.com/blakesmith/ar/issues/16: Read panicked with
			// "slice bounds out of range [:-1000000]"
			name:   "negative size",
			header: memberHeader("data.txt", "0", "0", "0", "644", "-1000000"),
		},
		{
			name:   "non-numeric size",
			header: memberHeader("data.txt", "0", "0", "0", "644", "zz"),
		},
		{
			name:   "non-octal mode",
			header: memberHeader("data.txt", "0", "0", "0", "100698", "4"),
		},
		{
			name:   "non-numeric modification time",
			header: memberHeader("data.txt", "yesterday", "0", "0", "644", "4"),
		},
		{
			name:   "non-numeric uid",
			header: memberHeader("data.txt", "0", "root", "0", "644", "4"),
		},
		{
			name:   "non-numeric gid",
			header: memberHeader("data.txt", "0", "0", "wheel", "644", "4"),
		},
		{
			name:   "bad header terminator",
			header: strings.TrimSuffix(memberHeader("data.txt", "0", "0", "0", "644", "4"), "`\n") + "\n\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := readAll(t, archive(tt.header+"data"))
			if !errors.Is(err, ErrHeader) {
				t.Fatalf("expected ErrHeader, got %v", err)
			}
		})
	}
}

// onlyReader hides any Seek method, so the Reader skips members by copying.
type onlyReader struct{ io.Reader }

func TestReadHugeDeclaredSize(t *testing.T) {
	// The size field is 10 digits wide, so 9999999999 (~9.3 GiB) is the largest
	// size a header can declare. The reader must not allocate in proportion to
	// it, whether the caller reads the member or skips it with Next.
	data := archive(memberHeader("data.txt", "0", "0", "0", "644", "9999999999") + "data")

	tests := []struct {
		name string
		src  func() io.Reader
		read bool
	}{
		{name: "read member, seekable source", src: func() io.Reader { return bytes.NewReader(data) }, read: true},
		{name: "read member, non-seekable source", src: func() io.Reader { return onlyReader{bytes.NewReader(data)} }, read: true},
		{name: "skip member, seekable source", src: func() io.Reader { return bytes.NewReader(data) }},
		{name: "skip member, non-seekable source", src: func() io.Reader { return onlyReader{bytes.NewReader(data)} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)

			rd := mustNewReader(t, tt.src())
			hdr, err := rd.Next()
			if err != nil {
				t.Fatal(err)
			}
			if hdr.Size != 9999999999 {
				t.Fatalf("Size should be 9999999999 but is %d", hdr.Size)
			}
			if tt.read {
				n, _ := io.Copy(io.Discard, rd)
				if n != 4 {
					t.Errorf("should read the 4 bytes present, read %d", n)
				}
			}
			// the archive has no more members; this must terminate either way
			_, _ = rd.Next()

			runtime.ReadMemStats(&after)
			if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
				t.Errorf("allocated %d bytes for a member declaring 9999999999 bytes; expected under 1 MiB", allocated)
			}
		})
	}
}

func TestReadHeaderMode(t *testing.T) {
	tests := []struct {
		name string
		mode string
		want int64
	}{
		{name: "regular file st_mode (GNU ar)", mode: "100644", want: 0o644},
		{name: "permission bits only", mode: "644", want: 0o644},
		// https://github.com/blakesmith/ar/pull/8: ELF static libraries use "0"
		{name: "zero", mode: "0", want: 0},
		// previously panicked with "slice bounds out of range [3:1]"
		{name: "blank", mode: "", want: 0},
		{name: "directory st_mode", mode: "40755", want: 0o755},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers, err := readAll(t, archive(memberHeader("data.txt", "0", "0", "0", tt.mode, "4")+"data"))
			if err != nil {
				t.Fatal(err)
			}
			if len(headers) != 1 {
				t.Fatalf("expected 1 member, got %d", len(headers))
			}
			if headers[0].Mode != tt.want {
				t.Errorf("Mode should be %o but is %o", tt.want, headers[0].Mode)
			}
		})
	}
}

func TestReadHeaderBlankFields(t *testing.T) {
	// GNU ar writes its long-name table ("//") with only name and size set.
	data := archive(
		memberHeader("//", "", "", "", "", "6")+"long/\n",
		memberHeader("data.txt", "0", "0", "0", "644", "4")+"data",
	)
	headers, err := readAll(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if len(headers) != 2 {
		t.Fatalf("expected 2 members, got %d", len(headers))
	}
	if headers[0].Name != "//" || headers[0].Size != 6 || headers[0].Mode != 0 || headers[0].Uid != 0 {
		t.Errorf("unexpected long-name table header: %+v", headers[0])
	}
}

func TestWriterReaderModeRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.WriteGlobalHeader(); err != nil {
		t.Fatal(err)
	}
	body := "data"
	if err := w.WriteHeader(&Header{Name: "data.txt", ModTime: time.Unix(0, 0), Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}

	headers, err := readAll(t, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if headers[0].Mode != 0o755 {
		t.Errorf("Mode should round-trip as 755 but is %o", headers[0].Mode)
	}
}

func TestNewReaderChecksMagic(t *testing.T) {
	t.Run("valid archive", func(t *testing.T) {
		f, err := os.Open("./fixtures/hello.a")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()

		rd, err := NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		hdr, err := rd.Next()
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name != "hello.txt" {
			t.Errorf("Header name should be hello.txt but is %s", hdr.Name)
		}
	})

	for name, input := range map[string]string{
		"wrong magic": "!<arck>\n",
		"truncated":   "!<ar",
		"empty":       "",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewReader(strings.NewReader(input))
			if !errors.Is(err, ErrBadMagicHeader) {
				t.Fatalf("expected ErrBadMagicHeader, got %v", err)
			}
		})
	}
}

// FuzzReader checks that no input makes the reader panic, and that Read never
// returns more bytes than the member header declared.
func FuzzReader(f *testing.F) {
	for _, path := range []string{"./fixtures/hello.a", "./fixtures/multi_archive.a"} {
		data, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add(archive(memberHeader("data.txt", "0", "0", "0", "", "4") + "data"))
	f.Add(archive(memberHeader("data.txt", "0", "0", "0", "644", "-1000000") + "data"))

	f.Fuzz(func(t *testing.T, data []byte) {
		rd, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		for range 100 {
			hdr, err := rd.Next()
			if err != nil {
				return
			}
			if hdr.Size < 0 {
				t.Fatalf("Next returned a negative size %d without an error", hdr.Size)
			}
			n, err := io.Copy(io.Discard, rd)
			if n > hdr.Size {
				t.Fatalf("read %d bytes from a member of size %d", n, hdr.Size)
			}
			if err != nil {
				return
			}
		}
	})
}
