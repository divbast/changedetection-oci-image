// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/changedetection-oci-image/internal/pins"
)

const commit = "ffc619947b5ba4e6520e3a0bc70680024e184b2f"

// The commits of changedetection.io and playwright-python the
// Containerfile builds, and the playwright-core tarball the test's npm
// registry gives the sha512 of.
const (
	upstreamCommit   = "3316f256acc5bc01708c85da83b3ee7347c503d8"
	playwrightCommit = "75ceca04b7f4b29c1c026130696568fca68c9e88"
	driverTarball    = "playwright-core-1.56.1.tgz"
)

// driverSum is driverTarball's sha512, in hex.
func driverSum() string {
	h := sha512.Sum512([]byte(driverTarball))
	return hex.EncodeToString(h[:])
}

// containerfile is the start of an app's Containerfile, as the tool reads
// it: the commit of the upstream it builds, Playwright's, with the driver
// and its checksum as the tool writes them, and DHI's Python.
var containerfile = `ARG APP_VERSION=1.2.0
ARG APP_COMMIT=` + commit + `
ARG CHANGEDETECTION_COMMIT=` + upstreamCommit + `
ARG PLAYWRIGHT_VERSION=1.56.0
ARG PLAYWRIGHT_COMMIT=` + playwrightCommit + `
ARG PLAYWRIGHT_DRIVER_VERSION=1.56.1
ARG PLAYWRIGHT_CORE_SHA512=` + driverSum() + `
ARG RUNTIME_IMAGE=dhi.io/python:3.15.2-debian13@sha256:c6c9414d78bd285be1a4dacfb94ae61732c77019605b1678792823e319b720f6
FROM dhi.io/python:3.15.2-debian13-dev@sha256:c73e2cb9e8d56cfab7f01b99f67b2c830e84e7397dfe666d8bfaf5a69ad0ce85 AS deps
COPY python/build-ujson.lock /src/python/
COPY python/build-cryptography.lock /src/python/
COPY python/build-playwright.lock /src/python/
FROM ${RUNTIME_IMAGE}
`

// opencvPin is pins.txt's OpenCV, which upstream's Dockerfile installs
// beside its requirements.
const opencvPin = `
# needed by the screenshot comparison: upstream's Dockerfile installs it beside its requirements
opencv-python-headless==4.13.0.92
`

const pinsTxt = `# upstream leaves it unpinned: cryptography>=3.0
cryptography==50.0.2
` + opencvPin + `
# builds cryptography and ujson from source
setuptools==82.0.1
`

// requirements is a requirements list of the kinds an app's holds: pins,
// a range, and a package for another platform.
const requirements = `six==1.17.0
ujson==6.0.0 # a C extension
cryptography>=3.0
pywin32==312; sys_platform == 'win32'
`

// upstreamPath is where the test's GitHub serves the upstream's own
// requirements.txt, at the Containerfile's commit.
const upstreamPath = "/owner/app/" + commit + "/requirements.txt"

// optionsRequirements is an upstream's requirements.txt with per-line options:
// a package unpinned, one with a range and a per-line --only-binary, and
// one for another platform. optionsPath is where the test's GitHub serves it.
const (
	optionsRequirements = `setuptools
Pillow>=9.0.0 --only-binary=Pillow
pywin32; platform_system == "Windows"
`
	optionsPath = "/owner/other/" + commit + "/requirements.txt"
)

// sdistOf is a source release's .tar.gz holding its PKG-INFO and
// pyproject.toml, with the [build-system] requires given, under its top
// directory, top; or, with none given, no pyproject.toml, as a release
// built by setup.py alone.
func sdistOf(top string, requires ...string) []byte {
	name, _, _ := strings.Cut(top, "-")
	files := map[string]string{top + "/PKG-INFO": "Metadata-Version: 2.4\nName: " + name + "\nLicense-Expression: Apache-2.0\n"}
	if len(requires) > 0 {
		files[top+"/pyproject.toml"] = "[build-system]\nrequires = [\"" + strings.Join(requires, "\", \"") + "\"]\nbuild-backend = \"setuptools.build_meta\"\n"
		files[top+"/tests/pyproject.toml"] = "[build-system]\nrequires = []\n"
	}
	if slices.ContainsFunc(requires, func(r string) bool { return strings.HasPrefix(r, "maturin") }) {
		// a Rust extension, which compiles in one crate from crates.io
		files[top+"/Cargo.toml"] = "[package]\nname = \"ext\"\nversion = \"0.1.0\"\nlicense = \"Apache-2.0\"\n\n[dependencies]\nlibc = \"0.2\"\n"
		files[top+"/Cargo.lock"] = "version = 4\n\n[[package]]\nname = \"ext\"\nversion = \"0.1.0\"\ndependencies = [\"libc\"]\n\n" +
			"[[package]]\nname = \"libc\"\nversion = \"0.2.180\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\n"
	}
	return tarGz(files)
}

// libcCrate is crates.io's archive of the one crate the fixture's Rust
// extension compiles in.
var libcCrate = tarGz(map[string]string{"libc-0.2.180/Cargo.toml": "[package]\nname = \"libc\"\nversion = \"0.2.180\"\nlicense = \"MIT OR Apache-2.0\"\n"})

// tarGz is a .tar.gz of files.
func tarGz(files map[string]string) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			panic(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			panic(err)
		}
	}
	if err := tw.Close(); err != nil {
		panic(err)
	}
	if err := gz.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// sdists are the source releases whose [build-system] the tool reads: the
// ones a build alone is pinned for, and OpenCV's, which bounds build.lock's
// setuptools. The test's PyPI serves each other source release as one
// with no pyproject.toml.
var sdists = map[string][]byte{
	"ujson-6.0.0.tar.gz":                      sdistOf("ujson-6.0.0", "setuptools>=80"),
	"cryptography-50.0.2.tar.gz":              sdistOf("cryptography-50.0.2", "maturin==1.14.1", "cffi>=2.0"),
	"opencv-python-headless-4.13.0.92.tar.gz": sdistOf("opencv-python-headless-4.13.0.92", "setuptools<83", "pip"),
}

// plainSdist is each other source release the test's PyPI serves.
var plainSdist = sdistOf("release-1.0")

// sdist is the source release of that name, as the test's PyPI serves it.
func sdist(name string) []byte {
	if data, ok := sdists[name]; ok {
		return data
	}
	return plainSdist
}

// digest is the sha256 the test's PyPI gives the file of that name: of
// its bytes when it serves them, and else of its name.
func digest(name string) string {
	data := []byte(name)
	if strings.HasSuffix(name, ".tar.gz") {
		data = sdist(name)
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// filesTo sends each request for https://files.example/<name>, where the
// test's PyPI says its files are, to srv's /files/<name>.
type filesTo struct {
	srv  *httptest.Server
	next http.RoundTripper
}

func (f filesTo) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "files.example" {
		r = r.Clone(r.Context())
		u := *r.URL
		u.Scheme, u.Host, u.Path = "https", strings.TrimPrefix(f.srv.URL, "https://"), "/files"+u.Path
		r.URL, r.Host = &u, u.Host
	}
	return f.next.RoundTrip(r)
}

// servers stands in for GitHub and PyPI, on one server that speaks TLS,
// with each release in yanked yanked on PyPI, for broken metadata. It
// returns the sources and the server's URL.
func servers(t *testing.T, yanked ...string) (src *pins.Sources, base string) {
	t.Helper()
	release := func(files ...string) []map[string]any {
		out := make([]map[string]any, 0, len(files))
		for _, f := range files {
			kind := "bdist_wheel"
			if strings.HasSuffix(f, ".tar.gz") {
				kind = "sdist"
			}
			pulled := slices.ContainsFunc(yanked, func(r string) bool { return strings.HasPrefix(f, r+"-") })
			out = append(out, map[string]any{
				"filename": f, "packagetype": kind, "url": "https://files.example/" + f,
				"digests": map[string]string{"sha256": digest(f)},
				"yanked":  pulled, "yanked_reason": map[bool]any{true: "broken metadata", false: nil}[pulled],
			})
		}
		return out
	}
	// What a release requires, as PyPI's info.requires_dist gives it: six
	// bounds pins.txt's cryptography from above, on the image's Python,
	// and asks for more only of an extra
	requires := map[string][]string{
		"/pypi/six/1.17.0/json": {`cryptography<51,>=40; python_version >= "3.10"`, `cryptography<50; extra == "old"`},
		// outer's extra x asks for inner's extra y, which asks for deep
		"/pypi/outer/1.0/json": {`inner[y]>=1; extra == "x"`},
		"/pypi/inner/1.0/json": {`deep>=2; extra == "y"`, `other; extra == "z"`},
		// requests asks for PySocks only of its socks extra
		"/pypi/requests/2.32.5/json": {`PySocks!=1.5.7,>=1.5.6; extra == "socks"`, `chardet<6,>=3.0.2; extra == "use-chardet-on-py3"`},
	}
	pypi := map[string][]map[string]any{
		"/pypi/six/1.17.0/json":          release("six-1.17.0-py2.py3-none-any.whl", "six-1.17.0.tar.gz"),
		"/pypi/ujson/6.0.0/json":         release("ujson-6.0.0-cp315-cp315-manylinux_2_17_x86_64.manylinux2014_x86_64.whl", "ujson-6.0.0.tar.gz"),
		"/pypi/cryptography/50.0.2/json": release("cryptography-50.0.2-cp311-abi3-manylinux_2_34_x86_64.whl", "cryptography-50.0.2.tar.gz"),
		"/pypi/setuptools/82.0.1/json":   release("setuptools-82.0.1-py3-none-any.whl", "setuptools-82.0.1.tar.gz"),
		"/pypi/setuptools/80.9.0/json":   release("setuptools-80.9.0-py3-none-any.whl", "setuptools-80.9.0.tar.gz"),
		"/pypi/setuptools/83.0.0/json":   release("setuptools-83.0.0-py3-none-any.whl", "setuptools-83.0.0.tar.gz"),
		"/pypi/pillow/13.0.0/json":       release("pillow-13.0.0-cp315-cp315-manylinux_2_27_x86_64.manylinux_2_28_x86_64.whl", "pillow-13.0.0.tar.gz"),
		"/pypi/psycopg2/2.9.13/json":     release("psycopg2-2.9.13.tar.gz"),
		"/pypi/opencv-python-headless/4.13.0.92/json": release("opencv_python_headless-4.13.0.92-cp37-abi3-manylinux_2_28_x86_64.whl",
			"opencv-python-headless-4.13.0.92.tar.gz"),
		"/pypi/requests/2.32.5/json": release("requests-2.32.5-py3-none-any.whl"),
		"/pypi/pysocks/1.7.1/json":   release("PySocks-1.7.1-py3-none-any.whl"),
		"/pypi/outer/1.0/json":       release("outer-1.0-py3-none-any.whl"),
		"/pypi/inner/1.0/json":       release("inner-1.0-py3-none-any.whl"),
		"/pypi/deep/2.0/json":        release("deep-2.0-py3-none-any.whl"),
		"/pypi/maturin/1.14.1/json":  release("maturin-1.14.1-py3-none-any.whl"),
		"/pypi/cffi/2.1.1/json":      release("cffi-2.1.1-py3-none-any.whl"),
	}
	// Each wheel's METADATA, as PyPI serves it beside the wheel
	metadata := map[string][]byte{}
	for _, files := range pypi {
		for _, f := range files {
			if name, ok := f["filename"].(string); ok && strings.HasSuffix(name, ".whl") {
				dist, _, _ := strings.Cut(name, "-")
				metadata["/files/"+name+".metadata"] = []byte("Metadata-Version: 2.4\nName: " + dist + "\nLicense-Expression: MIT\n")
			}
		}
	}
	integrity := sha512.Sum512([]byte(driverTarball))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/dgtlmoon/changedetection.io/"+upstreamCommit+"/Dockerfile":
			_, _ = w.Write([]byte("RUN uv pip install --target=/dependencies playwright~=1.56.0\n" +
				"RUN uv pip install --target=/dependencies \"opencv-python-headless>=4.8.0.76\"\n"))
		case r.URL.Path == "/microsoft/playwright-python/"+playwrightCommit+"/setup.py":
			_, _ = w.Write([]byte("driver_version = \"1.56.1\"\n"))
		case r.URL.Path == "/microsoft/playwright-python/"+playwrightCommit+"/pyproject.toml":
			_, _ = w.Write([]byte("[build-system]\nrequires = [\"setuptools==82.0.1\"]\n\n[project]\nname = \"playwright\"\nlicense = \"Apache-2.0\"\ndependencies = []\n"))
		case r.URL.Path == "/npm/playwright-core/1.56.1":
			_ = json.NewEncoder(w).Encode(map[string]any{"dist": map[string]string{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(integrity[:])}})
		case r.URL.Path == upstreamPath:
			_, _ = w.Write([]byte(requirements))
		case r.URL.Path == optionsPath:
			_, _ = w.Write([]byte(optionsRequirements))
		case metadata[r.URL.Path] != nil:
			_, _ = w.Write(metadata[r.URL.Path])
		case r.URL.Path == "/crates/libc/libc-0.2.180.crate":
			_, _ = w.Write(libcCrate)
		case sdists[strings.TrimPrefix(r.URL.Path, "/files/")] != nil:
			_, _ = w.Write(sdists[strings.TrimPrefix(r.URL.Path, "/files/")])
		case strings.HasPrefix(r.URL.Path, "/files/") && strings.HasSuffix(r.URL.Path, ".tar.gz"):
			_, _ = w.Write(plainSdist)
		case r.URL.Path == "/pypi/setuptools/json":
			// setuptools' releases, each uploaded long enough ago
			old := time.Now().Add(-30 * 24 * time.Hour).Format(time.RFC3339)
			_ = json.NewEncoder(w).Encode(map[string]any{"releases": map[string]any{
				"82.0.1": []map[string]any{{"upload_time_iso_8601": old, "yanked": false}},
				"83.0.0": []map[string]any{{"upload_time_iso_8601": old, "yanked": false}},
			}})
		case pypi[r.URL.Path] != nil:
			_ = json.NewEncoder(w).Encode(map[string]any{"urls": pypi[r.URL.Path], "info": map[string]any{"requires_dist": requires[r.URL.Path]}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: filesTo{srv: srv, next: srv.Client().Transport}}
	return &pins.Sources{
		PyPI: &pins.PyPI{Base: srv.URL, Client: client}, Client: client, GitHub: srv.URL, NPM: srv.URL + "/npm",
		Crates: &pins.CratesIO{Base: srv.URL + "/crates", Client: client},
	}, srv.URL
}

// repo writes a repository holding the Containerfile, pins.txt, and
// requirements.in as in, or none when in is empty.
func repo(t *testing.T, in string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "python"), 0o750); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"Containerfile": containerfile, "python/pins.txt": pinsTxt}
	if in != "" {
		files["python/requirements.in"] = in
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name))) //nolint:gosec // G304: the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// runIn runs the command in dir, and returns its exit code, stdout and
// stderr.
func runIn(t *testing.T, src *pins.Sources, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	code = run(t.Context(), append([]string{"-C", dir}, args...), src, &out, &errs)
	return code, out.String(), errs.String()
}

// checkLocks holds the files generate wrote in dir to the requirements
// above, merged with pinsTxt.
func checkLocks(t *testing.T, dir string) {
	t.Helper()
	lock := read(t, dir, "python/requirements.lock")
	for _, want := range []string{"--no-binary cryptography,opencv-python-headless,ujson\n", "six==1.17.0 \\\n", "cryptography==50.0.2 \\\n", "ujson==6.0.0 \\\n"} {
		if !strings.Contains(lock, want) {
			t.Errorf("requirements.lock =\n%s\nwant it to hold %q", lock, want)
		}
	}
	if strings.Contains(lock, "pywin32") || strings.Contains(lock, "setuptools") {
		t.Errorf("requirements.lock =\n%s\nwant no Windows package and no build backend", lock)
	}
	if b := read(t, dir, "python/build.lock"); !strings.Contains(b, "setuptools==82.0.1 \\\n") {
		t.Errorf("build.lock =\n%s\nwant setuptools 82.0.1", b)
	}
	// Every file either lock lets pip take, by its sha256 and URL, and no other
	files := read(t, dir, "python/files.txt")
	for _, f := range []string{
		"six-1.17.0-py2.py3-none-any.whl", "ujson-6.0.0.tar.gz", "cryptography-50.0.2.tar.gz",
		"opencv-python-headless-4.13.0.92.tar.gz", "setuptools-82.0.1-py3-none-any.whl",
	} {
		if want := digest(f) + " https://files.example/" + f + "\n"; !strings.Contains(files, want) {
			t.Errorf("files.txt =\n%s\nwant it to hold %q", files, want)
		}
	}
	if n := strings.Count(files, " https://"); n != 5 {
		t.Errorf("files.txt names %d files, want the 5 the locks take", n)
	}
	bounds := read(t, dir, "python/renovate-bounds.json")
	for _, want := range []string{
		`"description": "cryptography: upstream asks for >=3.0; six 1.17.0 requires <51,>=40."`,
		`"matchPackageNames": [` + "\n" + `        "cryptography"`,
		`"allowedVersions": "<51,>=3.0,>=40"`,
		`"matchDepNames": [` + "\n" + `        "microsoft/playwright-python"`,
		`"allowedVersions": "/^v?1\\.56\\.[0-9]+$/"`,
		`"description": "setuptools: opencv-python-headless 4.13.0.92's build requires <83; playwright 1.56.0's build requires ==82.0.1; ujson 6.0.0's build requires >=80."`,
		`"allowedVersions": "<83,==82.0.1,>=80"`,
	} {
		if !strings.Contains(bounds, want) {
			t.Errorf("renovate-bounds.json =\n%s\nwant it to hold %s", bounds, want)
		}
	}
	if n := strings.Count(bounds, `"allowedVersions"`); n != 3 {
		t.Errorf("renovate-bounds.json holds %d rules; want cryptography's, build.lock's setuptools' and playwright-python's tags'", n)
	}
	if got := read(t, dir, "Containerfile"); got != containerfile {
		t.Error("the Containerfile changed, which the tool only reads")
	}
}

// TestCheckMode is requirements.in holding the app's own requirements.
func TestCheckMode(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)

	// Nothing generated yet: stale
	if code, out, _ := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(out, "+++ python/requirements.lock") {
		t.Errorf("-check before any lock = %d, %q; want 1 and a diff creating the lock", code, out)
	}
	if code, out, errs := runIn(t, src, dir); code != 0 || strings.Contains(out, "Containerfile") {
		t.Fatalf("generate = %d, %q; stderr: %s; want 0, and the Containerfile not written", code, out, errs)
	}
	checkLocks(t, dir)
	if lock := read(t, dir, "python/requirements.lock"); !strings.Contains(lock, "from python/requirements.in\n# and python/pins.txt") {
		t.Errorf("requirements.lock =\n%s\nwant its header to name requirements.in", lock)
	}

	// Current: nothing to say
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check when current = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}

	// A lock edited by hand is stale, and -check writes nothing
	lock := read(t, dir, "python/requirements.lock")
	stale := strings.Replace(lock, "six==1.17.0", "six==1.16.0", 1)
	if err := os.WriteFile(filepath.Join(dir, "python", "requirements.lock"), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runIn(t, src, dir, "-check")
	if code != 1 || !strings.Contains(out, "--- python/requirements.lock") || !strings.Contains(out, "-six==1.16.0 \\") || !strings.Contains(out, "+six==1.17.0 \\") {
		t.Errorf("-check of a stale lock = %d,\n%s\nwant 1 and a unified diff of the change", code, out)
	}
	if got := read(t, dir, "python/requirements.lock"); got != stale {
		t.Error("-check rewrote the lock")
	}

	// So are bounds edited by hand
	if err := os.WriteFile(filepath.Join(dir, "python", "requirements.lock"), []byte(lock), 0o600); err != nil {
		t.Fatal(err)
	}
	bounds := read(t, dir, "python/renovate-bounds.json")
	loosened := strings.Replace(bounds, `"<51,>=3.0,>=40"`, `">=3.0"`, 1)
	if err := os.WriteFile(filepath.Join(dir, "python", "renovate-bounds.json"), []byte(loosened), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runIn(t, src, dir, "-check")
	if code != 1 || !strings.Contains(out, "--- python/renovate-bounds.json") || !strings.Contains(out, `+      "allowedVersions": "<51,>=3.0,>=40"`) {
		t.Errorf("-check of loosened bounds = %d,\n%s\nwant 1 and a diff restoring them", code, out)
	}
}

// TestIncludedRequirements is requirements.in naming the upstream's own
// requirements.txt, at the commit the Containerfile pins, by an ARG.
func TestIncludedRequirements(t *testing.T) {
	t.Parallel()
	src, base := servers(t)
	dir := repo(t, "# The upstream's own list, at the commit it is built from\n-r "+base+"/owner/app/${APP_COMMIT}/requirements.txt\n")
	if code, _, errs := runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	checkLocks(t, dir)
	if lock := read(t, dir, "python/requirements.lock"); !strings.Contains(lock, base+upstreamPath) {
		t.Errorf("requirements.lock =\n%s\nwant its header to name %s", lock, base+upstreamPath)
	}
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check when current = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}
}

// TestRequirementsRefused is each requirements.in the tool will not read:
// it fails, naming why, and writes nothing.
func TestRequirementsRefused(t *testing.T) {
	t.Parallel()
	src, base := servers(t)
	include := "-r " + base + "/owner/app/${APP_COMMIT}/requirements.txt\n"
	for _, tt := range []struct{ name, in, want string }{
		{"missing", "", "python/requirements.in"},
		{"http", "-r http://example.com/" + commit + "/requirements.txt\n", "https"},
		{"no-commit", "-r " + base + "/owner/app/main/requirements.txt\n", "commit"},
		{"undefined-arg", "-r " + base + "/owner/app/${APP_REF}/requirements.txt\n", "APP_REF"},
		{"two-includes", include + include, "one -r line"},
		{"not-served", "-r " + base + "/owner/app/${APP_COMMIT}/other.txt\n", "404"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, tt.in)
			if code, _, errs := runIn(t, src, dir); code != 1 || !strings.Contains(errs, tt.want) {
				t.Errorf("generate = %d, stderr %q; want 1, naming %q", code, errs, tt.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "python", "requirements.lock")); err == nil {
				t.Error("a lock was written")
			}
		})
	}
}

// TestRequirementsInMixed is requirements.in naming the upstream's own
// requirements.txt by its -r line, with a requirement of its own beside it,
// as one may name psycopg2 for upstream's psycopg2-binary. The lock holds
// both, under a header naming both. A package both name, or a second -r
// line, is refused.
func TestRequirementsInMixed(t *testing.T) {
	t.Parallel()
	src, base := servers(t)
	include := "-r " + base + "/owner/other/${APP_COMMIT}/requirements.txt\n"
	in := "# The upstream's own list, at the commit it is built from\n" + include +
		"# psycopg2, built against the image's libpq, for upstream's psycopg2-binary\npsycopg2>=2.9.5\n"
	dir := repo(t, in)
	mixedPins := `# upstream leaves it unpinned: setuptools
setuptools==82.0.1

# upstream leaves it unpinned: Pillow>=9.0.0
Pillow==13.0.0

# upstream leaves it unpinned: psycopg2>=2.9.5
psycopg2==2.9.13

# builds playwright alone, as its pyproject.toml asks
setuptools==82.0.1
` + opencvPin
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(mixedPins), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runIn(t, src, dir)
	if code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	lock := read(t, dir, "python/requirements.lock")
	for _, want := range []string{
		"from python/requirements.in\n# and the requirements it names, " + base + optionsPath + ",\n",
		"--no-binary opencv-python-headless,pillow,psycopg2\n",
		"setuptools==82.0.1 \\\n",
		"# pins.txt: upstream leaves it unpinned (>=9.0.0); upstream's --only-binary=Pillow is dropped; built from source\npillow==13.0.0 \\\n",
		"# pins.txt: upstream leaves it unpinned (>=2.9.5); built from source\npsycopg2==2.9.13 \\\n",
	} {
		if !strings.Contains(lock, want) {
			t.Errorf("requirements.lock =\n%s\nwant it to hold %q", lock, want)
		}
	}
	if strings.Contains(lock, "pywin32") {
		t.Errorf("requirements.lock =\n%s\nwant no Windows package", lock)
	}
	if want := "note: " + base + optionsPath + " line 2: Pillow's --only-binary=Pillow is dropped"; !strings.Contains(errs, want) {
		t.Errorf("stderr = %q; want a note holding %q", errs, want)
	}
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check when current = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}

	for _, tt := range []struct{ name, in, want string }{
		{"both-name-it", include + "Pillow>=10\n", "python/requirements.in line 2 asks for Pillow, which " + base + optionsPath + " asks for too"},
		{"two-includes", include + include + "psycopg2>=2.9.5\n", "one -r line"},
		{"own-line-option", include + "psycopg2>=2.9.5 --hash=sha256:0000\n", "python/requirements.in: line 2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, tt.in)
			if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(mixedPins), 0o600); err != nil {
				t.Fatal(err)
			}
			if code, _, errs := runIn(t, src, dir); code != 1 || !strings.Contains(errs, tt.want) {
				t.Errorf("generate = %d, stderr %q; want 1, naming %q", code, errs, tt.want)
			}
		})
	}
}

// TestYankedUpstreamPin is a release the requirements pin with == that
// PyPI has since yanked: pip still installs it, so the tool keeps it, says
// so in the lock and in a note, and exits 0. One pins.txt names is refused.
func TestYankedUpstreamPin(t *testing.T) {
	t.Parallel()
	src, _ := servers(t, "six")
	dir := repo(t, requirements)
	code, _, errs := runIn(t, src, dir)
	if code != 0 {
		t.Fatalf("run() = %d, stderr %q; want 0", code, errs)
	}
	if !strings.Contains(errs, "note: six 1.17.0") || !strings.Contains(errs, "yanked") || !strings.Contains(errs, "broken metadata") {
		t.Errorf("stderr = %q; want a note naming six 1.17.0, yanked, and PyPI's reason", errs)
	}
	if lock := read(t, dir, "python/requirements.lock"); !strings.Contains(lock, "# pinned by upstream; yanked on PyPI: broken metadata\nsix==1.17.0 \\\n") {
		t.Errorf("requirements.lock =\n%s\nwant six's comment to say it is yanked, and why", lock)
	}

	src, _ = servers(t, "cryptography")
	if code, _, errs = runIn(t, src, repo(t, requirements)); code != 1 || !strings.Contains(errs, "cryptography 50.0.2 is yanked") {
		t.Errorf("run() with pins.txt's cryptography yanked = %d, stderr %q; want 1, naming it", code, errs)
	}
}

// TestUpstreamListFollowed has upstream's list move under pins.txt:
// -check fails, saying what changed and that the run without it writes
// pins.txt, and writes nothing; the run without -check writes pins.txt to
// follow the list, and the locks from it, which -check then takes.
func TestUpstreamListFollowed(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	if code, _, errs := runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	moved := strings.Replace(requirements, "cryptography>=3.0", "cryptography>=40.0", 1)
	if err := os.WriteFile(filepath.Join(dir, "python", "requirements.in"), []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runIn(t, src, dir, "-check")
	if code != 1 || !strings.Contains(errs, `upstream now asks for cryptography>=40.0`) || !strings.Contains(errs, "writes pins.txt to follow upstream's list") {
		t.Errorf("-check behind upstream's list = %d, stderr %q; want 1, naming the change and the run that writes it", code, errs)
	}
	if got := read(t, dir, "python/pins.txt"); got != pinsTxt {
		t.Error("-check rewrote pins.txt")
	}
	code, out, errs := runIn(t, src, dir)
	if code != 0 || !strings.Contains(out, "wrote python/pins.txt") || !strings.Contains(errs, "cryptography 50.0.2 still meets it") {
		t.Fatalf("generate behind upstream's list = %d, %q; stderr: %s; want 0, pins.txt written, and a note", code, out, errs)
	}
	if got, want := read(t, dir, "python/pins.txt"), strings.Replace(pinsTxt, "cryptography>=3.0", "cryptography>=40.0", 1); got != want {
		t.Errorf("pins.txt =\n%s\nwant\n%s", got, want)
	}
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check once followed = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}
}

// TestCheckStaleHash has -check fail on a Containerfile whose
// playwright-core checksum is not npm's for the driver playwright-python's
// setup.py names, with a diff restoring it, and write nothing; generating
// then writes it.
func TestCheckStaleHash(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	if code, _, errs := runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	stale := strings.Replace(containerfile, "PLAYWRIGHT_CORE_SHA512="+driverSum(), "PLAYWRIGHT_CORE_SHA512="+strings.Repeat("0", 128), 1)
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runIn(t, src, dir, "-check")
	if code != 1 || !strings.Contains(out, "--- Containerfile") || !strings.Contains(out, "+ARG PLAYWRIGHT_CORE_SHA512="+driverSum()) {
		t.Errorf("-check of a stale checksum = %d,\n%s\nwant 1 and a diff restoring it", code, out)
	}
	if got := read(t, dir, "Containerfile"); got != stale {
		t.Error("-check rewrote the Containerfile")
	}
	if code, out, errs := runIn(t, src, dir); code != 0 || !strings.Contains(out, "wrote Containerfile") {
		t.Fatalf("generate = %d, %q; stderr: %s; want 0 and the Containerfile written", code, out, errs)
	}
	if got := read(t, dir, "Containerfile"); got != containerfile {
		t.Errorf("Containerfile =\n%s\nwant\n%s", got, containerfile)
	}
}

// TestArchesDiffer refuses requirements that ask for one thing on x86_64
// and another on aarch64: the image takes one lock for both.
func TestArchesDiffer(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements+"pyyaml==6.0.3; platform_machine == 'x86_64'\n")
	if code, _, errs := runIn(t, src, dir); code != 1 || !strings.Contains(errs, "x86_64") || !strings.Contains(errs, "aarch64") {
		t.Errorf("generate = %d, stderr %q; want 1, naming both architectures", code, errs)
	}
}

// TestExtrasNamed is a requirement with an extra, requests[socks]: pip
// check reads no extra, so the tool refuses a lock without what the extra
// asks for, naming it and the line to add, and bounds it once pinned.
func TestExtrasNamed(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements+"requests[socks]==2.32.5\n")
	code, _, errs := runIn(t, src, dir)
	if code != 1 || !strings.Contains(errs, "requests[socks]") || !strings.Contains(errs, "PySocks") {
		t.Errorf("generate without PySocks = %d, stderr %q; want 1, naming requests[socks] and PySocks", code, errs)
	}
	withSocks := pinsTxt + "\n# needed by requests[socks]\nPySocks==1.7.1\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(withSocks), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs = runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	if lock := read(t, dir, "python/requirements.lock"); !strings.Contains(lock, "pysocks==1.7.1 \\\n") || !strings.Contains(lock, "requests==2.32.5 \\\n") {
		t.Errorf("requirements.lock =\n%s\nwant requests and PySocks", lock)
	}
	if bounds := read(t, dir, "python/renovate-bounds.json"); !strings.Contains(bounds, `"description": "PySocks: requests 2.32.5 requires !=1.5.7,>=1.5.6."`) {
		t.Errorf("renovate-bounds.json =\n%s\nwant PySocks bounded by requests[socks]", bounds)
	}
}

// TestNestedExtras follows an extra into the extras it asks of another
// package: outer[x] asks for inner[y], which asks for deep, so a lock
// without deep is refused, naming it and inner[y].
func TestNestedExtras(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements+"outer[x]==1.0\n")
	withInner := pinsTxt + "\n# needed by outer[x]\ninner==1.0\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(withInner), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runIn(t, src, dir)
	if code != 1 || !strings.Contains(errs, "inner[y]") || !strings.Contains(errs, "deep") || strings.Contains(errs, "other") {
		t.Errorf("generate without deep = %d, stderr %q; want 1, naming inner[y] and deep, and nothing of an extra no one asks for", code, errs)
	}
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(withInner+"\n# needed by inner[y]\ndeep==2.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs = runIn(t, src, dir); code != 0 {
		t.Errorf("generate with deep = %d; stderr: %s", code, errs)
	}
}

func TestUsage(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"extra"}, &pins.Sources{}, &stdout, &stderr); code != 2 {
		t.Errorf("run(extra) = %d, want 2", code)
	}
}

// TestTyFollowsPython checks ty.toml's python-version is the
// Containerfile's Python, held by -check and written with the locks, so
// the pull request that brings a new DHI Python minor moves it too; and a
// repository with no ty.toml, as an app with no Python of its own, gets
// none.
func TestTyFollowsPython(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	if code, out, errs := runIn(t, src, dir); code != 0 || strings.Contains(out, "ty.toml") {
		t.Fatalf("generate with no ty.toml = %d, %q; stderr: %s; want 0, and no ty.toml", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "ty.toml")); err == nil {
		t.Error("generate wrote a ty.toml where there was none")
	}
	const ty = "[environment]\npython-version = \"3.14\"\n\n[terminal]\nerror-on-warning = true\n"
	if err := os.WriteFile(filepath.Join(dir, "ty.toml"), []byte(ty), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(out, "--- ty.toml") || !strings.Contains(out, `+python-version = "3.15"`) {
		t.Errorf("-check of ty.toml on 3.14 = %d,\n%s\nwant 1 and a diff moving it to the Containerfile's 3.15", code, out)
	}
	if code, out, errs := runIn(t, src, dir); code != 0 || !strings.Contains(out, "wrote ty.toml") {
		t.Fatalf("generate = %d, %q; stderr: %s; want 0, and ty.toml written", code, out, errs)
	}
	if got, want := read(t, dir, "ty.toml"), strings.Replace(ty, "3.14", "3.15", 1); got != want {
		t.Errorf("ty.toml = %q, want %q", got, want)
	}

	// ruff.toml's target-version follows the same Python
	const ruff = "target-version = \"py314\"\nline-length = 120\n"
	if err := os.WriteFile(filepath.Join(dir, "ruff.toml"), []byte(ruff), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(out, `+target-version = "py315"`) {
		t.Errorf("-check of ruff.toml on py314 = %d,\n%s\nwant 1 and a diff moving it to py315", code, out)
	}
}

// TestScopedLocks is pins.txt pinning a backend for one package's build
// alone, beside build.lock's, and a package the image runs pinned again
// as a build backend: each scope gets a lock of its own, files.txt names
// each file once, -check holds the new lock, and a lock no pin is for, or
// a scope the lock does not build from source, is refused.
func TestScopedLocks(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	scoped := pinsTxt + "\n# builds ujson alone, which asks for this setuptools exactly\nsetuptools==80.9.0\n" +
		"\n# builds ujson from source, for its own tests\nsix==1.17.0\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(scoped), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	lock := read(t, dir, "python/build-ujson.lock")
	if !strings.Contains(lock, "setuptools==80.9.0 \\\n") || strings.Contains(lock, "82.0.1") || !strings.Contains(lock, "ujson's build alone") {
		t.Errorf("build-ujson.lock =\n%s\nwant setuptools 80.9.0 alone, for ujson's build", lock)
	}
	if b := read(t, dir, "python/build.lock"); !strings.Contains(b, "setuptools==82.0.1 \\\n") || !strings.Contains(b, "six==1.17.0 \\\n") {
		t.Errorf("build.lock =\n%s\nwant setuptools 82.0.1 and six", b)
	}
	files := read(t, dir, "python/files.txt")
	if n := strings.Count(files, "/six-1.17.0-py2.py3-none-any.whl\n"); n != 1 {
		t.Errorf("files.txt names six's wheel %d times, want once:\n%s", n, files)
	}
	if !strings.Contains(files, "/setuptools-80.9.0-py3-none-any.whl\n") {
		t.Errorf("files.txt =\n%s\nwant ujson's setuptools", files)
	}
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check when current = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}
	edited := strings.Replace(lock, "80.9.0", "80.9.1", 1)
	if err := os.WriteFile(filepath.Join(dir, "python", "build-ujson.lock"), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(out, "--- python/build-ujson.lock") {
		t.Errorf("-check of a stale build-ujson.lock = %d,\n%s\nwant 1 and its diff", code, out)
	}

	// A lock for a package nothing pins for any more
	if err := os.WriteFile(filepath.Join(dir, "python", "build-old.lock"), []byte("# old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(errs, "python/build-old.lock") {
		t.Errorf("-check with a stray build-old.lock = %d, %q; want 1, naming it", code, errs)
	}
	if err := os.Remove(filepath.Join(dir, "python", "build-old.lock")); err != nil {
		t.Fatal(err)
	}

	// six comes from its wheel: no build of its own to pin for
	wheel := pinsTxt + "\n# builds six alone\nsetuptools==80.9.0\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(wheel), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(errs, "builds no six from source") {
		t.Errorf("-check with a scope the lock takes a wheel of = %d, %q; want 1, naming six", code, errs)
	}
}

// TestPlaywrightBackendsFollow is a playwright-python commit whose
// pyproject.toml asks for another build backend version: generate moves
// pins.txt's pin for Playwright's build alone, and -check reports it.
func TestPlaywrightBackendsFollow(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	old := pinsTxt + "\n# builds playwright alone, as its pyproject.toml asks\nsetuptools==80.9.0\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(out, "+setuptools==82.0.1") || !strings.Contains(out, "--- python/pins.txt") {
		t.Errorf("-check = %d,\n%s\nwant 1, and pins.txt moving Playwright's setuptools to 82.0.1", code, out)
	}
	if code, _, errs := runIn(t, src, dir); code != 0 {
		t.Fatalf("generate = %d; stderr: %s", code, errs)
	}
	if got := read(t, dir, "python/pins.txt"); !strings.HasSuffix(got, "# builds playwright alone, as its pyproject.toml asks\nsetuptools==82.0.1\n") {
		t.Errorf("pins.txt =\n%s\nwant Playwright's setuptools at 82.0.1", got)
	}
	if lock := read(t, dir, "python/build-playwright.lock"); !strings.Contains(lock, "setuptools==82.0.1 \\\n") {
		t.Errorf("build-playwright.lock =\n%s\nwant setuptools 82.0.1", lock)
	}
}

// TestScopedBackendsFollow is a package built alone whose source release
// asks for a backend with ==: generate sets pins.txt's pin for that build
// to it, and -check reports the move; a backend the release asks for that
// its venv has nothing for is refused, naming the line to add.
func TestScopedBackendsFollow(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	old := pinsTxt + "\n# builds cryptography alone, which asks for this maturin exactly\nmaturin==1.0\n" +
		"\n# builds cryptography alone, for its own build\ncffi==2.1.1\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	src.PyPI.Delays = nil
	code, out, errs := runIn(t, src, dir, "-check")
	if code != 1 || !strings.Contains(out, "+maturin==1.14.1") || !strings.Contains(out, "--- python/pins.txt") {
		t.Errorf("-check = %d,\n%s\n%s\nwant 1, and pins.txt moving cryptography's maturin to 1.14.1", code, out, errs)
	}

	// cffi>=2.0 has no pin in cryptography's venv
	missing := pinsTxt + "\n# builds cryptography alone, which asks for this maturin exactly\nmaturin==1.14.1\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(missing), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(errs, "cffi>=2.0") || !strings.Contains(errs, "# builds cryptography alone") {
		t.Errorf("-check with no cffi for cryptography's build = %d, %q; want 1, naming cffi and the comment to pin it under", code, errs)
	}
}

// TestBuildNotesNameSourceBuilds refuses a build.lock pin whose comment
// says it builds a package the lock takes a wheel of, or does not hold:
// a pin left behind when the package it built stopped being built.
func TestBuildNotesNameSourceBuilds(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	for _, tt := range []struct{ name, note, want string }{
		{"wheel", "builds six and ujson from source", "six"},
		{"absent", "builds cryptography, gone and ujson from source, for its tests", "gone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := repo(t, requirements)
			text := strings.Replace(pinsTxt, "# builds cryptography and ujson from source", "# "+tt.note, 1)
			if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			if code, _, errs := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(errs, "builds no "+tt.want+" from source") {
				t.Errorf("-check with %q = %d, %q; want 1, naming %s", tt.note, code, errs, tt.want)
			}
		})
	}
}

// TestScopedLockInstalled refuses a lock for a build alone that the
// Containerfile does not name, so installs in no build stage.
func TestScopedLockInstalled(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	scoped := pinsTxt + "\n# builds ujson alone, which asks for this setuptools exactly\nsetuptools==80.9.0\n"
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(scoped), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := strings.Replace(containerfile, "COPY python/build-ujson.lock /src/python/\n", "", 1)
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte(cf), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runIn(t, src, dir, "-check"); code != 1 || !strings.Contains(errs, "python/build-ujson.lock") || !strings.Contains(errs, "Containerfile") {
		t.Errorf("-check with build-ujson.lock in no build stage = %d, %q; want 1, naming it", code, errs)
	}
}

// TestSourceBuildFollows is a package built from source whose release asks
// for a setuptools build.lock's is not: generate moves pins.txt's build
// setuptools into what it asks, in the same run, and writes build.lock
// from it, so the pull request that moves the package carries the move.
func TestSourceBuildFollows(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	src.PyPI.Delays = []time.Duration{}
	dir := repo(t, requirements)
	moved := strings.Replace(pinsTxt, "setuptools==82.0.1", "setuptools==83.0.0", 1)
	if err := os.WriteFile(filepath.Join(dir, "python", "pins.txt"), []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runIn(t, src, dir)
	if code != 0 || !strings.Contains(errs, "opencv-python-headless 4.13.0.92's build requires setuptools<83") {
		t.Fatalf("generate = %d; stderr: %s; want 0, and a note naming OpenCV's setuptools<83", code, errs)
	}
	if got := read(t, dir, "python/pins.txt"); got != pinsTxt {
		t.Errorf("pins.txt =\n%s\nwant build.lock's setuptools moved back to 82.0.1", got)
	}
	checkLocks(t, dir)
}

// TestLicencesFollow is a repository with build/licences.json: generate
// writes the Containerfile's LICENSES from the table's own and other
// terms, each package's metadata and the licence of the crate
// cryptography's extension compiles in, from crates.io, takes out the entry of a package the
// image no longer ships, and -check then holds both.
func TestLicencesFollow(t *testing.T) {
	t.Parallel()
	src, _ := servers(t)
	dir := repo(t, requirements)
	cf := strings.Replace(containerfile, "FROM ${RUNTIME_IMAGE}\n", "FROM ${RUNTIME_IMAGE}\nARG LICENSES=\"MIT\"\n", 1)
	table := "{\n  \"own\": {\n    \"this repository\": \"BSD-2-Clause\"\n  },\n  \"python\": {\n    \"gone\": {\n" +
		"      \"metadata\": \"License: ISC; Classifiers: \",\n      \"spdx\": \"ISC\"\n    }\n  },\n  \"other\": [\n    \"Zlib\"\n  ]\n}\n"
	if err := os.Mkdir(filepath.Join(dir, "build"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"Containerfile": cf, "build/licences.json": table} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, _, errs := runIn(t, src, dir)
	if code != 0 || !strings.Contains(errs, "no longer ships gone") {
		t.Fatalf("generate = %d; stderr: %s; want 0, and a note that gone's entry is taken out", code, errs)
	}
	if got, want := read(t, dir, "Containerfile"), strings.Replace(cf, `"MIT"`, `"BSD-2-Clause AND Apache-2.0 AND MIT AND Zlib AND (Apache-2.0 OR MIT)"`, 1); got != want {
		t.Errorf("Containerfile =\n%s\nwant\n%s", got, want)
	}
	if got, want := read(t, dir, "build/licences.json"), "{\n  \"own\": {\n    \"this repository\": \"BSD-2-Clause\"\n  },\n  \"python\": {},\n  \"other\": [\n    \"Zlib\"\n  ]\n}\n"; got != want {
		t.Errorf("build/licences.json =\n%s\nwant\n%s", got, want)
	}
	if code, out, errs := runIn(t, src, dir, "-check"); code != 0 || out != "" {
		t.Errorf("-check when current = %d, %q (stderr %q); want 0 and nothing", code, out, errs)
	}
}
