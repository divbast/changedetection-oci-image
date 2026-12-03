// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// buildPins is pins.txt with build.lock's Cython at version, a Cython for
// jq's build alone, and a runtime pin.
func buildPins(version string) []byte {
	return []byte("# upstream leaves it unpinned: lxml\nlxml==6.1.3\n\n" +
		"# builds gevent, lxml and jq from source\ncython==" + version + "\n\n" +
		"# builds jq alone, which asks for exactly this Cython\ncython==3.2.3\n")
}

// sourceBuilds are the packages the lock builds from source, as
// BuildAskers gives them: what each one's [build-system] asks of the
// shared venv.
func sourceBuilds(lxml string) []Locked {
	return []Locked{
		{Name: "gevent", Version: "26.9.0", Requires: []string{"Cython >= 3.2.4", "cffi >= 2.1.1 ; platform_python_implementation == 'CPython'"}},
		{Name: "lxml", Version: "6.1.3", Requires: []string{lxml, "setuptools"}},
	}
}

// TestBuildAskers reads what each source release the lock builds asks
// for in its [build-system]: a package built alone does not ask the
// shared venv for what pins.txt pins for its build alone, a source
// release with no pyproject.toml asks nothing, and Playwright's, from its
// tag, is read beside them.
func TestBuildAskers(t *testing.T) {
	t.Parallel()
	pins, err := ParsePins(bytes.NewReader(buildPins("3.2.9")))
	if err != nil {
		t.Fatal(err)
	}
	locked := []Locked{
		{Name: "lxml", Version: "6.1.3", FromSource: true},
		{Name: "jq", Version: "1.13.0", FromSource: true},
		{Name: "feedgen", Version: "1.0.0", FromSource: true},
		{Name: "six", Version: "1.17.0"},
	}
	projects := map[string]Sdist{
		"lxml": {Project: []byte("[build-system]\nrequires = [\"Cython>=3.2.9,<3.3\", \"setuptools\"]\n")},
		"jq":   {Project: []byte("[build-system]\nrequires = [\"cython==3.2.3\", \"setuptools>=43\", \"wheel\"]\n")},
	}
	playwright := []byte("[build-system]\nrequires = [\"setuptools==80.9.0\"]\n")
	got, err := BuildAskers(locked, projects, pins, playwright, "1.56.0")
	if err != nil {
		t.Fatal(err)
	}
	want := []Locked{
		{Name: "jq", Version: "1.13.0", Requires: []string{"setuptools>=43", "wheel"}},
		{Name: "lxml", Version: "6.1.3", Requires: []string{"Cython>=3.2.9,<3.3", "setuptools"}},
		{Name: "playwright", Version: "1.56.0", Requires: []string{"setuptools==80.9.0"}},
	}
	if !slices.EqualFunc(got, want, func(a, b Locked) bool {
		return a.Name == b.Name && a.Version == b.Version && slices.Equal(a.Requires, b.Requires)
	}) {
		t.Errorf("BuildAskers() =\n%+v\nwant\n%+v", got, want)
	}
}

// TestBoundsBuilds bounds build.lock's Cython by what the source releases
// built in the shared venv ask for, naming each as a build, and leaves
// jq's own Cython to its build alone.
func TestBoundsBuilds(t *testing.T) {
	t.Parallel()
	pins, err := ParsePins(bytes.NewReader(buildPins("3.2.9")))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := Bounds(pins, nil, nil, nil, nil, sourceBuilds("Cython>=3.2.9,<3.3"), DistEnvs("3.15.2"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Bound{{
		Name: "cython", Allowed: "<3.3,>=3.2.4,>=3.2.9", DepType: DepBuild,
		Sources: []string{"gevent 26.9.0's build requires >=3.2.4", "lxml 6.1.3's build requires >=3.2.9,<3.3"},
	}}
	if !slices.EqualFunc(got, want, func(a, b Bound) bool {
		return a.Name == b.Name && a.Allowed == b.Allowed && a.DepType == b.DepType && slices.Equal(a.Sources, b.Sources)
	}) {
		t.Errorf("Bounds() =\n%+v\nwant\n%+v", got, want)
	}
}

// cythonReleases serves PyPI's release list of Cython, each release
// uploaded age before now, with 3.3.2 yanked, and counts the requests.
func cythonReleases(t *testing.T, ages map[string]time.Duration) (*PyPI, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/pypi/cython/json" {
			http.NotFound(w, r)
			return
		}
		releases := map[string][]map[string]any{}
		for v, age := range ages {
			releases[v] = []map[string]any{{"upload_time_iso_8601": now.Add(-age).Format(time.RFC3339), "yanked": v == "3.3.2"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"releases": releases})
	}))
	t.Cleanup(srv.Close)
	return &PyPI{Base: srv.URL, Client: srv.Client(), Delays: []time.Duration{}, Now: func() time.Time { return now }}, &calls
}

// TestFollowBuildRequirements has a new lxml whose source release asks
// for a Cython build.lock's is outside: the tool moves pins.txt's build
// Cython to the newest release that meets every build and build backend
// that asks for it, is not yanked, and is at least three days old, and
// leaves jq's own Cython alone, so the lxml pull request carries the move.
func TestFollowBuildRequirements(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	for _, tt := range []struct {
		name     string
		ages     map[string]time.Duration
		backends []Locked
		want     string
	}{
		// 3.3.3 is a day old and 3.4.0 outside the range; 3.3.2 is yanked
		{"newest-old-enough", map[string]time.Duration{"3.2.9": 90 * day, "3.3.1": 10 * day, "3.3.2": 9 * day, "3.3.3": day, "3.4.0": 10 * day}, nil, "3.3.1"},
		// a build backend of build.lock asks for Cython<3.3.1
		{
			"backend-asks",
			map[string]time.Duration{"3.2.9": 90 * day, "3.3.0": 20 * day, "3.3.1": 10 * day},
			[]Locked{{Name: "meson-python", Version: "0.22.1", Requires: []string{"cython<3.3.1"}}},
			"3.3.0",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := cythonReleases(t, tt.ages)
			pinsTxt := buildPins("3.2.9")
			pins, err := ParsePins(bytes.NewReader(pinsTxt))
			if err != nil {
				t.Fatal(err)
			}
			got, notes, err := FollowBuildRequirements(t.Context(), c, pinsTxt, pins, sourceBuilds("Cython>=3.3,<3.4"), tt.backends, DistEnvs("3.15.2"))
			if err != nil {
				t.Fatal(err)
			}
			if want := string(buildPins(tt.want)); string(got) != want {
				t.Errorf("FollowBuildRequirements() wrote\n%s\nwant\n%s", got, want)
			}
			if len(notes) != 1 || !strings.Contains(notes[0], "lxml 6.1.3") || !strings.Contains(notes[0], "3.2.9") || !strings.Contains(notes[0], tt.want) {
				t.Errorf("notes = %q; want one naming lxml 6.1.3, 3.2.9 and %s", notes, tt.want)
			}
		})
	}
}

// TestFollowBuildRequirementsWaits has every release that meets the
// builds younger than three days: the tool fails, naming Cython, the
// three days and the newest release, so the pull request stays red until
// one is old enough.
func TestFollowBuildRequirementsWaits(t *testing.T) {
	t.Parallel()
	c, _ := cythonReleases(t, map[string]time.Duration{"3.2.9": 90 * 24 * time.Hour, "3.3.0": time.Hour})
	pinsTxt := buildPins("3.2.9")
	pins, err := ParsePins(bytes.NewReader(pinsTxt))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = FollowBuildRequirements(t.Context(), c, pinsTxt, pins, sourceBuilds("Cython>=3.3,<3.4"), nil, DistEnvs("3.15.2"))
	if err == nil || !strings.Contains(err.Error(), "cython") || !strings.Contains(err.Error(), "3 days") || !strings.Contains(err.Error(), "3.3.0") {
		t.Errorf("FollowBuildRequirements() with every release too young = %v; want an error naming cython, the 3 days and 3.3.0", err)
	}
}

// TestFollowBuildRequirementsStays leaves build pins every build already
// accepts as they are, and asks PyPI nothing: a build backend's own
// bound is Renovate's to follow, by the bounds.
func TestFollowBuildRequirementsStays(t *testing.T) {
	t.Parallel()
	c, calls := cythonReleases(t, map[string]time.Duration{"3.2.9": 90 * 24 * time.Hour})
	pinsTxt := buildPins("3.2.9")
	pins, err := ParsePins(bytes.NewReader(pinsTxt))
	if err != nil {
		t.Fatal(err)
	}
	backends := []Locked{{Name: "meson-python", Version: "0.22.1", Requires: []string{"cython>=3.3"}}}
	got, notes, err := FollowBuildRequirements(t.Context(), c, pinsTxt, pins, sourceBuilds("Cython>=3.2.9,<3.3"), backends, DistEnvs("3.15.2"))
	if err != nil || !bytes.Equal(got, pinsTxt) || len(notes) != 0 || calls.Load() != 0 {
		t.Errorf("FollowBuildRequirements() when met = %q, %v, %d PyPI calls; want pins.txt as it was, no note, none", notes, err, calls.Load())
	}
}

// TestBuildAskersComments reads a [build-system] requires array with
// comments in it, as gevent's has: a quote or a bracket in a comment is
// no part of the array.
func TestBuildAskersComments(t *testing.T) {
	t.Parallel()
	project := "[build-system]\nbuild-backend = \"setuptools.build_meta\"\n# Remember [this]\nrequires = [\n" +
		"     \"setuptools >= 40.8.0\",\n\n     # it won't break \"the\" ABI [again]\n" +
		"     \"Cython >= 3.2.4\", # a trailing one\n]\n"
	got, err := BuildAskers([]Locked{{Name: "gevent", Version: "26.9.0", FromSource: true}}, map[string]Sdist{"gevent": {Project: []byte(project)}}, nil, nil, "1.56.0")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"setuptools >= 40.8.0", "Cython >= 3.2.4"}; len(got) != 1 || !slices.Equal(got[0].Requires, want) {
		t.Errorf("BuildAskers() = %+v; want gevent asking for %q", got, want)
	}
}
