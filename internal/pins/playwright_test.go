// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	upstreamCommit   = "3316f256acc5bc01708c85da83b3ee7347c503d8"
	playwrightCommit = "75ceca04b7f4b29c1c026130696568fca68c9e88"
)

// driverTarball stands for npm's playwright-core tarball, whose sha512 the
// registry gives as its dist.integrity.
const driverTarball = "playwright-core-1.56.1.tgz"

// driverSHA512 is driverTarball's sha512, in hex, as the Containerfile
// holds it.
func driverSHA512() string {
	h := sha512.Sum512([]byte(driverTarball))
	return hex.EncodeToString(h[:])
}

// playwrightCF is a Containerfile's upstream and Playwright ARGs, with the
// driver's version and checksum as given.
func playwrightCF(version, driver, sum string) []byte {
	return []byte("ARG CHANGEDETECTION_VERSION=0.70.4\n" +
		"ARG CHANGEDETECTION_COMMIT=" + upstreamCommit + "\n" +
		"ARG PLAYWRIGHT_VERSION=" + version + "\n" +
		"ARG PLAYWRIGHT_COMMIT=" + playwrightCommit + "\n" +
		"ARG PLAYWRIGHT_DRIVER_VERSION=" + driver + "\n" +
		"ARG PLAYWRIGHT_CORE_SHA512=" + sum + "\n" +
		"FROM dhi.io/python:3.15.2-debian13-dev AS deps\n")
}

// dockerfileFixture is the part of changedetection.io's Dockerfile that
// installs Playwright and OpenCV beside its requirements.
const dockerfileFixture = `# Playwright is an alternative to Selenium
RUN --mount=type=cache,id=uv,sharing=locked,target=/tmp/uv-cache \
  uv pip install \
  --target=/dependencies \
  playwright~=1.56.0 \
  || echo "WARN: Failed to install Playwright."

# OpenCV is optional for fast image comparison (pixelmatch is the fallback)
RUN uv pip install \
        --target=/dependencies \
        "opencv-python-headless>=4.8.0.76" \
        || echo "WARN: OpenCV install failed"
`

// setupPy is the part of playwright-python's setup.py that names the
// driver it bundles.
const setupPy = `import os
driver_version = "1.56.1"
`

// pyproject is the part of playwright-python's pyproject.toml that names
// the packages it requires.
const pyproject = `[build-system]
requires = ["setuptools==80.9.0", "setuptools-scm==8.3.1"]
build-backend = "setuptools.build_meta"

[project]
name = "playwright"
dependencies = [
    "pyee>=13,<14",
    "greenlet>=3.1.1,<4.0.0"
]
classifiers = [
    "Programming Language :: Python :: 3",
]
`

// beside runs Beside on cf, against the Dockerfile up serves.
func beside(t *testing.T, up *Upstream, cf []byte) ([]byte, error) {
	t.Helper()
	dockerfile, err := up.get(t.Context(), up.GitHub+"/dgtlmoon/changedetection.io/"+upstreamCommit+"/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	return Beside(t.Context(), up, cf, dockerfile)
}

// githubAndNPM stands in for GitHub's raw files and the npm registry, on
// one server, serving the Dockerfile given at the upstream commit.
func githubAndNPM(t *testing.T, dockerfile string) *Upstream {
	t.Helper()
	return githubAndNPMWith(t, dockerfile, pyproject)
}

// githubAndNPMWith is githubAndNPM, serving the pyproject.toml given.
func githubAndNPMWith(t *testing.T, dockerfile, pyproject string) *Upstream {
	t.Helper()
	sum := sha512.Sum512([]byte(driverTarball))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dgtlmoon/changedetection.io/" + upstreamCommit + "/Dockerfile":
			_, _ = w.Write([]byte(dockerfile))
		case "/microsoft/playwright-python/" + playwrightCommit + "/setup.py":
			_, _ = w.Write([]byte(setupPy))
		case "/microsoft/playwright-python/" + playwrightCommit + "/pyproject.toml":
			_, _ = w.Write([]byte(pyproject))
		case "/npm/playwright-core/1.56.1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "playwright-core", "version": "1.56.1",
				"dist": map[string]string{"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &Upstream{Client: srv.Client(), GitHub: srv.URL, NPM: srv.URL + "/npm", Delays: []time.Duration{}}
}

// TestPlaywrightCoreHashWritten has the tool read the driver's version
// from playwright-python's setup.py at the pinned commit, which is not
// the Python package's own version, and write it and npm's sha512 of
// that playwright-core release into the Containerfile, in hex.
func TestPlaywrightCoreHashWritten(t *testing.T) {
	t.Parallel()
	up := githubAndNPM(t, dockerfileFixture)
	for _, cf := range [][]byte{
		playwrightCF("1.56.0", "", ""),
		playwrightCF("1.56.0", "1.55.0", strings.Repeat("0", 128)),
	} {
		got, err := beside(t, up, cf)
		if err != nil {
			t.Fatalf("Beside() = %v", err)
		}
		if want := playwrightCF("1.56.0", "1.56.1", driverSHA512()); !bytes.Equal(got, want) {
			t.Errorf("Beside() wrote\n%s\nwant\n%s", got, want)
		}
	}
}

// TestPlaywrightOutsideUpstreamRange refuses a Playwright that upstream's
// Dockerfile does not install, naming both.
func TestPlaywrightOutsideUpstreamRange(t *testing.T) {
	t.Parallel()
	up := githubAndNPM(t, dockerfileFixture)
	_, err := beside(t, up, playwrightCF("1.57.0", "1.56.1", driverSHA512()))
	if err == nil || !strings.Contains(err.Error(), "1.57.0") || !strings.Contains(err.Error(), "~=1.56.0") {
		t.Errorf("Beside() with Playwright 1.57.0 = %v; want an error naming 1.57.0 and ~=1.56.0", err)
	}
}

// TestUpstreamRangeReadFromDockerfile reads what upstream's Dockerfile asks
// of a package, quoted or bare, and refuses a Dockerfile that asks nothing
// of it, or asks two things.
func TestUpstreamRangeReadFromDockerfile(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"playwright": "~=1.56.0", "opencv-python-headless": ">=4.8.0.76"} {
		if got, err := UpstreamRange([]byte(dockerfileFixture), name); err != nil || got != want {
			t.Errorf("UpstreamRange(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	for name, dockerfile := range map[string]string{
		"none":  "RUN uv pip install -r /requirements.txt\n# Playwright is an alternative to Selenium\n",
		"twice": dockerfileFixture + "RUN uv pip install playwright==1.55.0\n",
	} {
		if got, err := UpstreamRange([]byte(dockerfile), "playwright"); err == nil || !strings.Contains(err.Error(), "playwright") {
			t.Errorf("UpstreamRange of a Dockerfile asking %s = %q, %v; want an error naming playwright", name, got, err)
		}
	}
	// The range moved with upstream: the tool reads the Dockerfile at the
	// commit the Containerfile pins, not a range of its own
	up := githubAndNPM(t, strings.Replace(dockerfileFixture, "playwright~=1.56.0", "playwright~=1.57.0", 1))
	if _, err := beside(t, up, playwrightCF("1.57.2", "1.56.1", driverSHA512())); err != nil {
		t.Errorf("Beside() with Playwright 1.57.2 against upstream's ~=1.57.0 = %v; want nil", err)
	}
}

// TestDriverVersion reads setup.py's driver_version, and refuses a setup.py
// that names none.
func TestDriverVersion(t *testing.T) {
	t.Parallel()
	if got, err := DriverVersion([]byte(setupPy)); err != nil || got != "1.56.1" {
		t.Errorf("DriverVersion() = %q, %v; want 1.56.1", got, err)
	}
	if got, err := DriverVersion([]byte("driver = 'x'\n")); err == nil {
		t.Errorf("DriverVersion() of a setup.py naming none = %q, nil; want an error", got)
	}
}

// TestPlaywrightVersionEmpty fails closed on an empty PLAYWRIGHT_VERSION,
// which would otherwise skip the range check.
func TestPlaywrightVersionEmpty(t *testing.T) {
	t.Parallel()
	up := githubAndNPM(t, dockerfileFixture)
	_, err := beside(t, up, playwrightCF("", "1.56.1", driverSHA512()))
	if err == nil || !strings.Contains(err.Error(), "PLAYWRIGHT_VERSION") {
		t.Errorf("Beside() with an empty PLAYWRIGHT_VERSION = %v; want an error naming it", err)
	}
}

// TestReadPlaywrightProject reads what Playwright requires and what its
// build asks for, and refuses a pyproject.toml that says neither.
func TestReadPlaywrightProject(t *testing.T) {
	t.Parallel()
	cf := playwrightCF("1.56.0", "1.56.1", driverSHA512())
	got, err := ReadPlaywrightProject(t.Context(), githubAndNPM(t, dockerfileFixture), cf)
	if err != nil || !slices.Equal(got.Dependencies, []string{"pyee>=13,<14", "greenlet>=3.1.1,<4.0.0"}) ||
		!slices.Equal(got.BuildRequires, []string{"setuptools==80.9.0", "setuptools-scm==8.3.1"}) || string(got.Text) != pyproject {
		t.Errorf("ReadPlaywrightProject() = %+v, %v; want its dependencies and [build-system] requires", got, err)
	}
	for name, text := range map[string]string{
		"no dependencies": "[build-system]\nrequires = []\n[project]\nname = \"playwright\"\n",
		"no build-system": "[project]\ndependencies = []\n",
		"no toml":         "[project\n",
	} {
		if _, err := ReadPlaywrightProject(t.Context(), githubAndNPMWith(t, dockerfileFixture, text), cf); err == nil {
			t.Errorf("ReadPlaywrightProject() of a pyproject.toml with %s = nil; want an error", name)
		}
	}
}

// TestPlaywrightTags holds playwright-python's tags to the range
// upstream's Dockerfile asks of playwright.
func TestPlaywrightTags(t *testing.T) {
	t.Parallel()
	got, err := PlaywrightTags([]byte(dockerfileFixture))
	if want := (TagBound{DepName: PlaywrightRepository, Package: "playwright", Spec: "~=1.56.0", Allowed: `/^v?1\.56\.[0-9]+$/`}); err != nil || got != want {
		t.Errorf("PlaywrightTags() = %+v, %v; want %+v", got, err, want)
	}
	if _, err = PlaywrightTags([]byte(strings.Replace(dockerfileFixture, "playwright~=1.56.0", "playwright>=1.56", 1))); err == nil {
		t.Error("PlaywrightTags() of a range no tag pattern holds = nil; want an error")
	}
}
