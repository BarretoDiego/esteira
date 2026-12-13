package gitx

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func tarOf(t *testing.T, entries ...tar.Header) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, h := range entries {
		h := h
		if h.Typeflag == tar.TypeReg {
			h.Size = 1
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte("x"))
		}
	}
	_ = tw.Close()
	return &b
}

func TestExtractRejectsEscapes(t *testing.T) {
	for name, h := range map[string]tar.Header{
		"dotdot":   {Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"absolute": {Name: "/etc/evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"symlink":  {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../../etc"},
		"abs link": {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		"device":   {Name: "dev", Typeflag: tar.TypeChar},
	} {
		if err := ExtractTar(tarOf(t, h), t.TempDir()); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestArtifactsRoundTrip(t *testing.T) {
	src := t.TempDir()
	_ = os.MkdirAll(filepath.Join(src, "dist", "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "dist", "sub", "a"), []byte("A"), 0o755)
	_ = os.Symlink("sub/a", filepath.Join(src, "dist", "link"))
	var b bytes.Buffer
	if err := PackArtifacts(&b, src, []string{"dist"}); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := ExtractArtifacts(&b, dst); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "dist", "link")); err != nil || string(data) != "A" {
		t.Fatalf("%q %v", data, err)
	}
	if fi, _ := os.Stat(filepath.Join(dst, "dist", "sub", "a")); fi.Mode()&0o111 == 0 {
		t.Fatal("exec bit lost")
	}
}
