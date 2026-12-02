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

// playwrightLocked is the lock's releases of what Playwright requires.
var playwrightLocked = []Locked{{Name: "pyee", Version: "13.0.1"}, {Name: "greenlet", Version: "3.5.6"}}

// beside runs Beside with the lock's pyee and greenlet, for the image's
// Python.
func beside(t *testing.T, src Sources, cf []byte, pins []Pin) ([]byte, error) {
	t.Helper()
	return Beside(t.Context(), src, cf, pins, playwrightLocked, DistEnvs("3.15.2"))
}

// githubAndNPM stands in for GitHub's raw files and the npm registry, on
// one server, serving the Dockerfile given at the upstream commit.
func githubAndNPM(t *testing.T, dockerfile string) Sources {
	t.Helper()
	return githubAndNPMWith(t, dockerfile, pyproject)
}

// githubAndNPMWith is githubAndNPM, serving the pyproject.toml given.
func githubAndNPMWith(t *testing.T, dockerfile, pyproject string) Sources {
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
	return Sources{Client: srv.Client(), GitHub: srv.URL, NPM: srv.URL + "/npm", Delays: []time.Duration{}}
}

// opencvPins is pins.txt's OpenCV line, at version.
func opencvPins(t *testing.T, version string) []Pin {
	t.Helper()
	pins, err := ParsePins(strings.NewReader("# needed by the screenshot comparison: upstream's Dockerfile installs it beside its requirements\n" +
		"opencv-python-headless==" + version + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return pins
}

// TestPlaywrightCoreHashWritten has the tool read the driver's version
// from playwright-python's setup.py at the pinned commit, which is not
// the Python package's own version, and write it and npm's sha512 of
// that playwright-core release into the Containerfile, in hex.
func TestPlaywrightCoreHashWritten(t *testing.T) {
	t.Parallel()
	src := githubAndNPM(t, dockerfileFixture)
	for _, cf := range [][]byte{
		playwrightCF("1.56.0", "", ""),
		playwrightCF("1.56.0", "1.55.0", strings.Repeat("0", 128)),
	} {
		got, err := beside(t, src, cf, opencvPins(t, "4.13.0.92"))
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
	src := githubAndNPM(t, dockerfileFixture)
	_, err := beside(t, src, playwrightCF("1.57.0", "1.56.1", driverSHA512()), opencvPins(t, "4.13.0.92"))
	if err == nil || !strings.Contains(err.Error(), "1.57.0") || !strings.Contains(err.Error(), "~=1.56.0") {
		t.Errorf("Beside() with Playwright 1.57.0 = %v; want an error naming 1.57.0 and ~=1.56.0", err)
	}
}

// TestOpenCVOutsideUpstreamRange refuses pins.txt's OpenCV below what
// upstream's Dockerfile installs, and an OpenCV missing from pins.txt.
func TestOpenCVOutsideUpstreamRange(t *testing.T) {
	t.Parallel()
	src := githubAndNPM(t, dockerfileFixture)
	cf := playwrightCF("1.56.0", "1.56.1", driverSHA512())
	_, err := beside(t, src, cf, opencvPins(t, "4.8.0.74"))
	if err == nil || !strings.Contains(err.Error(), "4.8.0.74") || !strings.Contains(err.Error(), ">=4.8.0.76") {
		t.Errorf("Beside() with OpenCV 4.8.0.74 = %v; want an error naming 4.8.0.74 and >=4.8.0.76", err)
	}
	if _, err = beside(t, src, cf, nil); err == nil || !strings.Contains(err.Error(), "opencv-python-headless") {
		t.Errorf("Beside() with no OpenCV pin = %v; want an error naming opencv-python-headless", err)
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
	src := githubAndNPM(t, strings.Replace(dockerfileFixture, "playwright~=1.56.0", "playwright~=1.57.0", 1))
	if _, err := beside(t, src, playwrightCF("1.57.2", "1.56.1", driverSHA512()), opencvPins(t, "4.13.0.92")); err != nil {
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
	src := githubAndNPM(t, dockerfileFixture)
	_, err := beside(t, src, playwrightCF("", "1.56.1", driverSHA512()), opencvPins(t, "4.13.0.92"))
	if err == nil || !strings.Contains(err.Error(), "PLAYWRIGHT_VERSION") {
		t.Errorf("Beside() with an empty PLAYWRIGHT_VERSION = %v; want an error naming it", err)
	}
}

// TestPlaywrightRequirementsMet holds the lock's pyee and greenlet to what
// playwright-python's pyproject.toml requires at PLAYWRIGHT_COMMIT, since
// the image builds Playwright from its tag, outside the lock, and the
// build's pip check would see Playwright's requirements only once built.
func TestPlaywrightRequirementsMet(t *testing.T) {
	t.Parallel()
	src := githubAndNPM(t, dockerfileFixture)
	cf := playwrightCF("1.56.0", "1.56.1", driverSHA512())
	envs := DistEnvs("3.15.2")
	for _, tt := range []struct {
		name   string
		locked []Locked
		want   []string
	}{
		{"pyee-too-new", []Locked{{Name: "pyee", Version: "14.0.0"}, {Name: "greenlet", Version: "3.5.6"}}, []string{"pyee 14.0.0", ">=13,<14"}},
		{"greenlet-missing", []Locked{{Name: "pyee", Version: "13.0.1"}}, []string{"greenlet", "pins.txt"}},
	} {
		_, err := Beside(t.Context(), src, cf, opencvPins(t, "4.13.0.92"), tt.locked, envs)
		for _, w := range tt.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%s: Beside() = %v; want an error naming %q", tt.name, err, w)
			}
		}
	}
	if _, err := Beside(t.Context(), src, cf, opencvPins(t, "4.13.0.92"), playwrightLocked, envs); err != nil {
		t.Errorf("Beside() with pyee 13.0.1 and greenlet 3.5.6 = %v; want nil", err)
	}
	// A pyproject.toml that names no dependencies is refused, not read as none
	bare := githubAndNPMWith(t, dockerfileFixture, "[project]\nname = \"playwright\"\n")
	if _, err := Beside(t.Context(), bare, cf, opencvPins(t, "4.13.0.92"), playwrightLocked, envs); err == nil || !strings.Contains(err.Error(), "dependencies") {
		t.Errorf("Beside() with no dependencies list = %v; want an error naming it", err)
	}
}
