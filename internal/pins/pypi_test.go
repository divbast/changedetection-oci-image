// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// file is one file of a release, as PyPI's JSON API lists it.
type file struct {
	Filename    string            `json:"filename"`
	PackageType string            `json:"packagetype"`
	URL         string            `json:"url"`
	Digests     map[string]string `json:"digests"`
	Yanked      bool              `json:"yanked"`
	Reason      string            `json:"yanked_reason,omitempty"`
}

// sdist and wheel are a release's files, each with a sha256 made from its
// name, so a test can tell which was chosen.
func sdist(name string) file {
	return file{Filename: name, PackageType: "sdist", URL: "https://files.example/" + name, Digests: map[string]string{"sha256": sum(name)}}
}

func wheel(name string) file {
	return file{Filename: name, PackageType: "bdist_wheel", URL: "https://files.example/" + name, Digests: map[string]string{"sha256": sum(name)}}
}

// sum is a sha256-shaped stand-in for name's digest.
func sum(name string) string {
	return strings.Repeat("0", 64-len(name)%64) + strings.Repeat("a", len(name)%64)
}

// fakePyPI serves PyPI's JSON API for releases, keyed "<name>/<version>",
// and counts each request in hits, when not nil.
func fakePyPI(t *testing.T, releases map[string][]file) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/pypi/"), "/json")
		files, ok := releases[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"urls": files}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestChooseFiles(t *testing.T) {
	t.Parallel()
	srv := fakePyPI(t, map[string][]file{
		"idna/3.20":  {sdist("idna-3.20.tar.gz"), wheel("idna-3.20-py3-none-any.whl")},
		"six/1.17.0": {sdist("six-1.17.0.tar.gz"), wheel("six-1.17.0-py2.py3-none-any.whl")},
		// A compiled wheel for every platform, and a pure one: the source
		// release, since the pure wheel is the build without its C code
		"charset-normalizer/3.5.2": {
			wheel("charset_normalizer-3.5.2-cp315-cp315-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
			wheel("charset_normalizer-3.5.2-py3-none-any.whl"), sdist("charset_normalizer-3.5.2.tar.gz"),
		},
		"ujson/6.0.0": {
			wheel("ujson-6.0.0-cp315-cp315-manylinux_2_17_aarch64.manylinux2014_aarch64.whl"),
			wheel("ujson-6.0.0-cp315-cp315-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
			sdist("ujson-6.0.0.tar.gz"),
		},
		"windows-only/1.0": {wheel("windows_only-1.0-cp315-cp315-win_amd64.whl")},
		"wheel-only/1.0":   {wheel("wheel_only-1.0-py2-none-any.whl")},
		"speedups-no-sdist/1.0": {
			wheel("speedups_no_sdist-1.0-py3-none-any.whl"), wheel("speedups_no_sdist-1.0-cp315-cp315-manylinux_2_17_x86_64.whl"),
		},
		"pulled/1.0": {func() file { f := sdist("pulled-1.0.tar.gz"); f.Yanked, f.Reason = true, "broken metadata"; return f }()},
	})
	c := &PyPI{Base: srv.URL, Client: srv.Client()}
	for _, tt := range []struct {
		name, version, want string
		fromSource          bool
		wantErr             string
		// upstream is a release the requirements pin with ==, and yanked the reason
		// PyPI gives for yanking it, which the lock must keep
		upstream bool
		yanked   string
	}{
		{name: "idna", version: "3.20", want: "idna-3.20-py3-none-any.whl"},
		{name: "six", version: "1.17.0", want: "six-1.17.0-py2.py3-none-any.whl"},
		{name: "charset_normalizer", version: "3.5.2", want: "charset_normalizer-3.5.2.tar.gz", fromSource: true},
		{name: "speedups-no-sdist", version: "1.0", wantErr: "no source release"},
		{name: "ujson", version: "6.0.0", want: "ujson-6.0.0.tar.gz", fromSource: true},
		{name: "windows-only", version: "1.0", wantErr: "no source release"},
		{name: "wheel-only", version: "1.0", wantErr: "neither a pure wheel nor a source release"},
		// A yanked release pins.txt names is refused; one upstream pins with
		// == is kept, as pip keeps it, saying why it was yanked
		{name: "pulled", version: "1.0", wantErr: "yanked"},
		{name: "pulled", version: "1.0", upstream: true, want: "pulled-1.0.tar.gz", fromSource: true, yanked: "broken metadata"},
		{name: "absent", version: "1.0", wantErr: "404"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ChooseFiles(t.Context(), c, Pinned{Name: tt.name, Version: tt.version, Upstream: tt.upstream})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), tt.name) {
					t.Errorf("ChooseFiles(%s) = %+v, %v; want an error naming it and %q", tt.name, got, err, tt.wantErr)
				}
				return
			}
			if err != nil || len(got.Files) != 1 || got.Files[0].Name != tt.want || got.Files[0].SHA256 != sum(tt.want) || got.FromSource != tt.fromSource {
				t.Errorf("ChooseFiles(%s) = %+v, %v; want %s alone, from source %t", tt.name, got, err, tt.want, tt.fromSource)
			}
			if got.Yanked != (tt.yanked != "") || got.YankedReason != tt.yanked {
				t.Errorf("ChooseFiles(%s) = yanked %t, %q; want %q", tt.name, got.Yanked, got.YankedReason, tt.yanked)
			}
		})
	}
}

func TestChooseBuildFiles(t *testing.T) {
	t.Parallel()
	srv := fakePyPI(t, map[string][]file{
		"setuptools/82.0.1": {wheel("setuptools-82.0.1-py3-none-any.whl"), sdist("setuptools-82.0.1.tar.gz")},
		// A Rust binary with no pure wheel: each Linux glibc wheel of the
		// two architectures the image builds for
		"maturin/1.14.1": {
			wheel("maturin-1.14.1-py3-none-manylinux_2_12_x86_64.manylinux2010_x86_64.musllinux_1_1_x86_64.whl"),
			wheel("maturin-1.14.1-py3-none-manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64.whl"),
			wheel("maturin-1.14.1-py3-none-musllinux_1_1_armv7l.whl"),
			wheel("maturin-1.14.1-py3-none-win_amd64.whl"),
			wheel("maturin-1.14.1-py3-none-macosx_10_12_x86_64.macosx_11_0_arm64.macosx_10_12_universal2.whl"),
			sdist("maturin-1.14.1.tar.gz"),
		},
		"musl-only/1.0": {wheel("musl_only-1.0-py3-none-musllinux_1_1_x86_64.whl")},
		// A compiled build tool no list names, though it has every wheel
		"patchelf/0.17.2": {
			wheel("patchelf-0.17.2-py3-none-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
			wheel("patchelf-0.17.2-py3-none-manylinux_2_17_aarch64.manylinux2014_aarch64.whl"),
		},
		"pulled/2.0": {func() file { f := wheel("pulled-2.0-py3-none-any.whl"); f.Yanked = true; return f }()},
	})
	c := &PyPI{Base: srv.URL, Client: srv.Client()}
	got, err := ChooseBuildFiles(t.Context(), c, Pinned{Name: "setuptools", Version: "82.0.1"}, "3.15")
	if err != nil || len(got.Files) != 1 || got.Files[0].Name != "setuptools-82.0.1-py3-none-any.whl" {
		t.Errorf("ChooseBuildFiles(setuptools) = %+v, %v; want its pure wheel alone", got, err)
	}
	got, err = ChooseBuildFiles(t.Context(), c, Pinned{Name: "maturin", Version: "1.14.1"}, "3.15")
	names := make([]string, 0, len(got.Files))
	for _, f := range got.Files {
		names = append(names, f.Name)
	}
	want := []string{
		"maturin-1.14.1-py3-none-manylinux_2_12_x86_64.manylinux2010_x86_64.musllinux_1_1_x86_64.whl",
		"maturin-1.14.1-py3-none-manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64.whl",
	}
	slices.Sort(names)
	if err != nil || !slices.Equal(names, want) {
		t.Errorf("ChooseBuildFiles(maturin) = %q, %v; want %q", names, err, want)
	}
	if _, err = ChooseBuildFiles(t.Context(), c, Pinned{Name: "patchelf", Version: "0.17.2"}, "3.15"); err == nil ||
		!strings.Contains(err.Error(), "patchelf 0.17.2") || !strings.Contains(err.Error(), "compiled") {
		t.Errorf("ChooseBuildFiles(patchelf) = %v, want an error naming it as a compiled wheel no list allows", err)
	}
	if _, err = ChooseBuildFiles(t.Context(), c, Pinned{Name: "musl-only", Version: "1.0"}, "3.15"); err == nil || !strings.Contains(err.Error(), "musl-only") {
		t.Errorf("ChooseBuildFiles(musl-only) = %v, want an error naming it", err)
	}
	// A build backend is pins.txt's alone, so a yanked one is refused
	if _, err = ChooseBuildFiles(t.Context(), c, Pinned{Name: "pulled", Version: "2.0"}, "3.15"); err == nil || !strings.Contains(err.Error(), "pulled 2.0 is yanked") {
		t.Errorf("ChooseBuildFiles(yanked) = %v, want an error naming it as yanked", err)
	}
}

// TestGetRetries is a server that fails twice with 503 then answers, and
// one that answers 404: the first is tried again, the second is not.
func TestGetRetries(t *testing.T) {
	t.Parallel()
	var tries, missing atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			missing.Add(1)
			http.NotFound(w, r)
			return
		}
		if tries.Add(1) <= 2 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	delays := []time.Duration{0, 0, 0}
	body, err := get(t.Context(), srv.Client(), srv.URL+"/flaky", delays)
	if err != nil || string(body) != "ok" || tries.Load() != 3 {
		t.Errorf("get(flaky) = %q, %v after %d tries; want ok after 3", body, err, tries.Load())
	}
	if _, err = get(t.Context(), srv.Client(), srv.URL+"/missing", delays); err == nil || missing.Load() != 1 {
		t.Errorf("get(missing) = %v after %d tries; want a 404 after 1", err, missing.Load())
	}
}

// TestChooseBuildFilesFollowsPython checks a build backend with no pure
// wheel is locked to the wheels of the image's own Python, which the
// Containerfile's DHI Python names: a new Python minor, as Renovate moves
// it, takes that Python's wheels, and an abi3 wheel for it or an older
// Python, but never the last Python's wheels or an abi3 one for a newer
// Python, which pip on that Python refuses.
func TestChooseBuildFilesFollowsPython(t *testing.T) {
	t.Parallel()
	srv := fakePyPI(t, map[string][]file{
		"librt/1.0": {
			wheel("librt-1.0-cp315-cp315-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
			wheel("librt-1.0-cp315-cp315-manylinux_2_17_aarch64.manylinux2014_aarch64.whl"),
			wheel("librt-1.0-cp316-cp316-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
			wheel("librt-1.0-cp316-cp316-manylinux_2_17_aarch64.manylinux2014_aarch64.whl"),
			wheel("librt-1.0-cp312-abi3-manylinux_2_28_x86_64.whl"),
			wheel("librt-1.0-cp317-abi3-manylinux_2_28_aarch64.whl"),
			// Free-threaded: never the image's Python
			wheel("librt-1.0-cp315-cp315t-manylinux_2_17_x86_64.manylinux2014_x86_64.whl"),
		},
	})
	c := &PyPI{Base: srv.URL, Client: srv.Client()}
	for _, tt := range []struct {
		python string
		want   []string
	}{
		{"3.15", []string{
			"librt-1.0-cp312-abi3-manylinux_2_28_x86_64.whl",
			"librt-1.0-cp315-cp315-manylinux_2_17_aarch64.manylinux2014_aarch64.whl",
			"librt-1.0-cp315-cp315-manylinux_2_17_x86_64.manylinux2014_x86_64.whl",
		}},
		{"3.16", []string{
			"librt-1.0-cp312-abi3-manylinux_2_28_x86_64.whl",
			"librt-1.0-cp316-cp316-manylinux_2_17_aarch64.manylinux2014_aarch64.whl",
			"librt-1.0-cp316-cp316-manylinux_2_17_x86_64.manylinux2014_x86_64.whl",
		}},
		{"3.17", []string{
			"librt-1.0-cp312-abi3-manylinux_2_28_x86_64.whl",
			"librt-1.0-cp317-abi3-manylinux_2_28_aarch64.whl",
		}},
	} {
		t.Run(tt.python, func(t *testing.T) {
			t.Parallel()
			got, err := ChooseBuildFiles(t.Context(), c, Pinned{Name: "librt", Version: "1.0"}, tt.python)
			names := make([]string, 0, len(got.Files))
			for _, f := range got.Files {
				names = append(names, f.Name)
			}
			slices.Sort(names)
			if err != nil || !slices.Equal(names, tt.want) {
				t.Errorf("ChooseBuildFiles(librt, %s) = %q, %v; want %q", tt.python, names, err, tt.want)
			}
		})
	}
	// Python 3.14 has no wheel for aarch64: the cp317 abi3 wheel needs a
	// newer Python
	if _, err := ChooseBuildFiles(t.Context(), c, Pinned{Name: "librt", Version: "1.0"}, "3.14"); err == nil || !strings.Contains(err.Error(), "aarch64") {
		t.Errorf("ChooseBuildFiles(librt, 3.14) = %v, want an error naming aarch64", err)
	}
	for _, python := range []string{"2.7", "3", "3.x", "3.15.2"} {
		if _, err := ChooseBuildFiles(t.Context(), c, Pinned{Name: "librt", Version: "1.0"}, python); err == nil || !strings.Contains(err.Error(), "not 3.<minor>") {
			t.Errorf("ChooseBuildFiles(librt, %q) = %v, want an error naming the Python", python, err)
		}
	}
}

// TestChooseFilesCompiledWheels is the one package the lock takes PyPI's
// compiled wheels of, tiktoken: the Linux glibc wheel of the image's
// Python for each architecture, never the free-threaded, musl or source
// files; and a release with no such wheel for one architecture is refused.
// Every other package with the same files still comes from source.
func TestChooseFilesCompiledWheels(t *testing.T) {
	t.Parallel()
	release := func(name string, arches ...string) []file {
		files := make([]file, 0, 1+3*len(arches))
		files = append(files, sdist(name+"-0.14.0.tar.gz"))
		for _, a := range arches {
			files = append(files,
				wheel(name+"-0.14.0-cp315-cp315-manylinux_2_28_"+a+".whl"),
				wheel(name+"-0.14.0-cp315-cp315t-manylinux_2_28_"+a+".whl"),
				wheel(name+"-0.14.0-cp315-cp315-musllinux_1_2_"+a+".whl"))
		}
		return files
	}
	srv := fakePyPI(t, map[string][]file{
		"tiktoken/0.14.0": release("tiktoken", "x86_64", "aarch64"),
		"tiktoken/0.15.0": func() []file {
			f := release("tiktoken", "x86_64")
			for i := range f {
				f[i].Filename = strings.ReplaceAll(f[i].Filename, "0.14.0", "0.15.0")
			}
			return f
		}(),
		"rustlib/0.14.0": release("rustlib", "x86_64", "aarch64"),
	})
	c := &PyPI{Base: srv.URL, Client: srv.Client(), Python: "3.15"}

	got, err := ChooseFiles(t.Context(), c, Pinned{Name: "tiktoken", Version: "0.14.0"})
	names := make([]string, 0, len(got.Files))
	for _, f := range got.Files {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	want := []string{"tiktoken-0.14.0-cp315-cp315-manylinux_2_28_aarch64.whl", "tiktoken-0.14.0-cp315-cp315-manylinux_2_28_x86_64.whl"}
	if err != nil || !slices.Equal(names, want) || got.FromSource || !got.CompiledWheels {
		t.Errorf("ChooseFiles(tiktoken) = %v, from source %t, compiled wheels %t, %v; want %v, as compiled wheels", names, got.FromSource, got.CompiledWheels, err, want)
	}

	if _, err = ChooseFiles(t.Context(), c, Pinned{Name: "tiktoken", Version: "0.15.0"}); err == nil ||
		!strings.Contains(err.Error(), "tiktoken 0.15.0") || !strings.Contains(err.Error(), "aarch64") {
		t.Errorf("ChooseFiles(tiktoken 0.15.0) with no aarch64 wheel = %v; want an error naming it and aarch64", err)
	}

	// Any other package's compiled wheels are never taken
	other, err := ChooseFiles(t.Context(), c, Pinned{Name: "rustlib", Version: "0.14.0"})
	if err != nil || len(other.Files) != 1 || other.Files[0].Name != "rustlib-0.14.0.tar.gz" || !other.FromSource || other.CompiledWheels {
		t.Errorf("ChooseFiles(rustlib) = %+v, %v; want its source release alone", other, err)
	}
}

// TestCheckCompiledWheels refuses any compiled wheel in the runtime lock
// but the one package named for it: the image runs every other package
// from its pure wheel or from its source release, built here.
func TestCheckCompiledWheels(t *testing.T) {
	t.Parallel()
	ok := []Locked{
		{Name: "six", Version: "1.17.0", Files: []File{{Name: "six-1.17.0-py2.py3-none-any.whl", Wheel: true}}},
		{Name: "ujson", Version: "6.0.0", FromSource: true, Files: []File{{Name: "ujson-6.0.0.tar.gz"}}},
		{Name: "tiktoken", Version: "0.14.0", CompiledWheels: true, Files: []File{{Name: "tiktoken-0.14.0-cp315-cp315-manylinux_2_28_x86_64.whl", Wheel: true}}},
	}
	if err := CheckCompiledWheels(ok); err != nil {
		t.Errorf("CheckCompiledWheels() = %v; want nil", err)
	}
	for _, bad := range []Locked{
		{Name: "ujson", Version: "6.0.0", Files: []File{{Name: "ujson-6.0.0-cp315-cp315-manylinux_2_17_x86_64.whl", Wheel: true}}},
		{Name: "rustlib", Version: "1.0", CompiledWheels: true, Files: []File{{Name: "rustlib-1.0-cp315-cp315-manylinux_2_28_x86_64.whl", Wheel: true}}},
	} {
		if err := CheckCompiledWheels(append(slices.Clone(ok), bad)); err == nil || !strings.Contains(err.Error(), bad.Name) {
			t.Errorf("CheckCompiledWheels(%s) = %v; want an error naming it", bad.Name, err)
		}
	}
}
