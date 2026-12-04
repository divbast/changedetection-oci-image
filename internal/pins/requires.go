// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ReleaseAge is how old a PyPI release must be before
// FollowPlaywrightRequirements, FollowBuildRequirements or
// FollowUpstreamRequirements takes it: the three days Renovate waits on
// every input divbast does not publish.
const ReleaseAge = 72 * time.Hour

// finalRelease is a version with no pre-release, post-release or local
// part, the only kind FollowPlaywrightRequirements takes.
var finalRelease = regexp.MustCompile(`^\d+(\.\d+)*$`)

// FollowPlaywrightRequirements returns pinsTxt with each runtime pin that
// project, playwright-python's pyproject.toml from where, requires at a
// version the pin is not, moved to the newest release on PyPI that meets
// Playwright's requirement, what upstream's reqs ask of it, and what every
// package of locked asks of it, and that is at least ReleaseAge old by its
// upload; and a note for each move. Playwright is built from its tag, so
// the lock holds no metadata of it, and the bounds that would let
// Renovate move such a pin are held to the old Playwright on main: a
// playwright-python pull request whose new tag asks for more carries the
// move itself, and the locks Generate then writes from it. A requirement
// no pins.txt pin is for is left to the check that the lock meets it. With
// no release old enough, it fails, naming the newest, so that pull request
// stays red until one is. It asks PyPI nothing when every pin meets
// Playwright.
func FollowPlaywrightRequirements(ctx context.Context, c *PyPI, pinsTxt []byte, pins []Pin, project []byte, where string,
	reqs []Requirement, locked []Locked, envs []MarkerEnv,
) (out []byte, notes []string, err error) {
	deps, ok := dependencies(project)
	if !ok {
		return nil, nil, fmt.Errorf("%s holds no dependencies = [...] array this tool reads, so nothing says what Playwright requires", where)
	}
	out = pinsTxt
	var askers map[string][]ask
	for _, q := range quoted.FindAllSubmatch(deps, -1) {
		name, spec, marker, perr := ParseRequiresDist(string(q[1]) + string(q[2]))
		if perr != nil {
			return nil, nil, fmt.Errorf("%s: %w", where, perr)
		}
		takes, merr := anyEnv(marker, envs)
		if merr != nil {
			return nil, nil, fmt.Errorf("%s: %w", where, merr)
		}
		i := slices.IndexFunc(pins, func(p Pin) bool { return p.DepType() == DepRuntime && Normalize(p.Name) == Normalize(name) })
		if !takes || spec == "" || i < 0 {
			continue
		}
		p := pins[i]
		if met, serr := Satisfies(p.Version, spec); serr != nil || met {
			if serr != nil {
				return nil, nil, fmt.Errorf("%s requires %s%s: %w", where, name, spec, serr)
			}
			continue
		}
		if askers == nil {
			if askers, err = asked(locked, envs, nil); err != nil {
				return nil, nil, err
			}
		}
		specs := []string{spec}
		for _, r := range reqs {
			if Normalize(r.Name) == Normalize(name) && r.Specifier != "" {
				specs = append(specs, r.Specifier)
			}
		}
		for _, a := range askers[Normalize(name)] {
			if Normalize(a.name) != playwrightName {
				specs = append(specs, a.spec)
			}
		}
		version, cerr := newestMeeting(ctx, c, p.Name, specs)
		if cerr != nil {
			return nil, nil, fmt.Errorf("playwright-python requires %s%s, and pins.txt line %d pins %s: %w", name, spec, p.Line, p.Version, cerr)
		}
		if out, err = setPinLine(out, p.Line, p.Name, version); err != nil {
			return nil, nil, err
		}
		notes = append(notes, fmt.Sprintf("playwright-python requires %s%s, so pins.txt line %d moves %s from %s to %s, "+
			"the newest release that meets it and is at least 3 days old", name, spec, p.Line, p.Name, p.Version, version))
	}
	return out, notes, nil
}

// newestMeeting returns the newest final release of name on PyPI that
// meets every one of specs, is not yanked, and was uploaded at least
// ReleaseAge ago, or an error naming the newest that meets them when none
// is old enough.
func newestMeeting(ctx context.Context, c *PyPI, name string, specs []string) (string, error) {
	body, err := get(ctx, c.Client, c.Base+"/pypi/"+url.PathEscape(Normalize(name))+"/json", c.Delays)
	if err != nil {
		return "", err
	}
	var doc struct {
		Releases map[string][]uploaded `json:"releases"`
	}
	if err = json.Unmarshal(body, &doc); err != nil {
		return "", fmt.Errorf("PyPI's answer for %s is no release list: %w", name, err)
	}
	type release struct {
		version  string
		uploaded time.Time
	}
	var meeting []release
	for v, files := range doc.Releases {
		if !finalRelease.MatchString(v) || len(files) == 0 || slices.ContainsFunc(files, func(f uploaded) bool { return f.Yanked }) {
			continue
		}
		all := true
		for _, s := range specs {
			ok, serr := Satisfies(v, s)
			if serr != nil {
				return "", serr
			}
			all = all && ok
		}
		if !all {
			continue
		}
		first := files[0].Uploaded
		for _, f := range files {
			if f.Uploaded.Before(first) {
				first = f.Uploaded
			}
		}
		meeting = append(meeting, release{v, first})
	}
	var errs []error
	slices.SortFunc(meeting, func(a, b release) int {
		order, cerr := compareVersions(b.version, a.version)
		errs = append(errs, cerr)
		return order
	})
	if sortErr := errors.Join(errs...); sortErr != nil {
		return "", sortErr
	}
	clock := c.Now
	if clock == nil {
		clock = time.Now
	}
	for _, r := range meeting {
		if clock().Sub(r.uploaded) >= ReleaseAge {
			return r.version, nil
		}
	}
	meets := ""
	if len(specs) > 0 {
		meets = " that meets " + strings.Join(specs, " and ")
	}
	if len(meeting) == 0 {
		return "", fmt.Errorf("no release of %s on PyPI%s, final and not yanked", name, meets)
	}
	return "", fmt.Errorf("no release of %s%s is 3 days old yet: the newest, %s, was uploaded at %s; "+
		"the pull request stays red until one is, and passes once this runs again",
		name, meets, meeting[0].version, meeting[0].uploaded.Format(time.RFC3339))
}

// uploaded is one file of a release, as PyPI's release list gives it.
type uploaded struct {
	Uploaded time.Time `json:"upload_time_iso_8601"`
	Yanked   bool      `json:"yanked"`
}

// setPinLine returns pinsTxt with its line'th line, the pin of name, set
// to name==version.
func setPinLine(pinsTxt []byte, line int, name, version string) ([]byte, error) {
	lines := bytes.Split(pinsTxt, []byte("\n"))
	if line < 1 || line > len(lines) || !bytes.HasPrefix(lines[line-1], []byte(name+"==")) {
		return nil, fmt.Errorf("pins.txt line %d is not the pin of %s", line, name)
	}
	lines[line-1] = []byte(name + "==" + version)
	return bytes.Join(lines, []byte("\n")), nil
}
