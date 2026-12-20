// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package playwright

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
)

// releaseTag is a playwright-python release tag: v and three numbers,
// with no pre-release part.
var releaseTag = regexp.MustCompile(`^refs/tags/v(\d+\.\d+\.\d+)$`)

// FollowUpstreamPlaywright returns cf with PLAYWRIGHT_VERSION and
// PLAYWRIGHT_COMMIT moved into the range upstream's Dockerfile, at cf's
// CHANGEDETECTION_COMMIT, asks of playwright, when the version cf names
// is outside it, and a note saying so; dockerfile is upstream's, at that
// commit; cf as it is, and no note, when it is inside. It takes the
// newest playwright-python release tag in that range, and the commit that
// tag names. So a changedetection.io release that moves its range carries
// the move in its own pull request, with everything that follows from the
// new commit: the driver, its checksum and the build's backends, which
// Generate then writes from it, and the bounds. It asks GitHub's API
// nothing when cf is in range.
func FollowUpstreamPlaywright(ctx context.Context, up *Upstream, cf, dockerfile []byte) (out []byte, note string, err error) {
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
	if up.API == nil {
		return nil, "", fmt.Errorf("upstream's Dockerfile asks for %s%s, outside PLAYWRIGHT_VERSION %s, and no GitHub API is given to find a tag in it", playwrightName, spec, version)
	}
	tags, err := rangeTags(ctx, up, spec)
	if err != nil {
		return nil, "", err
	}
	if len(tags) == 0 {
		return nil, "", fmt.Errorf("upstream's Dockerfile asks for %s%s, and no playwright-python tag is in that range yet: "+
			"the pull request stays red until one is", playwrightName, spec)
	}
	t := tags[0]
	if cErr := commitOf(ctx, up, &t); cErr != nil {
		return nil, "", cErr
	}
	if out, err = SetArg(cf, "PLAYWRIGHT_VERSION", t.version); err != nil {
		return nil, "", err
	}
	if out, err = SetArg(out, "PLAYWRIGHT_COMMIT", t.commit); err != nil {
		return nil, "", err
	}
	return out, fmt.Sprintf("upstream's Dockerfile asks for %s%s, so PLAYWRIGHT_VERSION moves from %s to %s, "+
		"the newest playwright-python tag in that range", playwrightName, spec, version, t.version), nil
}

// tagged is one playwright-python release tag: its version, the object
// its ref names, and, once resolved, its commit.
type tagged struct {
	version, sha, kind, commit string
}

// rangeTags returns playwright-python's release tags whose versions meet
// spec, newest first.
func rangeTags(ctx context.Context, up *Upstream, spec string) ([]tagged, error) {
	var refs []struct {
		Ref    string `json:"ref"`
		Object struct {
			SHA  string `json:"sha"`
			Type string `json:"type"`
		} `json:"object"`
	}
	if err := githubAPI(ctx, up, "/repos/"+PlaywrightRepository+"/git/matching-refs/tags/v", &refs); err != nil {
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

// commitOf gives t its commit: the one an annotated tag names, or the
// one a plain tag is.
func commitOf(ctx context.Context, up *Upstream, t *tagged) error {
	switch t.kind {
	case "tag":
		var tag struct {
			Object struct {
				SHA  string `json:"sha"`
				Type string `json:"type"`
			} `json:"object"`
		}
		if err := githubAPI(ctx, up, "/repos/"+PlaywrightRepository+"/git/tags/"+t.sha, &tag); err != nil {
			return err
		}
		if tag.Object.Type != "commit" {
			return fmt.Errorf("playwright-python's tag v%s names a %s, not a commit", t.version, tag.Object.Type)
		}
		t.commit = tag.Object.SHA
	case "commit":
		t.commit = t.sha
	default:
		return fmt.Errorf("playwright-python's tag v%s names a %s, not a commit or a tag", t.version, t.kind)
	}
	if !fullCommit.MatchString(t.commit) {
		return fmt.Errorf("GitHub gave playwright-python's tag v%s no commit", t.version)
	}
	return nil
}

// fullCommit is a full commit SHA, as the Containerfile pins one.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// githubAPI asks GitHub's REST API for path, with up.API.Token when it
// is set, with up's attempts, and decodes the JSON answer into v.
func githubAPI(ctx context.Context, up *Upstream, path string, v any) error {
	header := http.Header{"Accept": {"application/vnd.github+json"}}
	if up.API.Token != "" {
		header.Set("Authorization", "Bearer "+up.API.Token)
	}
	body, err := up.getUpTo(ctx, up.API.Base+path, 8<<20, header)
	if err != nil {
		return fmt.Errorf("GitHub's API: %w", err)
	}
	return json.Unmarshal(body, v)
}
