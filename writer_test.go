/*
Copyright (c) 2013 Blake Smith <blakesmith0@gmail.com>

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
*/
package ar

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

func TestGlobalHeaderWrite(t *testing.T) {
	var buf bytes.Buffer
	writer := NewWriter(&buf)
	if err := writer.WriteGlobalHeader(); err != nil {
		t.Error(err)
	}

	globalHeader := buf.Bytes()
	expectedHeader := []byte("!<arch>\n")
	if !bytes.Equal(globalHeader, expectedHeader) {
		t.Errorf("Global header should be %s but is %s", expectedHeader, globalHeader)
	}
}

func TestSimpleFile(t *testing.T) {
	hdr := new(Header)
	body := "Hello world!\n"
	hdr.ModTime = time.Unix(1361157466, 0)
	hdr.Name = "hello.txt"
	hdr.Size = int64(len(body))
	hdr.Mode = 0644
	hdr.Uid = 501
	hdr.Gid = 20

	var buf bytes.Buffer
	writer := NewWriter(&buf)
	writer.WriteGlobalHeader()
	writer.WriteHeader(hdr)
	_, err := writer.Write([]byte(body))
	if err != nil {
		t.Error(err)
	}

	f, _ := os.Open("./fixtures/hello.a")
	defer f.Close()

	b, err := io.ReadAll(f)
	if err != nil {
		t.Error(err)
	}

	actual := buf.Bytes()
	if !bytes.Equal(b, actual) {
		t.Errorf("Expected %s to equal %s", actual, b)
	}
}

func TestWriteTooLong(t *testing.T) {
	body := "Hello world!\n"

	hdr := new(Header)
	hdr.Size = 1

	var buf bytes.Buffer
	writer := NewWriter(&buf)
	writer.WriteHeader(hdr)
	_, err := writer.Write([]byte(body))
	if err != ErrWriteTooLong {
		t.Errorf("Error should have been: %s", ErrWriteTooLong)
	}
}

func TestWriteHeaderModeField(t *testing.T) {
	// The mode field holds the full st_mode, so a regular file's permission
	// bits go in behind the S_IFREG bits. Permission bits that need fewer
	// than three octal digits must not shift those along: 0644 is "100644",
	// but 044 is "100044" and not "10044", which is a fifo. Reader masks the
	// field to the permission bits, so a round trip through this package
	// alone cannot catch a wrong file type.
	tests := []struct {
		mode int64
		want string
	}{
		{mode: 0o644, want: "100644  "},
		{mode: 0o755, want: "100755  "},
		{mode: 0o044, want: "100044  "},
		{mode: 0o004, want: "100004  "},
		// ELF static libraries write mode "0", which Reader reads as 0
		{mode: 0, want: "100000  "},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%#o", tt.mode), func(t *testing.T) {
			body := "data"
			var buf bytes.Buffer
			w := NewWriter(&buf)
			if err := w.WriteGlobalHeader(); err != nil {
				t.Fatal(err)
			}
			hdr := &Header{Name: "data.txt", ModTime: time.Unix(0, 0), Mode: tt.mode, Size: int64(len(body))}
			if err := w.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}

			// the mode field is the 8 bytes after the name (16), the
			// modification time (12), the uid (6) and the gid (6)
			member := buf.Bytes()[len(GLOBAL_HEADER):]
			if got := string(member[40:48]); got != tt.want {
				t.Errorf("mode field for %#o is %q, expected %q", tt.mode, got, tt.want)
			}
		})
	}
}
