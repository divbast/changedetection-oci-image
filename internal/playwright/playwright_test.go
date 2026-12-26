// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package playwright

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
	sum := sha512.Sum512([]byte(driverTarball))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dgtlmoon/changedetection.io/" + upstreamCommit + "/Dockerfile":
			_, _ = w.Write([]byte(dockerfile))
		case "/microsoft/playwright-python/" + playwrightCommit + "/setup.py":
			_, _ = w.Write([]byte(setupPy))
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

// TestGetFromAPI has GitHub's raw files fail: a file comes from its API
// once every attempt failed, and the next at once, while a 404 is final
// and a missing token an error that keeps the raw files' own.
func TestGetFromAPI(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, token      string
		status, wantAsks int
		wantErr          []string
	}{
		{"unavailable", "t0ken", http.StatusServiceUnavailable, 3, nil},
		{"no-token", "", http.StatusServiceUnavailable, 3, []string{"503", "GITHUB_TOKEN is not set"}},
		{"not-found", "t0ken", http.StatusNotFound, 1, []string{"404"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asks := 0
			mux := http.NewServeMux()
			mux.HandleFunc("GET /raw/", func(w http.ResponseWriter, _ *http.Request) {
				asks++
				w.WriteHeader(tt.status)
			})
			mux.HandleFunc("GET /api/repos/owner/app/contents/dir/setup.py", func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("ref") != upstreamCommit || r.Header.Get("Authorization") != "Bearer t0ken" ||
					r.Header.Get("Accept") != "application/vnd.github.raw+json" {
					t.Errorf("the API was asked for %s without the commit, the token or the raw type", r.URL)
				}
				_, _ = w.Write([]byte(setupPy))
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			up := &Upstream{
				Client: srv.Client(), GitHub: srv.URL + "/raw", Delays: []time.Duration{0, 0},
				API: &GitHubAPI{Base: srv.URL + "/api", Token: tt.token},
			}
			var err error
			for range 2 {
				var body []byte
				if body, err = up.get(t.Context(), up.GitHub+"/owner/app/"+upstreamCommit+"/dir/setup.py"); err != nil {
					break
				}
				if string(body) != setupPy {
					t.Errorf("get() = %q, want the file", body)
				}
			}
			if asks != tt.wantAsks {
				t.Errorf("asked for the raw files %d times, want %d", asks, tt.wantAsks)
			}
			if (err != nil) != (tt.wantErr != nil) {
				t.Fatalf("get() error = %v, want one saying %q", err, tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("get() error = %v, want it to say %q", err, want)
				}
			}
		})
	}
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
