// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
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
// to the lock; blinker; and werkzeug.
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
		"werkzeug":    {"3.0.0": {age: old}, "3.0.1": {age: old}},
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

// followUpstream runs FollowUpstreamRequirements on pinsTxt and list,
// against the test's PyPI, c, serving releases. What it writes must be a
// pins.txt Merge takes, and that pip check would take: every requirement
// of every release it locks, on CPython on Linux and either architecture,
// with the extras asked of it, met by the release locked.
func followUpstream(t *testing.T, c *PyPI, releases map[string]map[string]release, pinsTxt, list string) (out string, notes []string, err error) {
	t.Helper()
	pins, err := ParsePins(strings.NewReader(pinsTxt))
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := ParseRequirements(strings.NewReader(list), RequirementsEnvs("3.15")[0])
	if err != nil {
		t.Fatal(err)
	}
	envs := DistEnvs("3.15.2")
	got, notes, err := FollowUpstreamRequirements(t.Context(), c, []byte(pinsTxt), pins, reqs, envs)
	if err != nil {
		return string(got), notes, err
	}
	if pins, err = ParsePins(strings.NewReader(string(got))); err != nil {
		t.Fatalf("FollowUpstreamRequirements() wrote a pins.txt ParsePins refuses: %v\n%s", err, got)
	}
	runtime, err := Merge(reqs, pins)
	if err != nil {
		t.Fatalf("FollowUpstreamRequirements() wrote a pins.txt Merge refuses: %v\n%s", err, got)
	}
	var locked []Locked
	have := map[string]string{}
	for _, p := range runtime {
		key := Normalize(p.Name)
		have[key] = p.Version
		locked = append(locked, Locked{Name: p.Name, Version: p.Version, Requires: releases[key][p.Version].requires})
	}
	extras, err := Extras(reqs, locked, envs)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range locked {
		for _, entry := range l.Requires {
			name, spec, marker, perr := ParseRequiresDist(entry)
			if perr != nil {
				t.Fatal(perr)
			}
			takes, merr := anyEnv(marker, withExtras(envs, extras[Normalize(l.Name)]))
			if merr != nil || !takes {
				continue
			}
			v, ok := have[Normalize(name)]
			if !ok {
				t.Errorf("FollowUpstreamRequirements() wrote a pins.txt pip check refuses: %s %s requires %s, which nothing pins\n%s", l.Name, l.Version, name, got)
				continue
			}
			if spec != "" {
				if met, serr := Satisfies(v, spec); serr != nil || !met {
					t.Errorf("FollowUpstreamRequirements() wrote a pins.txt pip check refuses: %s %s requires %s%s, and %s is locked\n%s", l.Name, l.Version, name, spec, v, got)
				}
			}
		}
	}
	return string(got), notes, nil
}

// withPin is upstreamPins with block, a comment and its pin, after
// regex's pin, the last runtime one.
func withPin(block string) string {
	return strings.Replace(upstreamPins, "regex==2026.11.30\n", "regex==2026.11.30\n\n"+block+"\n", 1)
}

// werkzeugNeeded is a pin of werkzeug, which flask needs.
const werkzeugNeeded = "# needed by flask 3.1.3, which requires it, though upstream's list leaves it out\nwerkzeug==3.0.0"

// TestFollowUpstreamRequirements has upstream's list move under pins.txt:
// the tool writes pins.txt to follow it, each change with a note.
func TestFollowUpstreamRequirements(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, list, want string
		// pins is pins.txt before, upstreamPins when "", and releases what
		// the test's PyPI serves beyond upstreamReleases, or in its place
		pins     string
		releases map[string]map[string]release
		// after is what the want adds after regex's pin, the last runtime one
		after string
		notes []string
		// notNotes are what no note may say
		notNotes []string
		// offline is a change PyPI need not be asked about
		offline bool
	}{
		{
			// regex's new lower bound still takes 2026.11.30: only the comment moves
			name:    "comment-only",
			list:    strings.Replace(upstreamList, "regex>=2026.11.9", "regex>=2026.11.15", 1),
			want:    strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9", "# upstream leaves it unpinned: regex>=2026.11.15", 1),
			notes:   []string{"regex>=2026.11.15", "2026.11.30"},
			offline: true,
		},
		{
			// upstream spells regex another way, which is the same package
			name:    "name-normalised-alike",
			list:    strings.Replace(upstreamList, "regex>=", "Regex>=", 1),
			want:    upstreamPins,
			offline: true,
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
			// flask asks regex<2026.12.5, so the move takes 2026.12.1
			name: "moved-within-what-others-ask",
			list: strings.Replace(upstreamList, "regex>=2026.11.9", "regex>=2026.12.0", 1),
			releases: map[string]map[string]release{
				"regex": {"2026.11.30": {age: 10 * day}, "2026.12.1": {age: 10 * day}, "2026.12.5": {age: 10 * day}},
				"flask": {"3.1.3": {age: 90 * day, requires: []string{"blinker>=1.9.0", "regex<2026.12.5"}}},
			},
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30",
				"# upstream leaves it unpinned: regex>=2026.12.0\nregex==2026.12.1", 1),
			notes: []string{"regex", "2026.12.1"},
		},
		{
			// inscriptis 2.7.7 requires newdep, which nothing pins
			name: "moved-with-new-dependency",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1),
			releases: map[string]map[string]release{
				"inscriptis": {"2.7.6": {age: 90 * day}, "2.7.7": {age: 10 * day, requires: []string{"newdep>=1"}}},
				"newdep":     {"1.0": {age: 90 * day}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6",
				"# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
				"# upstream leaves it unpinned: regex", "# needed by inscriptis 2.7.7, which requires it, though upstream's list leaves it out\nnewdep==1.0\n\n# upstream leaves it unpinned: regex", 1),
			notes: []string{"inscriptis 2.7.7 requires it", "newdep 1.0"},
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
			// upstream spells it Defused_XML: the pin is the normalised name,
			// the comment upstream's own
			name:     "added-name-normalised",
			list:     upstreamList + "Defused_XML\n",
			releases: map[string]map[string]release{"defused-xml": {"0.7.1": {age: 90 * day}}},
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis",
				"# upstream leaves it unpinned: Defused_XML\ndefused-xml==0.7.1\n\n# upstream leaves it unpinned: inscriptis", 1),
			notes: []string{"defused-xml 0.7.1"},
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
			// needy[fast] needs fastdep, by its extra, and not slowdep
			name: "added-with-extra",
			list: upstreamList + "needy[fast]\n",
			releases: map[string]map[string]release{
				"needy":   {"1.0": {age: 90 * day, requires: []string{`fastdep; extra == "fast"`, `slowdep; extra == "slow"`}}},
				"fastdep": {"1.0": {age: 90 * day}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis",
				"# needed by needy 1.0, which requires it, though upstream's list leaves it out\nfastdep==1.0\n\n# upstream leaves it unpinned: inscriptis", 1),
				"# upstream leaves it unpinned: regex", "# upstream leaves it unpinned: needy[fast]\nneedy==1.0\n\n# upstream leaves it unpinned: regex", 1),
			notes: []string{"fastdep 1.0"},
		},
		{
			// needy needs aa and bb, and bb needs aa<2: both added at one
			// spot, in name order, and aa at 1.0
			name: "added-dependencies-together",
			list: upstreamList + "needy\n",
			releases: map[string]map[string]release{
				"needy": {"1.0": {age: 90 * day, requires: []string{"aa", "bb"}}},
				"aa":    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}},
				"bb":    {"1.0": {age: 90 * day, requires: []string{"aa<2"}}},
			},
			want: "# needed by bb 1.0, needy 1.0, which require it, though upstream's list leaves it out\naa==1.0\n\n" +
				"# needed by needy 1.0, which requires it, though upstream's list leaves it out\nbb==1.0\n\n" +
				strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex", "# upstream leaves it unpinned: needy\nneedy==1.0\n\n# upstream leaves it unpinned: regex", 1),
			notes: []string{"aa 1.0", "bb 1.0"},
		},
		{
			// needy needs a newer regex than pins.txt's, which upstream allows
			name: "added-moves-a-pin",
			list: upstreamList + "needy\n",
			releases: map[string]map[string]release{
				"needy": {"1.0": {age: 90 * day, requires: []string{"regex>=2026.12.0"}}},
				"regex": {"2026.11.30": {age: 10 * day}, "2026.12.1": {age: 10 * day}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "regex==2026.11.30", "regex==2026.12.1", 1),
				"# upstream leaves it unpinned: regex", "# upstream leaves it unpinned: needy\nneedy==1.0\n\n# upstream leaves it unpinned: regex", 1),
			notes: []string{"needy 1.0 requires regex>=2026.12.0", "2026.12.1"},
		},
		{
			// upstream no longer names regex, and nothing needs it: its line goes
			name:  "removed",
			list:  strings.Replace(upstreamList, "regex>=2026.11.9\n", "", 1),
			want:  strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30\n\n", "", 1),
			notes: []string{"regex", "no longer"},
		},
		{
			// upstream no longer names regex, and PyPI no longer serves the
			// release pins.txt pinned: the pin goes all the same, unread
			name:     "removed-release-gone",
			list:     strings.Replace(upstreamList, "regex>=2026.11.9\n", "", 1),
			releases: map[string]map[string]release{"regex": {}},
			want:     strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30\n\n", "", 1),
			notes:    []string{"regex", "no longer"},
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
			// upstream no longer names blinker, and flask no longer needs it,
			// but the inscriptis it moves to does
			name: "removed-needed-by-a-move",
			list: strings.Replace(strings.Replace(upstreamList, "blinker\n", "", 1), "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1),
			releases: map[string]map[string]release{
				"flask":      {"3.1.3": {age: 90 * day}},
				"inscriptis": {"2.7.6": {age: 90 * day}, "2.7.7": {age: 10 * day, requires: []string{"blinker"}}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "# upstream leaves it unpinned: blinker",
				"# needed by inscriptis 2.7.7, which requires it, though upstream's list leaves it out", 1),
				"# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6", "# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
			notes: []string{"blinker", "inscriptis 2.7.7"},
		},
		{
			// upstream now pins regex with ==, which stands: pins.txt's line goes
			name:  "pinned-by-upstream",
			list:  strings.Replace(upstreamList, "regex>=2026.11.9", "regex==2026.11.9", 1),
			want:  strings.Replace(upstreamPins, "# upstream leaves it unpinned: regex>=2026.11.9\nregex==2026.11.30\n\n", "", 1),
			notes: []string{"regex", "=="},
		},
		{
			// upstream now pins werkzeug, which pins.txt pinned for flask:
			// upstream's pin stands, and pins.txt's goes
			name:  "needed-pin-pinned-by-upstream",
			pins:  withPin(werkzeugNeeded),
			list:  upstreamList + "werkzeug==3.0.1\n",
			want:  upstreamPins,
			notes: []string{"werkzeug", "=="},
		},
		{
			// upstream now names blinker, which pins.txt pinned for flask: it
			// takes upstream's comment
			name: "needed-pin-named-by-upstream",
			pins: strings.Replace(upstreamPins, "# upstream leaves it unpinned: blinker",
				"# needed by flask 3.1.3, which requires it, though upstream's list leaves it out", 1),
			list:    upstreamList,
			want:    upstreamPins,
			notes:   []string{"blinker"},
			offline: true,
		},
		{
			// inscriptis 2.7.6 asked werkzeug<3.0.1, and the 2.7.7 upstream
			// moves to asks >=3.0.1, as upstream's new werkzeug==3.0.1 is:
			// the release moved away from asks nothing
			name: "moved-with-upstream-pin-it-guards",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1) + "werkzeug==3.0.1\n",
			releases: map[string]map[string]release{
				"inscriptis": {"2.7.6": {age: 90 * day, requires: []string{"werkzeug<3.0.1"}}, "2.7.7": {age: 10 * day, requires: []string{"werkzeug>=3.0.1"}}},
			},
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6",
				"# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
			notNotes: []string{"inscriptis 2.7.6"},
		},
		{
			// inscriptis 2.7.6 asked regex<2026.11.15, and upstream moves
			// both: the regex move reads what 2.7.7 asks, which is nothing
			name: "moved-together",
			pins: strings.Replace(upstreamPins, "regex==2026.11.30", "regex==2026.11.9", 1),
			list: strings.Replace(strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1),
				"regex>=2026.11.9", "regex>=2026.11.20", 1),
			releases: map[string]map[string]release{
				"inscriptis": {"2.7.6": {age: 90 * day, requires: []string{"regex<2026.11.15"}}, "2.7.7": {age: 10 * day}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6",
				"# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
				"# upstream leaves it unpinned: regex>=2026.11.9", "# upstream leaves it unpinned: regex>=2026.11.20", 1),
			notNotes: []string{"inscriptis 2.7.6"},
		},
		{
			// inscriptis 2.7.6 asked regex<2026.11.15, and the 2.7.7 upstream
			// moves to asks nothing of it: regex stays
			name: "moved-away-from-an-asker",
			list: strings.Replace(upstreamList, "inscriptis>=2.7.6,<2.7.7", "inscriptis>=2.7.7,<2.7.9", 1),
			releases: map[string]map[string]release{
				"inscriptis": {"2.7.6": {age: 90 * day, requires: []string{"regex<2026.11.15"}}, "2.7.7": {age: 10 * day}},
			},
			want: strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis>=2.7.6,<2.7.7\ninscriptis==2.7.6",
				"# upstream leaves it unpinned: inscriptis>=2.7.7,<2.7.9\ninscriptis==2.7.7", 1),
			notNotes: []string{"inscriptis 2.7.6", "regex"},
		},
		{
			// needy 2.0 needs dep and helper, and helper needs needy<2, so
			// needy moves down to 1.0, which needs helper alone: dep, which
			// nothing needs once it settles, is not written
			name: "dependency-no-longer-needed",
			list: upstreamList + "needy\n",
			releases: map[string]map[string]release{
				"needy":  {"1.0": {age: 90 * day, requires: []string{"helper"}}, "2.0": {age: 90 * day, requires: []string{"dep", "helper"}}},
				"dep":    {"1.0": {age: 90 * day}},
				"helper": {"1.0": {age: 90 * day, requires: []string{"needy<2"}}},
			},
			want: strings.Replace(strings.Replace(upstreamPins, "# upstream leaves it unpinned: inscriptis",
				"# needed by needy 1.0, which requires it, though upstream's list leaves it out\nhelper==1.0\n\n"+
					"# upstream leaves it unpinned: inscriptis", 1),
				"# upstream leaves it unpinned: regex", "# upstream leaves it unpinned: needy\nneedy==1.0\n\n# upstream leaves it unpinned: regex", 1),
			notes:    []string{"needy 1.0"},
			notNotes: []string{"dep 1.0"},
		},
		{
			// a chain of twelve new packages, each needing the next
			name:     "added-with-deep-dependencies",
			list:     upstreamList + "zchain\n",
			releases: chain(12),
			want:     chainPins(12),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releases := upstreamReleases()
			maps.Copy(releases, tt.releases)
			c, calls := upstreamPyPI(t, releases)
			pinsTxt := tt.pins
			if pinsTxt == "" {
				pinsTxt = upstreamPins
			}
			got, notes, err := followUpstream(t, c, releases, pinsTxt, tt.list)
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want
			if tt.after != "" {
				i := strings.Index(want, "\n\n# builds")
				want = want[:i] + tt.after + want[i:]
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
			for _, w := range tt.notNotes {
				if strings.Contains(all, w) {
					t.Errorf("notes = %q; want none to say %q", notes, w)
				}
			}
			if tt.offline && calls.Load() != 0 {
				t.Errorf("FollowUpstreamRequirements() asked PyPI %d times; want none, as no version changes", calls.Load())
			}
		})
	}
}

// chain is a release of zchain, which needs zchain1, which needs
// zchain2, and so on to zchain<n>, which needs nothing.
func chain(n int) map[string]map[string]release {
	out := map[string]map[string]release{}
	for i := 0; i <= n; i++ {
		name := "zchain"
		if i > 0 {
			name += strconv.Itoa(i)
		}
		var requires []string
		if i < n {
			requires = []string{"zchain" + strconv.Itoa(i+1)}
		}
		out[name] = map[string]release{"1.0": {age: 90 * day, requires: requires}}
	}
	return out
}

// chainPins is upstreamPins with chain(n)'s packages pinned, zchain as
// upstream's and each other as needed by the one before.
func chainPins(n int) string {
	var b strings.Builder
	b.WriteString("\n# upstream leaves it unpinned: zchain\nzchain==1.0\n")
	names := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		names = append(names, "zchain"+strconv.Itoa(i))
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(Normalize(a), Normalize(b)) })
	for _, name := range names {
		i, _ := strconv.Atoi(strings.TrimPrefix(name, "zchain"))
		by := "zchain"
		if i > 1 {
			by += strconv.Itoa(i - 1)
		}
		b.WriteString("\n# needed by " + by + " 1.0, which requires it, though upstream's list leaves it out\n" + name + "==1.0\n")
	}
	return strings.Replace(upstreamPins, "regex==2026.11.30\n", "regex==2026.11.30\n"+b.String(), 1)
}

// TestFollowUpstreamRequirementsCircle has two packages each move the
// other, round and round: the tool fails, naming them, rather than run on.
func TestFollowUpstreamRequirementsCircle(t *testing.T) {
	t.Parallel()
	releases := map[string]map[string]release{
		"a": {"1.0": {age: 90 * day, requires: []string{"b>=2"}}, "2.0": {age: 90 * day, requires: []string{"b<2"}}},
		"b": {"1.0": {age: 90 * day, requires: []string{"a<2"}}, "2.0": {age: 90 * day, requires: []string{"a>=2"}}},
		"c": {"1.0": {age: 90 * day}},
	}
	c, _ := upstreamPyPI(t, releases)
	pinsTxt := "# upstream leaves it unpinned: a\na==2.0\n\n# upstream leaves it unpinned: b\nb==2.0\n"
	got, _, err := followUpstream(t, c, releases, pinsTxt, "a\nb\nc\n")
	if err == nil || !strings.Contains(err.Error(), "circle") || !strings.Contains(err.Error(), "a") || !strings.Contains(err.Error(), "b") {
		t.Errorf("FollowUpstreamRequirements() = %v, wrote\n%s\nwant an error saying a and b go round in a circle", err, got)
	}
}

// TestFollowUpstreamRequirementsMovesWhatCan has needy, which upstream
// adds, need aa>=2 and bb>=2, while bb 1.0 asks aa<2 and bb 2.0 asks
// nothing of it: aa cannot move until bb has, so bb moves first, though
// aa sorts before it. Then aa, renamed zz, which sorts after bb; and aa
// as upstream's own aa==2.0, which never moves.
func TestFollowUpstreamRequirementsMovesWhatCan(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, a string
		fixed   bool
	}{
		{"sorts-before", "aa", false},
		{"sorts-after", "zz", false},
		{"upstream-pin", "aa", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releases := map[string]map[string]release{
				tt.a:    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}},
				"bb":    {"1.0": {age: 90 * day, requires: []string{tt.a + "<2"}}, "2.0": {age: 90 * day}},
				"needy": {"1.0": {age: 90 * day, requires: []string{"bb>=2", tt.a + ">=2"}}},
			}
			c, _ := upstreamPyPI(t, releases)
			blocks := map[string]string{
				tt.a: "# upstream leaves it unpinned: " + tt.a + "\n" + tt.a + "==1.0\n",
				"bb": "# upstream leaves it unpinned: bb\nbb==1.0\n",
			}
			list := "bb\nneedy\n"
			if tt.fixed {
				delete(blocks, tt.a)
				list += tt.a + "==2.0\n"
			} else {
				list += tt.a + "\n"
			}
			var parts []string
			for _, k := range slices.Sorted(maps.Keys(blocks)) {
				parts = append(parts, blocks[k])
			}
			got, _, err := followUpstream(t, c, releases, strings.Join(parts, "\n"), list)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"\nbb==2.0\n", "\nneedy==1.0\n"} {
				if !strings.Contains("\n"+got, want) {
					t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant it to hold %q", got, want)
				}
			}
			if a := "\n" + tt.a + "==2.0\n"; !tt.fixed && !strings.Contains("\n"+got, a) {
				t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant it to hold %q", got, a)
			}
		})
	}
}

// TestFollowUpstreamRequirementsRaises has needy, which upstream adds,
// need aa>=2 and bb>=2, while bb 1.0 asks aa<3 and bb 2.0 asks nothing of
// it. Named aa, it moves first, to 2.0, under bb 1.0's cap; once bb has
// moved, the last pass raises it to 3.0, the newest the lock allows, as it
// does named zz, which moves after bb.
func TestFollowUpstreamRequirementsRaises(t *testing.T) {
	t.Parallel()
	for _, a := range []string{"aa", "zz"} {
		t.Run(a, func(t *testing.T) {
			t.Parallel()
			releases := map[string]map[string]release{
				a:       {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}, "3.0": {age: 90 * day}},
				"bb":    {"1.0": {age: 90 * day, requires: []string{a + "<3"}}, "2.0": {age: 90 * day}},
				"needy": {"1.0": {age: 90 * day, requires: []string{"bb>=2", a + ">=2"}}},
			}
			c, _ := upstreamPyPI(t, releases)
			blocks := []string{
				"# upstream leaves it unpinned: " + a + "\n" + a + "==1.0\n",
				"# upstream leaves it unpinned: bb\nbb==1.0\n",
			}
			slices.Sort(blocks)
			got, notes, err := followUpstream(t, c, releases, strings.Join(blocks, "\n"), a+"\nbb\nneedy\n")
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"\n" + a + "==3.0\n", "\nbb==2.0\n", "\nneedy==1.0\n"} {
				if !strings.Contains("\n"+got, want) {
					t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant it to hold %q", got, want)
				}
			}
			for _, n := range notes {
				if strings.Contains(n, "to 2.0") && strings.Contains(n, "moves "+a) {
					t.Errorf("FollowUpstreamRequirements() noted %q; want %s's note to say 3.0", n, a)
				}
			}
		})
	}
}

// TestFollowUpstreamRequirementsRaiseUndone is the raise above, but aa
// 3.0 needs young, whose one release is a day old: the lock cannot settle
// after the raise, so it is undone, and aa stays at 2.0.
func TestFollowUpstreamRequirementsRaiseUndone(t *testing.T) {
	t.Parallel()
	releases := map[string]map[string]release{
		"aa":    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}, "3.0": {age: 90 * day, requires: []string{"young"}}},
		"bb":    {"1.0": {age: 90 * day, requires: []string{"aa<3"}}, "2.0": {age: 90 * day}},
		"needy": {"1.0": {age: 90 * day, requires: []string{"bb>=2", "aa>=2"}}},
		"young": {"1.0": {age: day}},
	}
	c, _ := upstreamPyPI(t, releases)
	pinsTxt := "# upstream leaves it unpinned: aa\naa==1.0\n\n# upstream leaves it unpinned: bb\nbb==1.0\n"
	got, _, err := followUpstream(t, c, releases, pinsTxt, "aa\nbb\nneedy\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\naa==2.0\n", "\nbb==2.0\n", "\nneedy==1.0\n"} {
		if !strings.Contains("\n"+got, want) {
			t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant it to hold %q", got, want)
		}
	}
	if strings.Contains(got, "young") {
		t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant no pin of young", got)
	}
}

// TestFollowUpstreamRequirementsHeld is a case the settle, which takes
// the first move it can, does not solve: needy needs pp>=2 and qq>=2, pp
// 3.0 asks qq<2, pp 2.0 qq<3, and qq 2.0 pp<3. pp 2.0 and qq 2.0 meet
// every requirement, and named zz, which qq moves before, the run finds
// them. Named pp, pp moves first, to 3.0, which holds qq: the run fails,
// naming pp 3.0 as what holds it, for a person to pin.
func TestFollowUpstreamRequirementsHeld(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		p    string
		fail bool
	}{{"pp", true}, {"zz", false}} {
		t.Run(tt.p, func(t *testing.T) {
			t.Parallel()
			p := tt.p
			releases := map[string]map[string]release{
				p: {
					"1.0": {age: 90 * day}, "2.0": {age: 90 * day, requires: []string{"qq<3"}},
					"3.0": {age: 90 * day, requires: []string{"qq<2"}},
				},
				"qq":    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day, requires: []string{p + "<3"}}},
				"needy": {"1.0": {age: 90 * day, requires: []string{p + ">=2", "qq>=2"}}},
			}
			c, _ := upstreamPyPI(t, releases)
			blocks := []string{
				"# upstream leaves it unpinned: " + p + "\n" + p + "==1.0\n",
				"# upstream leaves it unpinned: qq\nqq==1.0\n",
			}
			slices.Sort(blocks)
			got, _, err := followUpstream(t, c, releases, strings.Join(blocks, "\n"), p+"\nqq\nneedy\n")
			if !tt.fail {
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"\n" + p + "==2.0\n", "\nqq==2.0\n"} {
					if !strings.Contains("\n"+got, want) {
						t.Errorf("FollowUpstreamRequirements() wrote\n%s\nwant it to hold %q", got, want)
					}
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "pp 3.0 requires qq<2") {
				t.Errorf("FollowUpstreamRequirements() = %v, wrote\n%s\nwant an error naming pp 3.0 requires qq<2", err, got)
			}
		})
	}
}

// TestFollowUpstreamRequirementsStuck has needy need aa>=2 and bb>=2,
// and upstream's own flask==3.1.3 need aa<2 and bb<2: neither can move,
// and the tool fails, naming both and what each cannot meet.
func TestFollowUpstreamRequirementsStuck(t *testing.T) {
	t.Parallel()
	releases := upstreamReleases()
	maps.Copy(releases, map[string]map[string]release{
		"flask": {"3.1.3": {age: 90 * day, requires: []string{"blinker", "aa<2", "bb<2"}}},
		"aa":    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}},
		"bb":    {"1.0": {age: 90 * day}, "2.0": {age: 90 * day}},
		"needy": {"1.0": {age: 90 * day, requires: []string{"aa>=2", "bb>=2"}}},
	})
	c, _ := upstreamPyPI(t, releases)
	pinsTxt := "# upstream leaves it unpinned: aa\naa==1.0\n\n# upstream leaves it unpinned: bb\nbb==1.0\n\n" + upstreamPins
	got, _, err := followUpstream(t, c, releases, pinsTxt, upstreamList+"aa\nbb\nneedy\n")
	if err == nil {
		t.Fatalf("FollowUpstreamRequirements() = nil error, wrote\n%s\nwant one naming aa and bb", got)
	}
	for _, w := range []string{"needy 1.0 requires aa>=2", "flask 3.1.3 requires aa<2", "needy 1.0 requires bb>=2", "flask 3.1.3 requires bb<2"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("FollowUpstreamRequirements() = %v; want it to name %q", err, w)
		}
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
	got, _, err := followUpstream(t, c, releases, upstreamPins, upstreamList+"zzz\n")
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
		name, list, pins string
		releases         map[string]map[string]release
		want             []string
	}{
		{
			// flask needs werkzeug<3.0.1, and upstream now pins 3.0.1
			name:     "needed-pin-against-upstream-pin",
			pins:     withPin(werkzeugNeeded),
			list:     upstreamList + "werkzeug==3.0.1\n",
			releases: map[string]map[string]release{"flask": {"3.1.3": {age: 90 * day, requires: []string{"blinker", "werkzeug<3.0.1"}}}},
			want:     []string{"werkzeug==3.0.1", "flask 3.1.3", "werkzeug<3.0.1"},
		},
		{
			// needy needs inscriptis>=2.7.7, and upstream asks <2.7.7
			name:     "new-against-upstream-range",
			list:     upstreamList + "needy\n",
			releases: map[string]map[string]release{"needy": {"1.0": {age: 90 * day, requires: []string{"inscriptis>=2.7.7"}}}},
			want:     []string{"inscriptis", "needy 1.0", ">=2.7.7", "<2.7.7"},
		},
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
			pinsTxt := tt.pins
			if pinsTxt == "" {
				pinsTxt = upstreamPins
			}
			got, _, err := followUpstream(t, c, releases, pinsTxt, tt.list)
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
	got, notes, err := followUpstream(t, c, upstreamReleases(), upstreamPins, upstreamList)
	if err != nil || got != upstreamPins || len(notes) != 0 || calls.Load() != 0 {
		t.Errorf("FollowUpstreamRequirements() when current = %q, %v, %d PyPI calls; want pins.txt as it was, no note, none", notes, err, calls.Load())
	}
}

// TestEditPinsNoTrailingNewline adds a pin after the last runtime pin of a
// pins.txt whose last line it is, with no newline after it.
func TestEditPinsNoTrailingNewline(t *testing.T) {
	t.Parallel()
	in := "# upstream leaves it unpinned: blinker\nblinker==1.9.0"
	pins, err := ParsePins(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	got, err := editPins([]byte(in), pins, nil, []Pin{{Name: "zzz", Version: "1.0", Note: KindUnpinned + "zzz"}})
	if want := in + "\n\n# upstream leaves it unpinned: zzz\nzzz==1.0"; err != nil || string(got) != want {
		t.Errorf("editPins() = %q, %v; want %q", got, err, want)
	}
}
