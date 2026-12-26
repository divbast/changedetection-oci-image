// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package playwright

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultDelays are the waits before the second and third of a fetch's
// three attempts.
var DefaultDelays = []time.Duration{10 * time.Second, 30 * time.Second}

// maxBody bounds what one fetch reads.
const maxBody = 64 << 20

// tryTimeout bounds one attempt.
const tryTimeout = 2 * time.Minute

// Upstream is where the tool reads from, and how.
type Upstream struct {
	// Client fetches every file the tool reads.
	Client *http.Client
	// Delays are the waits between the three attempts: DefaultDelays when
	// nil. Each retry is logged to Log.
	Delays []time.Duration
	Log    io.Writer
	// GitHub serves repositories' files by commit, as
	// https://raw.githubusercontent.com does, and NPM is the npm
	// registry's API.
	GitHub, NPM string
	// API is GitHub's REST API, which FollowUpstreamPlaywright asks for
	// playwright-python's tags, and get for a file GitHub did not serve.
	API *GitHubAPI
	// rawDown is what GitHub's last attempt failed with, once API was
	// asked instead: GitHub is then not asked again.
	rawDown error
}

// errUnavailable is a server that failed every attempt with no answer, a
// 429 or a 5xx.
var errUnavailable = errors.New("no attempt left")

// GitHubAPI is GitHub's REST API at Base, asked with Token when it is
// set.
type GitHubAPI struct {
	Base, Token string
}

// DefaultUpstream fetches from the public servers, writing retries to
// log.
func DefaultUpstream(log io.Writer) *Upstream {
	return &Upstream{
		Client: &http.Client{}, Log: log,
		GitHub: "https://raw.githubusercontent.com", NPM: "https://registry.npmjs.org",
		API: &GitHubAPI{Base: "https://api.github.com"},
	}
}

// get fetches u, with up's attempts: a file GitHub serves from up.API,
// once GitHub was unavailable for them all.
func (up *Upstream) get(ctx context.Context, u string) ([]byte, error) {
	file, onGitHub := strings.CutPrefix(u, up.GitHub+"/")
	if !onGitHub || up.rawDown == nil {
		body, err := up.getUpTo(ctx, u, maxBody, nil)
		if !onGitHub || up.API == nil || !errors.Is(err, errUnavailable) {
			return body, err
		}
		up.rawDown = err
	}
	body, err := up.contents(ctx, file)
	if err != nil {
		return nil, fmt.Errorf("%w; and GitHub's API: %w", up.rawDown, err)
	}
	return body, nil
}

// contents fetches file, <owner>/<repo>/<commit>/<path>, from up.API.
func (up *Upstream) contents(ctx context.Context, file string) ([]byte, error) {
	if up.API.Token == "" {
		return nil, errors.New("not asked for the file, since GITHUB_TOKEN is not set")
	}
	parts := strings.SplitN(file, "/", 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("%s is not <owner>/<repo>/<commit>/<path>", file)
	}
	u := up.API.Base + "/repos/" + parts[0] + "/" + parts[1] + "/contents/" + parts[3] + "?ref=" + url.QueryEscape(parts[2])
	return up.getUpTo(ctx, u, maxBody, http.Header{
		"Accept": {"application/vnd.github.raw+json"}, "Authorization": {"Bearer " + up.API.Token},
	})
}

// getUpTo fetches u, with header, reading at most limit bytes, with up's
// attempts.
func (up *Upstream) getUpTo(ctx context.Context, u string, limit int64, header http.Header) ([]byte, error) {
	var body []byte
	err := up.attempt(ctx, func() (retry bool, err error) {
		body, retry, err = getOnce(ctx, up.Client, u, limit, header)
		return retry, err
	})
	return body, err
}

// attempt runs once: three attempts at most, the second and third after
// up.Delays, each retry logged, while once fails and says to retry, for an
// attempt that failed to connect or that the server answered with a 5xx
// or a 429, and is errUnavailable after the last. Any other failure is
// returned at once.
func (up *Upstream) attempt(ctx context.Context, once func() (retry bool, err error)) error {
	delays := up.Delays
	if delays == nil {
		delays = DefaultDelays
	}
	for n := 0; ; n++ {
		retry, err := once()
		switch {
		case err == nil || !retry:
			return err
		case n == len(delays):
			return fmt.Errorf("%w: %w", errUnavailable, err)
		}
		if up.Log != nil {
			// A log that cannot be written leaves nowhere better to say so
			_, _ = fmt.Fprintf(up.Log, "divbast-playwright: attempt %d of %d failed, retrying in %s: %v\n", n+1, len(delays)+1, delays[n], err)
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(delays[n]):
		}
	}
}

func getOnce(ctx context.Context, client *http.Client, u string, limit int64, header http.Header) (body []byte, retry bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, false, err
	}
	maps.Copy(req.Header, header)
	resp, err := client.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("fetch %s: %w", u, err)
	}
	defer func() { _ = resp.Body.Close() }() // read-only, so nothing to lose
	if resp.StatusCode != http.StatusOK {
		retry = resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return nil, retry, fmt.Errorf("fetch %s: %s", u, resp.Status)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(body)) > limit {
		return nil, false, fmt.Errorf("fetch %s: more than %d bytes", u, limit)
	}
	if err != nil {
		return nil, true, fmt.Errorf("fetch %s: %w", u, err)
	}
	return body, false, nil
}
