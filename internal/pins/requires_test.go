// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pyeeReleases serves PyPI's release list of pyee, each release uploaded
// age before now, with 14.0.2 yanked, and counts the requests.
func pyeeReleases(t *testing.T, ages map[string]time.Duration) (*PyPI, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/pypi/pyee/json" {
			http.NotFound(w, r)
			return
		}
		releases := map[string][]map[string]any{}
		for v, age := range ages {
			releases[v] = []map[string]any{{"upload_time_iso_8601": now.Add(-age).Format(time.RFC3339), "yanked": v == "14.0.2"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"releases": releases})
	}))
	t.Cleanup(srv.Close)
	return &PyPI{Base: srv.URL, Client: srv.Client(), Delays: []time.Duration{}, Now: func() time.Time { return now }}, &calls
}

// pyeePins is pins.txt with pyee at version, needed by Playwright.
func pyeePins(version string) []byte {
	return []byte("# upstream leaves it unpinned: greenlet>=3.5.6\ngreenlet==3.5.6\n\n" +
		"# needed by playwright, which requires it, though upstream's list leaves it out\npyee==" + version + "\n")
}

// wantsPyee14 is playwright-python's pyproject.toml asking pyee>=14,<15.
var wantsPyee14 = strings.Replace(pyproject, `"pyee>=13,<14"`, `"pyee>=14,<15"`, 1)

// TestFollowPlaywrightRequirements has a new Playwright ask for a pyee the
// lock's is outside: the tool moves pins.txt's pyee to the newest release
// that meets Playwright, and every other package that asks for pyee, and
// is at least three days old, so that the Playwright pull request carries
// the move and the locks written from it.
func TestFollowPlaywrightRequirements(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	for _, tt := range []struct {
		name   string
		ages   map[string]time.Duration
		askers []Locked
		want   string
	}{
		// 14.1.0 is a day old and 15.0.0 outside the range; 14.0.2 is yanked
		{"newest-old-enough", map[string]time.Duration{"13.0.1": 90 * day, "14.0.1": 10 * day, "14.0.2": 9 * day, "14.1.0": day, "15.0.0": 10 * day}, nil, "14.0.1"},
		// another package of the lock asks for pyee<14.0.1
		{"other-asker", map[string]time.Duration{"13.0.1": 90 * day, "14.0.0": 20 * day, "14.0.1": 10 * day}, []Locked{{Name: "pyppeteer-ng", Version: "2.0.0", Requires: []string{"pyee<14.0.1,>=12"}}}, "14.0.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := pyeeReleases(t, tt.ages)
			pinsTxt := pyeePins("13.0.1")
			pins, err := ParsePins(strings.NewReader(string(pinsTxt)))
			if err != nil {
				t.Fatal(err)
			}
			got, notes, err := FollowPlaywrightRequirements(t.Context(), c, pinsTxt, pins, []byte(wantsPyee14), "the fixture", nil, tt.askers, DistEnvs("3.15.2"))
			if err != nil {
				t.Fatal(err)
			}
			if want := string(pyeePins(tt.want)); string(got) != want {
				t.Errorf("FollowPlaywrightRequirements() wrote\n%s\nwant\n%s", got, want)
			}
			if len(notes) != 1 || !strings.Contains(notes[0], "13.0.1") || !strings.Contains(notes[0], tt.want) {
				t.Errorf("notes = %q; want one naming 13.0.1 and %s", notes, tt.want)
			}
		})
	}
}

// TestFollowPlaywrightRequirementsWaits has every release that meets
// Playwright younger than three days: the tool fails, naming the package,
// the requirement and the newest release, so the Playwright pull request
// stays red until one is old enough.
func TestFollowPlaywrightRequirementsWaits(t *testing.T) {
	t.Parallel()
	c, _ := pyeeReleases(t, map[string]time.Duration{"13.0.1": 90 * 24 * time.Hour, "14.0.0": time.Hour})
	pinsTxt := pyeePins("13.0.1")
	pins, err := ParsePins(strings.NewReader(string(pinsTxt)))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = FollowPlaywrightRequirements(t.Context(), c, pinsTxt, pins, []byte(wantsPyee14), "the fixture", nil, nil, DistEnvs("3.15.2"))
	if err == nil || !strings.Contains(err.Error(), "pyee") || !strings.Contains(err.Error(), "3 days") || !strings.Contains(err.Error(), "14.0.0") {
		t.Errorf("FollowPlaywrightRequirements() with every release too young = %v; want an error naming pyee, the 3 days and 14.0.0", err)
	}
}

// TestFollowPlaywrightRequirementsStays leaves pins Playwright's
// requirements already meet as they are, and asks PyPI nothing.
func TestFollowPlaywrightRequirementsStays(t *testing.T) {
	t.Parallel()
	c, calls := pyeeReleases(t, map[string]time.Duration{"13.0.1": 90 * 24 * time.Hour})
	pinsTxt := pyeePins("13.0.1")
	pins, err := ParsePins(strings.NewReader(string(pinsTxt)))
	if err != nil {
		t.Fatal(err)
	}
	got, notes, err := FollowPlaywrightRequirements(t.Context(), c, pinsTxt, pins, []byte(pyproject), "the fixture", nil, nil, DistEnvs("3.15.2"))
	if err != nil || !bytes.Equal(got, pinsTxt) || len(notes) != 0 || calls.Load() != 0 {
		t.Errorf("FollowPlaywrightRequirements() when met = %q, %v, %d PyPI calls; want pins.txt as it was, no note, none", notes, err, calls.Load())
	}
}
