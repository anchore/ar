package ar

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// helloHeader matches the member in fixtures/hello.a.
func helloHeader(size int) *Header {
	return &Header{
		Name:    "hello.txt",
		ModTime: time.Unix(1361157466, 0),
		Uid:     501,
		Gid:     20,
		Mode:    0o644,
		Size:    int64(size),
	}
}

func TestWriteInChunksMatchesFixture(t *testing.T) {
	body := "Hello world!\n" // 13 bytes, so the entry needs a padding byte
	want, err := os.ReadFile("./fixtures/hello.a")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		write func(w *Writer) (int64, error)
	}{
		{
			// https://github.com/blakesmith/ar/issues/4: io.Copy returned
			// io.ErrShortWrite because Write counted the padding byte
			name: "io.Copy one byte at a time",
			write: func(w *Writer) (int64, error) {
				return io.Copy(w, iotest.OneByteReader(strings.NewReader(body)))
			},
		},
		{
			// an odd-sized chunk before the last one used to be followed by a
			// stray padding byte in the middle of the data
			name: "odd chunk then the rest",
			write: func(w *Writer) (int64, error) {
				n1, err := w.Write([]byte(body[:3]))
				if err != nil {
					return int64(n1), err
				}
				n2, err := w.Write([]byte(body[3:]))
				return int64(n1 + n2), err
			},
		},
		{
			name: "single write",
			write: func(w *Writer) (int64, error) {
				n, err := w.Write([]byte(body))
				return int64(n), err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewWriter(&buf)
			if err := w.WriteGlobalHeader(); err != nil {
				t.Fatal(err)
			}
			if err := w.WriteHeader(helloHeader(len(body))); err != nil {
				t.Fatal(err)
			}
			n, err := tt.write(w)
			if err != nil {
				t.Fatal(err)
			}
			if n != int64(len(body)) {
				t.Errorf("wrote %d bytes, expected %d (the padding byte must not be counted)", n, len(body))
			}
			if !bytes.Equal(buf.Bytes(), want) {
				t.Errorf("archive differs from fixtures/hello.a:\n got %q\nwant %q", buf.Bytes(), want)
			}
		})
	}
}

func TestWriteMembersRoundTrip(t *testing.T) {
	bodies := []string{"abc", "defg", "h", "", "ijklmnopq"}

	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.WriteGlobalHeader(); err != nil {
		t.Fatal(err)
	}
	for i, body := range bodies {
		if err := w.WriteHeader(&Header{Name: string(rune('a' + i)), Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(w, iotest.OneByteReader(strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
	}

	rd := mustNewReader(t, bytes.NewReader(buf.Bytes()))
	for _, want := range bodies {
		if _, err := rd.Next(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rd)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("read %q, expected %q", got, want)
		}
	}
	if _, err := rd.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("expected io.EOF after the last member, got %v", err)
	}
}
