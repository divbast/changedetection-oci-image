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

// TestSdistProject reads the pyproject.toml at a source release's top,
// never a deeper one, and refuses a file whose sha256 differs from PyPI's
// or that holds none at its top.
func TestSdistProject(t *testing.T) {
	t.Parallel()
	good := tarGz(t, map[string]string{"jq-1.13.0/pyproject.toml": "top", "jq-1.13.0/deps/pyproject.toml": "deep"})
	none := tarGz(t, map[string]string{"jq-1.13.0/deps/pyproject.toml": "deep"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(map[string][]byte{"/good.tar.gz": good, "/none.tar.gz": none}[r.URL.Path])
	}))
	t.Cleanup(srv.Close)
	c := &PyPI{Client: srv.Client(), Delays: []time.Duration{}}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	text, _, err := SdistProject(t.Context(), c, File{Name: "good.tar.gz", URL: srv.URL + "/good.tar.gz", SHA256: sum(good)})
	if err != nil || string(text) != "top" {
		t.Errorf("SdistProject() = %q, %v; want the top pyproject.toml", text, err)
	}
	for _, tt := range []struct{ name, file, sha, want string }{
		{"wrong-sha", "good.tar.gz", sum(none), "sha256"},
		{"no-top", "none.tar.gz", sum(none), "no pyproject.toml at its top"},
	} {
		if _, _, err := SdistProject(t.Context(), c, File{Name: tt.file, URL: srv.URL + "/" + tt.file, SHA256: tt.sha}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: SdistProject() = %v; want an error naming %q", tt.name, err, tt.want)
		}
	}
}
