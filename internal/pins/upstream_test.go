// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// release is one release the test's PyPI serves: how long ago it was
// uploaded, what it requires, whether PyPI has yanked it, and whether it
// ships a source release alone, as a package with C code to build.
type release struct {
	age        time.Duration
	requires   []string
	yanked     bool
	sourceOnly bool
}

// day is a day, which the ages below count in.
const day = 24 * time.Hour

// upstreamPyPI serves PyPI's release list of each package of releases,
// and each release's files and Requires-Dist, and counts the requests.
func upstreamPyPI(t *testing.T, releases map[string]map[string]release) (*PyPI, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 3 || parts[0] != "pypi" || parts[len(parts)-1] != "json" || releases[parts[1]] == nil {
			http.NotFound(w, r)
			return
		}
		name, rels := parts[1], releases[parts[1]]
		if len(parts) == 3 {
			list := map[string][]map[string]any{}
			for v, rel := range rels {
				list[v] = []map[string]any{{"upload_time_iso_8601": now.Add(-rel.age).Format(time.RFC3339), "yanked": rel.yanked}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"releases": list})
			return
		}
		rel, ok := rels[parts[2]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		files := []file{sdist(name + "-" + parts[2] + ".tar.gz")}
		if !rel.sourceOnly {
			files = append(files, wheel(strings.ReplaceAll(name, "-", "_")+"-"+parts[2]+"-py3-none-any.whl"))
		}
		for i := range files {
			files[i].Yanked = rel.yanked
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"urls": files, "info": map[string]any{"requires_dist": rel.requires}})
	}))
	t.Cleanup(srv.Close)
	return &PyPI{Base: srv.URL, Client: srv.Client(), Delays: []time.Duration{}, Now: func() time.Time { return now }}, &calls
}

// upstreamReleases is the test's PyPI: inscriptis, whose 2.7.8 is a day
// old; regex; flask, which requires blinker; defusedxml, whose newest
// release is yanked; xlsx-reader, which requires et-xmlfile, itself new
// to the lock; and blinker.
func upstreamReleases() map[string]map[string]release {
	old := 90 * day
	return map[string]map[string]release{
		"inscriptis":  {"2.7.6": {age: old}, "2.7.7": {age: 10 * day}, "2.7.8": {age: day}},
		"regex":       {"2026.11.9": {age: old}, "2026.11.30": {age: 10 * day}},
		"flask":       {"3.1.3": {age: old, requires: []string{"blinker>=1.9.0"}}},
		"blinker":     {"1.9.0": {age: old}},
		"defusedxml":  {"0.7.1": {age: old}, "0.8.0": {age: 10 * day, yanked: true}},
		"xlsx-reader": {"1.0.0": {age: old, requires: []string{"et-xmlfile>=2", `pywin32; sys_platform == "win32"`}}},
		"et-xmlfile":  {"2.0.0": {age: old}, "2.1.0": {age: 10 * day}, "3.0.0": {age: 5 * day}},
	}
}

// upstreamPins is a pins.txt of what upstream leaves unpinned, a package
// one of those needs, and a build backend.
const upstreamPins = `# upstream leaves it unpinned: blinker
blinker==1.9.0

# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7
inscriptis==2.7.6

# upstream leaves it unpinned: regex>=2026.11.9
regex==2026.11.30

# builds regex from source
setuptools==82.0.1
`

// upstreamList is upstream's requirements.txt, as the pins above were
// written for.
const upstreamList = "flask==3.1.3\nblinker\ninscriptis>=2.7.6,<2.7.7\nregex>=2026.11.9\n"

// followUpstream runs FollowUpstreamRequirements on upstreamPins and list.
func followUpstream(t *testing.T, c *PyPI, list string) (out string, notes []string, err error) {
	t.Helper()
	pinsTxt := upstreamPins
	pins, err := ParsePins(strings.NewReader(pinsTxt))
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := ParseRequirements(strings.NewReader(list), RequirementsEnvs("3.15")[0])
	if err != nil {
		t.Fatal(err)
	}
	got, notes, err := FollowUpstreamRequirements(t.Context(), c, []byte(pinsTxt), pins, reqs, DistEnvs("3.15.2"))
	if err == nil {
		// What it writes, Merge takes: pins.txt follows upstream's list
		pins, err = ParsePins(strings.NewReader(string(got)))
		if err != nil {
			t.Fatalf("FollowUpstreamRequirements() wrote a pins.txt ParsePins refuses: %v\n%s", err, got)
		}
		if _, err = Merge(reqs, pins); err != nil {
			t.Fatalf("FollowUpstreamRequirements() wrote a pins.txt Merge refuses: %v\n%s", err, got)
		}
	}
	return string(got), notes, err
}

// TestFollowUpstreamRequirements has upstream's list move under pins.txt:
// the tool writes pins.txt to follow it, each change with a note.
func TestFollowUpstreamRequirements(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, list, want string
		// after is what the want adds after regex's pin, the last runtime one
		after string
		notes []string
	}{
		{
			// regex's new lower bound still takes 2026.11.30: only the comment moves
			name:  "comment-only",
			list:  strings.Replace(upstreamList, "regex>=2026.11.9", "regex>=2026.11.15", 1),
			want:  strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9", "# upstream leaves it unpinned: regex>=2026.11.15", 1),
			notes: []string{"regex>=2026.11.15", "2026.11.30"},
		},
		{
			// 2.7.6 is outside the new range, and 2.7.8 a day old: 2.7.7
			name: "moved-into-range",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1),
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6",
				"# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
			notes: []string{"inscriptis", "2.7.6", "2.7.7"},
		},
		{
			// defusedxml's newest release is yanked, so 0.7.1; it sorts
			// between blinker and inscriptis
			name: "added",
			list: upstreamList + "defusedxml\n",
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis",
				"# upstream leaves it unpinned: defusedxml\ndefusedxml==0.7.1\n\n# upstream leaves it unpinned: inscriptis", 1),
			notes: []string{"defusedxml", "0.7.1"},
		},
		{
			// xlsx-reader needs et-xmlfile, which nothing pins: the newest
			// release at least 3 days old that meets it, 3.0.0, is added too.
			// It needs pywin32 on Windows alone
			name: "added-with-dependency",
			list: upstreamList + "xlsx-reader\n",
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis",
				"# needed by xlsx-reader 1.0.0, which requires it, though upstream's list leaves it out\net-xmlfile==3.0.0\n\n"+
					"# upstream leaves it unpinned: inscriptis", 1),
			// xlsx-reader sorts after every runtime pin
			after: "\n\n# upstream leaves it unpinned: xlsx-reader\nxlsx-reader==1.0.0",
			notes: []string{"xlsx-reader", "et-xmlfile", "3.0.0"},
		},
		{
			// upstream no longer names regex, and nothing needs it: its line goes
			name:  "removed",
			list:  strings.Replace(upstreamList, "regex>=2026.11.9\n", "", 1),
			want:  strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30\n\n", "", 1),
			notes: []string{"regex", "no longer"},
		},
		{
			// upstream no longer names blinker, and flask requires it: it
			// stays, as a package flask needs
			name: "removed-still-needed",
			list: strings.Replace(upstreamList, "blinker\n", "", 1),
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: blinker",
				"# needed by flask 3.1.3, which requires it, though upstream's list leaves it out", 1),
			notes: []string{"blinker", "flask 3.1.3"},
		},
		{
			// upstream now pins regex with ==, which stands: pins.txt's line goes
			name:  "pinned-by-upstream",
			list:  strings.Replace(upstreamList, "regex>=2026.11.9", "regex==2026.11.9", 1),
			want:  strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30\n\n", "", 1),
			notes: []string{"regex", "=="},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := upstreamPyPI(t, upstreamReleases())
			got, notes, err := followUpstream(t, c, tt.list)
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want
			if tt.after != "" {
				want = strings.Replace(tt.want, "regex==2026.11.30\n", "regex==2026.11.30"+tt.after+"\n", 1)
			}
			if got != want {
				t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant\n%s", got, want)
			}
			all := strings.Join(notes, "\n")
			for _, w := range tt.notes {
				if !strings.Contains(all, w) {
					t.Errorf("notes = %q; want them to name %q", notes, w)
				}
			}
		})
	}
}

// TestFollowUpstreamRequirementsAddsLast adds a package that sorts after
// every runtime pin: its line goes after the last of them, before the
// build backends.
func TestFollowUpstreamRequirementsAddsLast(t *testing.T) {
	t.Parallel()
	releases := upstreamReleases()
	releases["zzz"] = map[string]release{"1.0": {age: 90 * day}}
	c, _ := upstreamPyPI(t, releases)
	got, _, err := followUpstream(t, c, upstreamList+"zzz\n")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(upstreamPins, "regex==2026.11.30\n", "regex==2026.11.30\n\n# upstream leaves it unpinned: zzz\nzzz==1.0\n", 1)
	if got != want {
		t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant\n%s", got, want)
	}
}

// TestFollowUpstreamRequirementsFails is each change the tool cannot
// follow: it fails, naming the package and why, so the pull request stays
// red; for a release too young, until one is old enough.
func TestFollowUpstreamRequirementsFails(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, list string
		releases   map[string]map[string]release
		want       []string
	}{
		{
			name: "too-young",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.8", 1),
			want: []string{"inscriptis", "3 days", "2.7.8"},
		},
		{
			name: "nothing-meets",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=3", 1),
			want: []string{"inscriptis", "no release", ">=3"},
		},
		{
			name:     "new-too-young",
			list:     upstreamList + "fresh\n",
			releases: map[string]map[string]release{"fresh": {"1.0": {age: time.Hour}}},
			want:     []string{"fresh", "3 days", "1.0"},
		},
		{
			name:     "new-dependency-too-young",
			list:     upstreamList + "needy\n",
			releases: map[string]map[string]release{"needy": {"1.0": {age: 90 * day, requires: []string{"fresh"}}}, "fresh": {"1.0": {age: time.Hour}}},
			want:     []string{"needy", "fresh", "3 days"},
		},
		{
			name:     "new-from-source",
			list:     upstreamList + "compiled\n",
			releases: map[string]map[string]release{"compiled": {"1.0": {age: 90 * day, sourceOnly: true}}},
			want:     []string{"compiled", "from source"},
		},
		{
			name: "new-dependency-from-source",
			list: upstreamList + "needy\n",
			releases: map[string]map[string]release{
				"needy": {"1.0": {age: 90 * day, requires: []string{"compiled"}}}, "compiled": {"1.0": {age: 90 * day, sourceOnly: true}},
			},
			want: []string{"needy", "compiled", "from source"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releases := upstreamReleases()
			maps.Copy(releases, tt.releases)
			c, _ := upstreamPyPI(t, releases)
			got, _, err := followUpstream(t, c, tt.list)
			if err == nil {
				t.Fatalf("FollowUpstreamRequirements() = nil error, wrote\n%s\nwant an error naming %q", got, tt.want)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("FollowUpstreamRequirements() = %v; want it to name %q", err, w)
				}
			}
		})
	}
}

// TestFollowUpstreamRequirementsStays leaves a pins.txt that follows
// upstream's list as it is, and asks PyPI nothing.
func TestFollowUpstreamRequirementsStays(t *testing.T) {
	t.Parallel()
	c, calls := upstreamPyPI(t, upstreamReleases())
	got, notes, err := followUpstream(t, c, upstreamList)
	if err != nil || got != upstreamPins || len(notes) != 0 || calls.Load() != 0 {
		t.Errorf("FollowUpstreamRequirements() when current = %q, %v, %d PyPI calls; want pins.txt as it was, no note, none", notes, err, calls.Load())
	}
}
