package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v0.1.1", "v0.1.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.1.1", false},
		{"v0.10.0", "v0.9.9", true},
		{"v1.0.0", "v1.0.0-rc.1", true},
		{"v1.0.0-rc.1", "v1.0.0", false},
		{"v1.0.0-rc.2", "v1.0.0-rc.1", true},
		{"v0.1.0", "dev", true},
		{"dev", "v0.1.0", false},
		{"v0.1", "v0.0.1", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestChecksumAndExtract(t *testing.T) {
	sums := []byte("aaa  other.tar.gz\nbbb  sonolus-notgarupa-server_0.1.1_linux_x86_64.tar.gz\n")
	if got := checksum(sums, "sonolus-notgarupa-server_0.1.1_linux_x86_64.tar.gz"); got != "bbb" {
		t.Errorf("checksum = %q", got)
	}
	if got := checksum(sums, "missing"); got != "" {
		t.Errorf("checksum of a missing file = %q", got)
	}

	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range map[string]string{"./": "", "./README.md": "readme", "./devserver": "binary"} {
		h := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if name == "./" {
			h.Typeflag = tar.TypeDir
		}
		tw.WriteHeader(h)
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	got, err := extractFile(buf.Bytes(), "devserver")
	if err != nil || string(got) != "binary" {
		t.Errorf("extractFile = %q, %v", got, err)
	}
	if _, err := extractFile(buf.Bytes(), "launcher"); err == nil {
		t.Error("a missing file must fail")
	}
}
