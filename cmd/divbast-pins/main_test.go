// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	stdlog "log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divbast/changedetection-oci-image/internal/pins"
)

// The commits the fixture's Containerfile builds: changedetection.io's and
// playwright-python's.
const (
	commit           = "e193e7d75c28651065bac40070994009e6d26f0e"
	playwrightCommit = "75ceca04b7f4b29c1c026130696568fca68c9e88"
)

// driverTarball stands for npm's playwright-core tarball, whose sha512 the
// registry gives as its dist.integrity.
const driverTarball = "playwright-core-1.56.1.tgz"

// driverSum is driverTarball's sha512, in hex.
func driverSum() string {
	h := sha512.Sum512([]byte(driverTarball))
	return hex.EncodeToString(h[:])
}

// containerfile is the start of the image's Containerfile, as the tool
// reads it, with the driver's ARGs and PYTHON_FROM_SOURCE stale.
const containerfile = `ARG CHANGEDETECTION_VERSION=0.71.1
ARG CHANGEDETECTION_COMMIT=` + commit + `
ARG PLAYWRIGHT_VERSION=1.56.0
ARG PLAYWRIGHT_COMMIT=` + playwrightCommit + `
ARG PLAYWRIGHT_DRIVER_VERSION=1.55.0
ARG PLAYWRIGHT_CORE_SHA512=00
ARG RUNTIME_IMAGE=dhi.io/python:3.15.2-debian13@sha256:404f224b8cd786c97582f346b37ad4ad4db88adf50854a2806f491a5b9e5d23f
ARG PYTHON_FROM_SOURCE=
FROM dhi.io/python:3.15.2-debian13-dev@sha256:c4d84501e4a49ce54b2175597de6b5a79974fe4718f254587af336b5d3e96ba8 AS toolchain
FROM ${RUNTIME_IMAGE}
`

// upstream is changedetection.io's requirements.txt, as the fixture's
// GitHub serves it at the Containerfile's commit.
const upstream = "demo==1.0\njq~=1.13\nfrozen\nreader\n"

// dockerfile is the part of upstream's Dockerfile that installs Playwright
// and OpenCV beside its requirements.
const dockerfile = "RUN uv pip install playwright~=1.56.0\nRUN uv pip install \"opencv-python-headless>=4.8.0.76\"\n"

// playwrightProject is playwright-python's pyproject.toml at its commit.
const playwrightProject = `[build-system]
requires = ["setuptools==80.9.0", "setuptools-scm>=8"]

[project]
name = "playwright"
dependencies = ["pyee>=13,<14"]
`

// sources is python/sources.toml as the image's names upstream's
// requirements.txt, with BASE for the fixture's GitHub.
const sources = `requirements = ["BASE/dgtlmoon/changedetection.io/${CHANGEDETECTION_COMMIT}/requirements.txt"]
extra = []
leave_out = []
drop = [{ name = "nose", reason = "reader requires it and never imports it" }]
build = ["cython>=3.2.9", "setuptools-scm>=8"]
alone = [{ name = "jq", reason = "it asks for one Cython exactly" }]
wheels = []
`

// release is one file the fixture's package index serves.
type release struct {
	name, version, file string
	data                []byte
	// metadata is a wheel's METADATA, which PyPI serves beside it
	metadata string
}

// wheelFile is a wheel of name at version, tagged tags, requiring each of
// requires.
func wheelFile(t *testing.T, name, version, tags string, requires ...string) release {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	file := strings.ReplaceAll(name, "-", "_")
	info := file + "-" + version + ".dist-info/"
	var meta strings.Builder
	meta.WriteString("Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\nLicense-Expression: MIT\n")
	for _, r := range requires {
		meta.WriteString("Requires-Dist: " + r + "\n")
	}
	for path, text := range map[string]string{
		file + "/__init__.py": "",
		info + "METADATA":     meta.String(),
		info + "WHEEL":        "Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: " + tags + "\n",
		info + "RECORD":       "",
	} {
		w, err := z.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return release{name: name, version: version, file: file + "-" + version + "-" + tags + ".whl", data: buf.Bytes(), metadata: meta.String()}
}

// sdistFile is a source release of name at version whose pyproject.toml
// asks requires of its build.
func sdistFile(t *testing.T, name, version string, requires ...string) release {
	t.Helper()
	top := strings.ReplaceAll(name, "-", "_") + "-" + version
	quoted := make([]string, 0, len(requires))
	for _, r := range requires {
		quoted = append(quoted, `"`+r+`"`)
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for path, text := range map[string]string{
		top + "/PKG-INFO":       "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\nLicense-Expression: MIT\n",
		top + "/pyproject.toml": "[build-system]\nrequires = [" + strings.Join(quoted, ", ") + "]\n",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: path, Mode: 0o644, Size: int64(len(text))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return release{name: name, version: version, file: top + ".tar.gz", data: b.Bytes()}
}

// server is the fixture's GitHub, npm registry, PyPI JSON API and package
// index, on one TLS server: what upstream serves can change while a test
// runs, and a path in failing is answered 503 that many times first.
type server struct {
	mu       sync.Mutex
	upstream string
	failing  map[string]int
	files    map[string]release
	// compiledElsewhere names the releases PyPI's JSON API says ship a
	// compiled wheel for an older Python, which the index leaves out
	compiledElsewhere map[string]bool
}

func (s *server) set(upstream string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstream = upstream
}

func (s *server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := r.URL.Path
	if s.failing[p] > 0 {
		s.failing[p]--
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	sum := sha512.Sum512([]byte(driverTarball))
	switch {
	case p == "/dgtlmoon/changedetection.io/"+commit+"/requirements.txt":
		_, _ = w.Write([]byte(s.upstream))
	case p == "/dgtlmoon/changedetection.io/"+commit+"/Dockerfile":
		_, _ = w.Write([]byte(dockerfile))
	case p == "/microsoft/playwright-python/"+playwrightCommit+"/setup.py":
		_, _ = w.Write([]byte("driver_version = \"1.56.1\"\n"))
	case p == "/microsoft/playwright-python/"+playwrightCommit+"/pyproject.toml":
		_, _ = w.Write([]byte(playwrightProject))
	case p == "/npm/playwright-core/1.56.1":
		_ = json.NewEncoder(w).Encode(map[string]any{"dist": map[string]string{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}})
	case strings.HasPrefix(p, "/simple/"):
		s.simple(w, strings.Trim(strings.TrimPrefix(p, "/simple/"), "/"))
	case strings.HasPrefix(p, "/pypi/"):
		// /pypi/<name>/<version>/json
		parts := strings.Split(strings.TrimPrefix(p, "/pypi/"), "/")
		var urls []map[string]string
		for _, f := range s.files {
			if f.name == parts[0] && f.version == parts[1] {
				urls = append(urls, map[string]string{"filename": f.file})
			}
		}
		if s.compiledElsewhere[parts[0]] {
			urls = append(urls, map[string]string{"filename": parts[0] + "-" + parts[1] + "-cp314-cp314-manylinux_2_17_x86_64.whl"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"urls": urls})
	case strings.HasPrefix(p, "/files/"):
		name, metadata := strings.CutSuffix(strings.TrimPrefix(p, "/files/"), ".metadata")
		f, ok := s.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if metadata {
			_, _ = w.Write([]byte(f.metadata))
			return
		}
		_, _ = w.Write(f.data)
	default:
		http.NotFound(w, r)
	}
}

// simple answers PEP 691's JSON for a project, each file uploaded long
// ago, so pyproject.toml's exclude-newer takes it.
func (s *server) simple(w http.ResponseWriter, project string) {
	var files []map[string]any
	for _, f := range s.files {
		if pins.Normalize(f.name) != project {
			continue
		}
		h := sha256.Sum256(f.data)
		files = append(files, map[string]any{
			"filename": f.file, "url": "/files/" + f.file, "hashes": map[string]string{"sha256": hex.EncodeToString(h[:])},
			"upload-time": "2026-01-01T00:00:00Z",
		})
	}
	w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
	_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]string{"api-version": "1.1"}, "name": project, "files": files})
}

// fixture is a repository with the Containerfile above, python/sources.toml
// as given, with BASE for the server's URL, and ty.toml, served by a
// stand-in for every server the tool reads, and a uv that resolves from
// its index alone, with a cache of its own, never PyPI.
func fixture(t *testing.T, sourcesToml string) (up *pins.Upstream, dir string, srv *server, log *bytes.Buffer) {
	t.Helper()
	srv = &server{upstream: upstream, failing: map[string]int{}, files: map[string]release{}, compiledElsewhere: map[string]bool{"frozen": true}}
	for _, f := range []release{
		wheelFile(t, "demo", "1.0", "py3-none-any"),
		wheelFile(t, "demo", "2.0", "py3-none-any"),
		wheelFile(t, "jq", "1.13.0", "cp315-cp315-manylinux_2_28_x86_64"),
		wheelFile(t, "jq", "1.13.0", "cp315-cp315-manylinux_2_28_aarch64"),
		sdistFile(t, "jq", "1.13.0", "cython==3.2.3", "setuptools>=43"),
		wheelFile(t, "frozen", "1.8.0", "py3-none-any"),
		sdistFile(t, "frozen", "1.8.0", "setuptools>=47"),
		wheelFile(t, "reader", "1.0", "py3-none-any", "nose>=1", "pyee<14,>=13"),
		wheelFile(t, "nose", "1.3.7", "py3-none-any"),
		wheelFile(t, "opencv-python-headless", "4.13.0.92", "py3-none-any"),
		wheelFile(t, "pyee", "13.0.1", "py3-none-any"),
		wheelFile(t, "cython", "3.2.3", "py3-none-any"),
		wheelFile(t, "cython", "3.2.9", "py3-none-any"),
		wheelFile(t, "setuptools", "80.9.0", "py3-none-any"),
		wheelFile(t, "setuptools-scm", "8.3.1", "py3-none-any"),
	} {
		srv.files[f.file] = f
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(srv.serveHTTP))
	// uv drops connections it no longer needs mid-handshake, which the
	// server would log as errors
	ts.Config.ErrorLog = stdlog.New(io.Discard, "", 0)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "python"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "Containerfile", containerfile)
	write(t, dir, "python/sources.toml", strings.ReplaceAll(sourcesToml, "BASE", ts.URL))
	write(t, dir, "ty.toml", "[environment]\npython-version = \"3.14\"\n")
	log = &bytes.Buffer{}
	return &pins.Upstream{
		Client: ts.Client(),
		Delays: []time.Duration{time.Millisecond, time.Millisecond},
		Log:    log,
		UV: pins.UV{Path: "uv", Env: []string{
			// httptest's certificate is its own CA, which uv refuses as a
			// server's: the index is the test's own, on loopback
			"UV_DEFAULT_INDEX=" + ts.URL + "/simple", "UV_INSECURE_HOST=" + strings.TrimPrefix(ts.URL, "https://"), "UV_CACHE_DIR=" + t.TempDir(),
			"UV_PYTHON_DOWNLOADS=never",
		}},
		GitHub: ts.URL, NPM: ts.URL + "/npm", PyPI: ts.URL + "/pypi",
		API: &pins.GitHubAPI{Base: ts.URL + "/api"},
	}, dir, srv, log
}

// write writes text to name in dir.
func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// read returns name in dir.
func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a file of the test's own repository
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// runIn runs the command in dir with args.
func runIn(t *testing.T, up *pins.Upstream, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(t.Context(), append([]string{"-C", dir}, args...), up, &out, &errOut)
	return code, out.String(), errOut.String()
}

// fromSource is the Containerfile's PYTHON_FROM_SOURCE line.
var fromSource = regexp.MustCompile(`(?m)^ARG PYTHON_FROM_SOURCE=(.*)$`)

// TestGenerateAndCheck writes every file from python/sources.toml, then
// checks them: pyproject.toml takes upstream's requirements, then OpenCV
// in the range upstream's Dockerfile asks and what Playwright requires;
// each group alone holds what its [build-system] pins with ==, jq's read
// from the source release the lock holds, after a second lock, as the
// group build holds what the source releases ask for besides; jq and
// frozen, whose release ships compiled wheels for older Pythons alone,
// build from source; the driver's ARGs, the bounds and ty.toml follow;
// and -check passes until a file goes stale.
func TestGenerateAndCheck(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, sources)
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	pyproject := read(t, dir, "pyproject.toml")
	for _, want := range []string{
		"dependencies = [\n    \"demo==1.0\",\n    \"jq~=1.13\",\n    \"frozen\",\n    \"reader\",\n    \"opencv-python-headless>=4.8.0.76\",\n    \"pyee>=13,<14\",\n]",
		// jq's setuptools>=43 and frozen's >=47 met together; jq's and
		// Playwright's == pins are their own groups'
		"build = [\n    \"cython>=3.2.9\",\n    \"setuptools>=47\",\n    \"setuptools-scm>=8\",\n]",
		"build-jq = [\n    \"cython==3.2.3\",\n]",
		"build-playwright = [\n    \"setuptools==80.9.0\",\n]",
		"[{ group = \"build\" }, { group = \"build-jq\" }]",
		"override-dependencies = [\n    \"nose ; sys_platform == 'never'\",\n]",
	} {
		if !strings.Contains(pyproject, want) {
			t.Errorf("pyproject.toml holds no %q:\n%s", want, pyproject)
		}
	}
	lock := read(t, dir, "uv.lock")
	if !strings.Contains(lock, "name = \"cython\"\nversion = \"3.2.3\"") || !strings.Contains(lock, "name = \"cython\"\nversion = \"3.2.9\"") {
		t.Errorf("uv.lock does not hold cython 3.2.3 for jq's build and 3.2.9 for build's:\n%s", lock)
	}
	cf := read(t, dir, "Containerfile")
	if m := fromSource.FindStringSubmatch(cf); len(m) != 2 || m[1] != "frozen,jq" {
		t.Errorf("PYTHON_FROM_SOURCE = %q; want frozen,jq", m)
	}
	if !strings.Contains(cf, "ARG PLAYWRIGHT_DRIVER_VERSION=1.56.1\nARG PLAYWRIGHT_CORE_SHA512="+driverSum()+"\n") {
		t.Errorf("the driver's ARGs are not written:\n%s", cf)
	}
	bounds := read(t, dir, "python/renovate-bounds.json")
	if !strings.Contains(bounds, `"allowedVersions": "/^v?1\\.56\\.[0-9]+$/"`) {
		t.Errorf("renovate-bounds.json holds no Playwright tag range:\n%s", bounds)
	}
	// cython is build's and jq's, at two versions, and setuptools
	// build's and Playwright's
	if !strings.Contains(bounds, "\"matchDepNames\": [\n        \"cython\",\n        \"setuptools\"\n      ],\n      \"enabled\": false") {
		t.Errorf("renovate-bounds.json does not leave cython and setuptools, held twice, to lock file maintenance alone:\n%s", bounds)
	}
	// reader asks for pyee below 14, so Renovate proposes no pyee uv
	// could not lock beside it
	if !strings.Contains(bounds, "\"matchPackageNames\": [\n        \"pyee\"\n      ],\n      \"allowedVersions\": \"<14\"") {
		t.Errorf("renovate-bounds.json does not hold pyee to reader's <14:\n%s", bounds)
	}
	if ty := read(t, dir, "ty.toml"); !strings.Contains(ty, `python-version = "3.15"`) {
		t.Errorf("ty.toml = %q; want python-version 3.15", ty)
	}
	if code, stdout, stderr := runIn(t, up, dir, "-check"); code != 0 {
		t.Fatalf("-check after a run = %d\n%s%s", code, stdout, stderr)
	}
	// Upstream adds a pin: -check fails with a diff naming it
	srv.set(upstream + "pyee==13.0.1\n")
	code, stdout, stderr := runIn(t, up, dir, "-check")
	if code != 1 || !strings.Contains(stdout, "+    \"pyee==13.0.1\",") || !strings.Contains(stderr, "do not match") {
		t.Errorf("-check with upstream moved = %d\n%s%s; want 1 and a diff of pyproject.toml", code, stdout, stderr)
	}
	srv.set(upstream)
	// A hand edit to the from-source list is caught too
	write(t, dir, "Containerfile", fromSource.ReplaceAllString(cf, "ARG PYTHON_FROM_SOURCE=jq"))
	if code, stdout, _ := runIn(t, up, dir, "-check"); code != 1 || !strings.Contains(stdout, "+ARG PYTHON_FROM_SOURCE=frozen,jq") {
		t.Errorf("-check with PYTHON_FROM_SOURCE stale = %d\n%s; want 1 and its diff", code, stdout)
	}
}

// TestCheckWritesNothing has -check, with no uv.lock yet, fail and write
// nothing.
func TestCheckWritesNothing(t *testing.T) {
	t.Parallel()
	up, dir, _, _ := fixture(t, sources)
	code, _, stderr := runIn(t, up, dir, "-check")
	if code != 1 || !strings.Contains(stderr, "there is no uv.lock") {
		t.Errorf("-check with no uv.lock = %d\n%s; want 1, naming uv.lock", code, stderr)
	}
	for _, name := range []string{"pyproject.toml", "uv.lock"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("-check wrote %s", name)
		}
	}
}

// TestStaleDrop fails a run whose drop no package of the set requires any
// longer, naming it.
func TestStaleDrop(t *testing.T) {
	t.Parallel()
	up, dir, _, _ := fixture(t, strings.Replace(sources, `name = "nose"`, `name = "gone"`, 1))
	code, _, stderr := runIn(t, up, dir)
	if code != 1 || !strings.Contains(stderr, "drop gone is no longer needed") {
		t.Errorf("run with a stale drop = %d\n%s; want 1, naming gone", code, stderr)
	}
}

// TestAloneNotFromSource fails a run whose alone names a package the image
// takes the wheel of, which needs no build of its own.
func TestAloneNotFromSource(t *testing.T) {
	t.Parallel()
	up, dir, _, _ := fixture(t, strings.Replace(sources, `name = "jq"`, `name = "demo"`, 1))
	code, _, stderr := runIn(t, up, dir)
	if code != 1 || !strings.Contains(stderr, "demo") {
		t.Errorf("run with alone naming a pure package = %d\n%s; want 1, naming it", code, stderr)
	}
}

// TestWheelsNeedCompiledWheels takes jq's compiled wheels when wheels
// names it, and refuses wheels naming a package with no compiled wheel.
func TestWheelsNeedCompiledWheels(t *testing.T) {
	t.Parallel()
	taken := strings.Replace(strings.Replace(sources, `wheels = []`, `wheels = [{ name = "jq", reason = "its crates have no lock" }]`, 1),
		`alone = [{ name = "jq", reason = "it asks for one Cython exactly" }]`, `alone = []`, 1)
	up, dir, _, _ := fixture(t, taken)
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run with jq's wheels taken = %d\n%s", code, stderr)
	}
	if m := fromSource.FindStringSubmatch(read(t, dir, "Containerfile")); len(m) != 2 || m[1] != "frozen" {
		t.Errorf("PYTHON_FROM_SOURCE = %q; want frozen alone", m)
	}
	up, dir, _, _ = fixture(t, strings.Replace(sources, `wheels = []`, `wheels = [{ name = "demo", reason = "none" }]`, 1))
	if code, _, stderr := runIn(t, up, dir); code != 1 || !strings.Contains(stderr, "wheels demo") {
		t.Errorf("run with wheels naming a pure package = %d\n%s; want 1, naming it", code, stderr)
	}
}

// TestRetries has a 503 for upstream's requirements.txt retried, and
// logged.
func TestRetries(t *testing.T) {
	t.Parallel()
	up, dir, srv, log := fixture(t, sources)
	srv.failing["/dgtlmoon/changedetection.io/"+commit+"/requirements.txt"] = 2
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	if n := strings.Count(log.String(), "retrying"); n != 2 {
		t.Errorf("log =\n%s\nwant 2 retries logged", log)
	}
}

// TestUsage refuses an argument the command does not take.
func TestUsage(t *testing.T) {
	t.Parallel()
	var out, errOut bytes.Buffer
	if code := run(t.Context(), []string{"extra"}, &pins.Upstream{}, &out, &errOut); code != 2 {
		t.Errorf("run(extra) = %d; want 2", code)
	}
}

// build is the group build pyproject.toml in dir holds, one requirement a
// line.
func build(t *testing.T, dir string) string {
	t.Helper()
	pyproject := read(t, dir, "pyproject.toml")
	_, after, ok := strings.Cut(pyproject, "\nbuild = [\n")
	if !ok {
		t.Fatalf("pyproject.toml holds no group build:\n%s", pyproject)
	}
	group, _, _ := strings.Cut(after, "]\n")
	return group
}

// add puts each release on the fixture's index.
func (s *server) add(files ...release) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range files {
		s.files[f.file] = f
	}
}

// TestBuildBoundsFollowSources moves frozen, as Renovate's pep621 manager
// does, to a release whose source release asks for a newer setuptools:
// -check then fails with the bound's diff, and a run moves the bound and
// the lock. A requirement whose marker the image's Python does not meet
// is left out.
func TestBuildBoundsFollowSources(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, sources)
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47", "flit-core ; python_version < '3.10'", "maturin ; sys_platform == 'win32'"))
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	if got := build(t, dir); strings.Contains(got, "flit") || strings.Contains(got, "maturin") {
		t.Errorf("build = %q; a requirement whose marker the image's Python does not meet is in it", got)
	}
	srv.add(
		wheelFile(t, "frozen", "1.9.0", "py3-none-any"),
		sdistFile(t, "frozen", "1.9.0", "setuptools>=80.10"),
		wheelFile(t, "setuptools", "80.10.0", "py3-none-any"),
	)
	// what Renovate's pep621 manager does: uv lock --upgrade-package
	cmd := exec.CommandContext(t.Context(), "uv", "lock", "--upgrade-package", "frozen")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), up.UV.Env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("uv lock --upgrade-package frozen: %v\n%s", err, out)
	}
	code, stdout, stderr := runIn(t, up, dir, "-check")
	if code != 1 || !strings.Contains(stdout, "+    \"setuptools>=80.10\",") {
		t.Errorf("-check after frozen moved = %d\n%s%s; want 1 and the bound's diff", code, stdout, stderr)
	}
	if code, _, stderr = runIn(t, up, dir); code != 0 {
		t.Fatalf("run after frozen moved = %d\n%s", code, stderr)
	}
	if got := build(t, dir); !strings.Contains(got, "\"setuptools>=80.10\",") {
		t.Errorf("build = %q; want setuptools>=80.10", got)
	}
	if lock := read(t, dir, "uv.lock"); !strings.Contains(lock, "name = \"setuptools\"\nversion = \"80.10.0\"") {
		t.Errorf("uv.lock does not hold setuptools 80.10.0:\n%s", lock)
	}
	if code, stdout, stderr = runIn(t, up, dir, "-check"); code != 0 {
		t.Errorf("-check after the run = %d\n%s%s", code, stdout, stderr)
	}
}

// TestBuildBoundsDisjoint fails a run whose asks of one backend no release
// meets together, naming both askers, and writes nothing.
func TestBuildBoundsDisjoint(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, strings.Replace(sources, `build = ["cython>=3.2.9"`, `build = ["cython>=3.2.9", "setuptools>=80"`, 1))
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47,<50"))
	code, _, stderr := runIn(t, up, dir)
	if code != 1 || !strings.Contains(stderr, "the build backend setuptools: python/sources.toml asks for setuptools>=80, and frozen 1.8.0 asks for setuptools") ||
		!strings.Contains(stderr, "no release meets both") {
		t.Errorf("run with disjoint asks = %d\n%s; want 1, naming both asks", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "pyproject.toml")); err == nil {
		t.Error("a run that failed wrote pyproject.toml")
	}
}

// TestBuildBoundsBuiltFirst checks an ask of a package the image builds
// from source against the release uv.lock holds, rather than adding it.
func TestBuildBoundsBuiltFirst(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, sources)
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47", "jq>=1.13"))
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	if got := build(t, dir); strings.Contains(got, "jq") {
		t.Errorf("build = %q; jq, which the image builds from source, is in it", got)
	}
	up, dir, srv, _ = fixture(t, sources)
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47", "jq>=2"))
	code, _, stderr := runIn(t, up, dir)
	if code != 1 || !strings.Contains(stderr, "frozen 1.8.0's [build-system] requires jq>=2, and uv.lock holds jq 1.13.0") {
		t.Errorf("run with an ask the built-first release does not meet = %d\n%s; want 1, naming both", code, stderr)
	}
}

// TestBuildBoundsPip leaves out a bare ask of pip, which the build venv
// runs every build with, and refuses one with a version.
func TestBuildBoundsPip(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, sources)
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47", "pip"))
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	if got := build(t, dir); strings.Contains(got, "pip") {
		t.Errorf("build = %q; pip is in it", got)
	}
	up, dir, srv, _ = fixture(t, sources)
	srv.add(sdistFile(t, "frozen", "1.8.0", "setuptools>=47", "pip>=25"))
	if code, _, stderr := runIn(t, up, dir); code != 1 || !strings.Contains(stderr, "frozen 1.8.0's [build-system] requires pip>=25") {
		t.Errorf("run with a pip range = %d\n%s; want 1, naming it", code, stderr)
	}
}

// TestBuildBoundsSettleBuildGroup locks again when only the group build
// moves: from a settled repository, upstream adds native, which ships
// compiled wheels and whose source release asks for flit-core. The lock
// before holds no native, so the first lock is made without flit-core,
// and no group alone moves; the run must lock once more, so build holds
// flit-core and uv.lock holds it too.
func TestBuildBoundsSettleBuildGroup(t *testing.T) {
	t.Parallel()
	up, dir, srv, _ := fixture(t, sources)
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run = %d\n%s", code, stderr)
	}
	alone := func() string {
		pyproject := read(t, dir, "pyproject.toml")
		_, after, _ := strings.Cut(pyproject, "\nbuild-jq = [")
		groups, _, _ := strings.Cut(after, "[tool.uv]")
		return groups
	}
	before := alone()
	srv.add(
		wheelFile(t, "native", "1.0", "cp315-cp315-manylinux_2_28_x86_64"),
		wheelFile(t, "native", "1.0", "cp315-cp315-manylinux_2_28_aarch64"),
		sdistFile(t, "native", "1.0", "flit-core>=3.2"),
		wheelFile(t, "flit-core", "3.12.0", "py3-none-any"),
	)
	srv.set(upstream + "native\n")
	if code, _, stderr := runIn(t, up, dir); code != 0 {
		t.Fatalf("run with native added = %d\n%s", code, stderr)
	}
	if got := alone(); got != before {
		t.Fatalf("the groups alone moved, so this run proves nothing of build alone:\n%s\nwas\n%s", got, before)
	}
	if got := build(t, dir); !strings.Contains(got, "\"flit-core>=3.2\",") {
		t.Errorf("build = %q; want flit-core>=3.2, native's", got)
	}
	if lock := read(t, dir, "uv.lock"); !strings.Contains(lock, "name = \"flit-core\"\nversion = \"3.12.0\"") {
		t.Errorf("uv.lock does not hold flit-core 3.12.0, so it was not locked again with the new group:\n%s", lock)
	}
	if code, stdout, stderr := runIn(t, up, dir, "-check"); code != 0 {
		t.Errorf("-check after the run = %d\n%s%s", code, stdout, stderr)
	}
}
