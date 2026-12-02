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

// The commits of the fixture's playwright-python tags.
const (
	commit1570 = "1570000000000000000000000000000000000000"
	commit1571 = "1571000000000000000000000000000000000000"
	tag1571    = "7a91571000000000000000000000000000000000"
	commit1580 = "1580000000000000000000000000000000000000"
)

// now is the fixture's clock.
var now = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// tagAge is how old each fixture tag is: v1.57.0 a lightweight tag,
// v1.57.1 an annotated one, whose date is its tagger's.
type tagAge struct{ v1570, v1571 time.Duration }

// upstreamAndTags serves upstream's Dockerfile, asking for playwright
// with spec, and GitHub's API for playwright-python's tags, aged as age
// says, and counts the API's requests.
func upstreamAndTags(t *testing.T, spec string, age tagAge) (Sources, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	dockerfile := strings.Replace(dockerfileFixture, "playwright~=1.56.0", "playwright"+spec, 1)
	stamp := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			calls.Add(1)
		}
		var body any
		switch r.URL.Path {
		case "/dgtlmoon/changedetection.io/" + upstreamCommit + "/Dockerfile":
			_, _ = w.Write([]byte(dockerfile))
			return
		case "/api/repos/microsoft/playwright-python/git/matching-refs/tags/v":
			ref := func(name, sha, kind string) map[string]any {
				return map[string]any{"ref": "refs/tags/" + name, "object": map[string]string{"sha": sha, "type": kind}}
			}
			body = []any{
				ref("v1.56.0", playwrightCommit, "commit"), ref("v1.57.0", commit1570, "commit"),
				ref("v1.57.1", tag1571, "tag"), ref("v1.58.0", commit1580, "commit"), ref("v1.57.2-beta", commit1580, "commit"),
			}
		case "/api/repos/microsoft/playwright-python/commits/" + commit1570:
			body = map[string]any{"sha": commit1570, "commit": map[string]any{"committer": map[string]string{"date": stamp(age.v1570)}}}
		case "/api/repos/microsoft/playwright-python/git/tags/" + tag1571:
			body = map[string]any{"tagger": map[string]string{"date": stamp(age.v1571)}, "object": map[string]string{"sha": commit1571, "type": "commit"}}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	return Sources{
		Client: srv.Client(), GitHub: srv.URL, Delays: []time.Duration{},
		API: &GitHubAPI{Base: srv.URL + "/api", Now: func() time.Time { return now }},
	}, &calls
}

// TestFollowUpstreamPlaywright has upstream's Dockerfile move its range
// past the Containerfile's Playwright, as a changedetection.io release
// can: the tool moves PLAYWRIGHT_VERSION and PLAYWRIGHT_COMMIT to the
// newest playwright-python tag in the new range that is at least three
// days old, by the tag's date, so that upstream's own pull request
// carries the move; Beside and the rest then follow from the new commit.
func TestFollowUpstreamPlaywright(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	for _, tt := range []struct {
		name         string
		age          tagAge
		version, sha string
	}{
		// v1.57.1 is a day old: v1.57.0, ten days old, is the newest old enough
		{"newest-too-young", tagAge{v1570: 10 * day, v1571: day}, "1.57.0", commit1570},
		// v1.57.1's tagger date is five days ago: its commit, not its tag object
		{"annotated", tagAge{v1570: 10 * day, v1571: 5 * day}, "1.57.1", commit1571},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			src, _ := upstreamAndTags(t, "~=1.57.0", tt.age)
			got, note, err := FollowUpstreamPlaywright(t.Context(), &src, playwrightCF("1.56.0", "1.56.1", driverSHA512()))
			if err != nil {
				t.Fatal(err)
			}
			want := bytes.Replace(playwrightCF(tt.version, "1.56.1", driverSHA512()), []byte(playwrightCommit), []byte(tt.sha), 1)
			if !bytes.Equal(got, want) {
				t.Errorf("FollowUpstreamPlaywright() wrote\n%s\nwant\n%s", got, want)
			}
			for _, w := range []string{"1.56.0", tt.version, "~=1.57.0"} {
				if !strings.Contains(note, w) {
					t.Errorf("note %q does not name %s", note, w)
				}
			}
		})
	}
}

// TestFollowUpstreamPlaywrightWaits has every tag in upstream's new range
// younger than three days: the tool fails, naming the range and when the
// newest was tagged, so upstream's pull request stays red until one is old
// enough.
func TestFollowUpstreamPlaywrightWaits(t *testing.T) {
	t.Parallel()
	src, _ := upstreamAndTags(t, "~=1.57.0", tagAge{v1570: 2 * 24 * time.Hour, v1571: time.Hour})
	_, _, err := FollowUpstreamPlaywright(t.Context(), &src, playwrightCF("1.56.0", "", ""))
	if err == nil || !strings.Contains(err.Error(), "~=1.57.0") || !strings.Contains(err.Error(), "3 days") || !strings.Contains(err.Error(), "v1.57.1") {
		t.Errorf("FollowUpstreamPlaywright() with every tag in range too young = %v; want an error naming the range, the 3 days and v1.57.1", err)
	}
	src, _ = upstreamAndTags(t, "~=1.59.0", tagAge{v1570: 10 * 24 * time.Hour, v1571: 10 * 24 * time.Hour})
	if _, _, err = FollowUpstreamPlaywright(t.Context(), &src, playwrightCF("1.56.0", "", "")); err == nil || !strings.Contains(err.Error(), "no playwright-python tag") {
		t.Errorf("FollowUpstreamPlaywright() with no tag in range = %v; want an error saying so", err)
	}
}

// TestFollowUpstreamPlaywrightStays leaves a Playwright already in
// upstream's range as it is, and asks GitHub's API nothing.
func TestFollowUpstreamPlaywrightStays(t *testing.T) {
	t.Parallel()
	src, calls := upstreamAndTags(t, "~=1.56.0", tagAge{v1570: 10 * 24 * time.Hour, v1571: 10 * 24 * time.Hour})
	cf := playwrightCF("1.56.0", "1.56.1", driverSHA512())
	got, note, err := FollowUpstreamPlaywright(t.Context(), &src, cf)
	if err != nil || !bytes.Equal(got, cf) || note != "" || calls.Load() != 0 {
		t.Errorf("FollowUpstreamPlaywright() in range = %q, %v, %d API calls; want the Containerfile as it was, no note, none", note, err, calls.Load())
	}
}
