// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"time"
)

// PlaywrightTagAge is how old a playwright-python tag must be before
// FollowUpstreamPlaywright takes it: the three days Renovate waits on
// every input divbast does not publish.
const PlaywrightTagAge = 72 * time.Hour

// releaseTag is a playwright-python release tag: v and three numbers,
// with no pre-release part.
var releaseTag = regexp.MustCompile(`^refs/tags/v(\d+\.\d+\.\d+)$`)

// FollowUpstreamPlaywright returns cf with PLAYWRIGHT_VERSION and
// PLAYWRIGHT_COMMIT moved into the range upstream's Dockerfile, at cf's
// CHANGEDETECTION_COMMIT, asks of playwright, when the version cf names
// is outside it, and a note saying so; cf as it is, and no note, when it
// is inside. It takes the newest playwright-python release tag in that
// range that is at least PlaywrightTagAge old, by the tag's own date: an
// annotated tag's tagger's, or a plain tag's commit's committer's. So a
// changedetection.io release that moves its range carries the move in
// its own pull request, with everything that follows from the new commit:
// the driver, its checksum and the build's backends, which Generate then
// writes from it, and the bounds. With no tag in the range old enough, it
// fails, naming the newest and when it was tagged, so that pull request
// stays red until one is. It asks GitHub's API nothing when cf is in
// range.
func FollowUpstreamPlaywright(ctx context.Context, src *Sources, cf []byte) (out []byte, note string, err error) {
	dockerfileURL, err := Expand(cf, src.GitHub+upstreamDockerfile)
	if err != nil {
		return nil, "", err
	}
	dockerfile, err := get(ctx, src.Client, dockerfileURL, src.Delays)
	if err != nil {
		return nil, "", err
	}
	spec, err := UpstreamRange(dockerfile, playwrightName)
	if err != nil {
		return nil, "", err
	}
	version, err := arg(cf, "PLAYWRIGHT_VERSION")
	if err != nil {
		return nil, "", err
	}
	if version != "" {
		if in, sErr := Satisfies(version, spec); sErr == nil && in {
			return cf, "", nil
		}
	}
	if src.API == nil {
		return nil, "", fmt.Errorf("upstream's Dockerfile asks for %s%s, outside PLAYWRIGHT_VERSION %s, and no GitHub API is given to find a tag in it", playwrightName, spec, version)
	}
	tags, err := rangeTags(ctx, src, spec)
	if err != nil {
		return nil, "", err
	}
	if len(tags) == 0 {
		return nil, "", fmt.Errorf("upstream's Dockerfile asks for %s%s, and no playwright-python tag is in that range yet: "+
			"the pull request stays red until one is", playwrightName, spec)
	}
	clock := src.API.Now
	if clock == nil {
		clock = time.Now
	}
	var newest tagged
	for i := range tags {
		t := &tags[i]
		if dErr := dated(ctx, src, t); dErr != nil {
			return nil, "", dErr
		}
		if i == 0 {
			newest = *t
		}
		if clock().Sub(t.date) < PlaywrightTagAge {
			continue
		}
		if out, err = SetArg(cf, "PLAYWRIGHT_VERSION", t.version); err == nil {
			out, err = SetArg(out, "PLAYWRIGHT_COMMIT", t.commit)
		}
		if err != nil {
			return nil, "", err
		}
		return out, fmt.Sprintf("upstream's Dockerfile asks for %s%s, so PLAYWRIGHT_VERSION moves from %s to %s, "+
			"the newest playwright-python tag in that range at least 3 days old", playwrightName, spec, version, t.version), nil
	}
	return nil, "", fmt.Errorf("upstream's Dockerfile asks for %s%s, and no playwright-python tag in that range is 3 days old yet: "+
		"the newest, v%s, was tagged at %s; the pull request stays red until one is, and passes once this runs again",
		playwrightName, spec, newest.version, newest.date.Format(time.RFC3339))
}

// tagged is one playwright-python release tag: its version, the object
// its ref names, and, once dated, its commit and date.
type tagged struct {
	version, sha, kind, commit string
	date                       time.Time
}

// rangeTags returns playwright-python's release tags whose versions meet
// spec, newest first.
func rangeTags(ctx context.Context, src *Sources, spec string) ([]tagged, error) {
	var refs []struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA  string `json:"sha"`
			Type string `json:"type"`
		} `json:"object"`
	}
	if err := githubAPI(ctx, src, "/repos/"+PlaywrightRepository+"/git/matching-refs/tags/v", &refs); err != nil {
		return nil, err
	}
	var out []tagged
	for _, r := range refs {
		m := releaseTag.FindStringSubmatch(r.Ref)
		if m == nil {
			continue
		}
		in, err := Satisfies(m[1], spec)
		if err != nil {
			return nil, err
		}
		if in {
			out = append(out, tagged{version: m[1], sha: r.Object.SHA, kind: r.Object.Type})
		}
	}
	var errs []error
	slices.SortFunc(out, func(a, b tagged) int {
		c, err := compareVersions(b.version, a.version)
		errs = append(errs, err)
		return c
	})
	return out, errors.Join(errs...)
}

// dated gives t its commit and date: an annotated tag's tagger date and
// the commit it names, or a plain tag's commit and its committer date.
func dated(ctx context.Context, src *Sources, t *tagged) error {
	switch t.kind {
	case "tag":
		var tag struct {
			Tagger struct {
				Date time.Time `json:"date"`
			} `json:"tagger"`
			Object struct {
				SHA  string `json:"sha"`
				Type string `json:"type"`
			} `json:"object"`
		}
		if err := githubAPI(ctx, src, "/repos/"+PlaywrightRepository+"/git/tags/"+t.sha, &tag); err != nil {
			return err
		}
		if tag.Object.Type != "commit" {
			return fmt.Errorf("playwright-python's tag v%s names a %s, not a commit", t.version, tag.Object.Type)
		}
		t.commit, t.date = tag.Object.SHA, tag.Tagger.Date
	case "commit":
		var c struct {
			SHA    string `json:"sha"`
			Commit struct {
				Committer struct {
					Date time.Time `json:"date"`
				} `json:"committer"`
			} `json:"commit"`
		}
		if err := githubAPI(ctx, src, "/repos/"+PlaywrightRepository+"/commits/"+t.sha, &c); err != nil {
			return err
		}
		t.commit, t.date = c.SHA, c.Commit.Committer.Date
	default:
		return fmt.Errorf("playwright-python's tag v%s names a %s, not a commit or a tag", t.version, t.kind)
	}
	if !fullCommit.MatchString(t.commit) || t.date.IsZero() {
		return fmt.Errorf("GitHub gave playwright-python's tag v%s no commit or no date", t.version)
	}
	return nil
}

// fullCommit is a full commit SHA, as the Containerfile pins one.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// githubAPI asks GitHub's REST API for path, with src.GitHubToken when
// it is set, and decodes the JSON answer into v.
func githubAPI(ctx context.Context, src *Sources, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.API.Base+path, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if src.API.Token != "" {
		req.Header.Set("Authorization", "Bearer "+src.API.Token)
	}
	resp, err := src.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub's API answered %s for %s", resp.Status, path)
	}
	return json.Unmarshal(body, v)
}
