// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// tarGz is a .tar.gz holding files, by path.
func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestReadSdistProject reads the pyproject.toml at a source release's
// top, never a deeper one, and refuses a file whose sha256 differs from
// PyPI's.
func TestReadSdistProject(t *testing.T) {
	t.Parallel()
	good := tarGz(t, map[string]string{"jq-1.13.0/pyproject.toml": "top", "jq-1.13.0/deps/pyproject.toml": "deep", "jq-1.13.0/PKG-INFO": "Name: jq\n"})
	none := tarGz(t, map[string]string{"jq-1.13.0/deps/pyproject.toml": "deep", "jq-1.13.0/PKG-INFO": "Name: jq\n"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(map[string][]byte{"/good.tar.gz": good, "/none.tar.gz": none}[r.URL.Path])
	}))
	t.Cleanup(srv.Close)
	c := &PyPI{Client: srv.Client(), Delays: []time.Duration{}}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	got, err := ReadSdist(t.Context(), c, File{Name: "good.tar.gz", URL: srv.URL + "/good.tar.gz", SHA256: sum(good)})
	if err != nil || string(got.Project) != "top" {
		t.Errorf("ReadSdist() = %q, %v; want the top pyproject.toml", got.Project, err)
	}
	if got, err = ReadSdist(t.Context(), c, File{Name: "none.tar.gz", URL: srv.URL + "/none.tar.gz", SHA256: sum(none)}); err != nil || got.Project != nil {
		t.Errorf("ReadSdist() of a release with no top pyproject.toml = %q, %v; want none, never the deeper one", got.Project, err)
	}
	if _, err = ReadSdist(t.Context(), c, File{Name: "good.tar.gz", URL: srv.URL + "/good.tar.gz", SHA256: sum(none)}); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("ReadSdist() of a file whose sha256 differs = %v; want an error naming the sha256", err)
	}
}

// TestReadSdist reads a source release's PKG-INFO beside its
// pyproject.toml, takes one with no pyproject.toml as one asking nothing,
// and refuses one with no PKG-INFO at its top.
func TestReadSdist(t *testing.T) {
	t.Parallel()
	legacy := tarGz(t, map[string]string{"feedgen-1.0.0/setup.py": "", "feedgen-1.0.0/PKG-INFO": "Name: feedgen\nLicense: BSD\n"})
	bare := tarGz(t, map[string]string{"feedgen-1.0.0/setup.py": "", "feedgen-1.0.0/docs/PKG-INFO": "Name: deep\n"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(map[string][]byte{"/legacy.tar.gz": legacy, "/bare.tar.gz": bare}[r.URL.Path])
	}))
	t.Cleanup(srv.Close)
	c := &PyPI{Client: srv.Client(), Delays: []time.Duration{}}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	got, err := ReadSdist(t.Context(), c, File{Name: "legacy.tar.gz", URL: srv.URL + "/legacy.tar.gz", SHA256: sum(legacy)})
	if err != nil || got.Project != nil || string(got.Metadata) != "Name: feedgen\nLicense: BSD\n" {
		t.Errorf("ReadSdist() = %+v, %v; want no pyproject.toml and the top PKG-INFO", got, err)
	}
	if _, err = ReadSdist(t.Context(), c, File{Name: "bare.tar.gz", URL: srv.URL + "/bare.tar.gz", SHA256: sum(bare)}); err == nil || !strings.Contains(err.Error(), "no PKG-INFO") {
		t.Errorf("ReadSdist() of a release with no PKG-INFO at its top = %v; want an error saying so", err)
	}
}

// TestReadSdistFiles reads the files asked for, by their path below the
// release's top, and every Cargo.toml, and leaves out one the release
// does not hold.
func TestReadSdistFiles(t *testing.T) {
	t.Parallel()
	body := tarGz(t, map[string]string{
		"charset_normalizer-3.5.3/PKG-INFO":               "Name: charset-normalizer\n",
		"charset_normalizer-3.5.3/_build_hook/backend.py": "CYTHON_SPEC = \"Cython\"\n",
		"charset_normalizer-3.5.3/_build_hook/pgo.py":     "",
		"charset_normalizer-3.5.3/rust/Cargo.toml":        "[package]\n",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	c := &PyPI{Client: srv.Client(), Delays: []time.Duration{}}
	h := sha256.Sum256(body)
	got, err := ReadSdist(t.Context(), c, File{Name: "c.tar.gz", URL: srv.URL + "/c.tar.gz", SHA256: hex.EncodeToString(h[:])}, "_build_hook/backend.py", "missing.py")
	if err != nil || len(got.Files) != 2 || string(got.Files["_build_hook/backend.py"]) != "CYTHON_SPEC = \"Cython\"\n" || string(got.Files["rust/Cargo.toml"]) != "[package]\n" {
		t.Errorf("ReadSdist() files = %q, %v; want _build_hook/backend.py and every Cargo.toml", got.Files, err)
	}
}
