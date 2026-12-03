// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

// BuildAskers returns, for each package of locked the lock builds from
// source, and for Playwright, which the image builds from its tag at
// version, the package as an asker whose Requires are what its
// [build-system] requires asks of the venv it builds in, and what a build
// hook the Containerfile turns on asks beside it (HookRequires): from
// sdists, each one's source release by its normalised name, and from
// playwright, playwright-python's pyproject.toml. A requirement of a package pinned for that
// package's build alone (# builds <package> alone) is left out: that pin
// answers it, and SetScopeBackends and backendsMeet hold it there. What
// is left is asked of build.lock's pins, which every build venv takes. A
// source release with no pyproject.toml, or one with no [build-system]
// requires, asks nothing of them. They come in the order of their
// normalised names.
func BuildAskers(locked []Locked, sdists map[string]Sdist, pins []Pin, playwright []byte, version string) ([]Locked, error) {
	type built struct {
		name, version string
		project       []byte
		hook          []string
	}
	all := []built{{playwrightName, version, playwright, nil}}
	for _, l := range locked {
		if l.FromSource {
			s := sdists[Normalize(l.Name)]
			hook, err := HookRequires(l.Name, s)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", l.Name, l.Version, err)
			}
			all = append(all, built{l.Name, l.Version, s.Project, hook})
		}
	}
	slices.SortFunc(all, func(a, b built) int { return cmp.Compare(Normalize(a.name), Normalize(b.name)) })
	var out []Locked
	for _, b := range all {
		var entries []string
		if reqs, ok := array(b.project, buildRequires); ok {
			for _, q := range quoted.FindAllSubmatch(reqs, -1) {
				entries = append(entries, string(q[1])+string(q[2]))
			}
		}
		scope := Normalize(b.name)
		l := Locked{Name: b.name, Version: b.version}
		for _, entry := range append(entries, b.hook...) {
			name, _, _, err := ParseRequiresDist(entry)
			if err != nil {
				return nil, fmt.Errorf("%s %s's [build-system]: %w", b.name, b.version, err)
			}
			if slices.ContainsFunc(pins, func(p Pin) bool { return p.Scope == scope && Normalize(p.Name) == Normalize(name) }) {
				continue
			}
			l.Requires = append(l.Requires, entry)
		}
		if len(l.Requires) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// FollowBuildRequirements returns pinsTxt with each build.lock pin that a
// build of builds, as BuildAskers gives them, asks for at a version the
// pin is not, moved to the newest release on PyPI that meets what every
// build asks of it and what each package of backends, build.lock's,
// requires of it, that is not yanked, and that is at least ReleaseAge old
// by its upload; and a note for each move. A source release's own build
// requirements are in its archive alone, which the bounds read from the
// release main's lock takes: so the pull request that moves a package to a
// release asking for a newer backend carries the backend's move itself, as
// Renovate, held by main's bounds, would never propose it. A pin no build
// asks more of is left to Renovate. With no release old enough, it fails,
// naming the newest, so that pull request stays red until one is. It asks
// PyPI nothing when every pin meets every build.
func FollowBuildRequirements(ctx context.Context, c *PyPI, pinsTxt []byte, pins []Pin, builds, backends []Locked, envs []MarkerEnv) (out []byte, notes []string, err error) {
	asks, err := asked(builds, envs, nil)
	if err != nil {
		return nil, nil, err
	}
	out = pinsTxt
	var needs map[string][]ask
	for _, p := range pins {
		if p.Kind != KindBuild || p.Scope != "" {
			continue
		}
		key := Normalize(p.Name)
		var unmet []string
		for _, a := range asks[key] {
			ok, serr := Satisfies(p.Version, a.spec)
			if serr != nil {
				return nil, nil, fmt.Errorf("%s %s's build requires %s%s: %w", a.name, a.version, p.Name, a.spec, serr)
			}
			if !ok {
				unmet = append(unmet, fmt.Sprintf("%s %s's build requires %s%s", a.name, a.version, p.Name, a.spec))
			}
		}
		if len(unmet) == 0 {
			continue
		}
		if needs == nil {
			if needs, err = asked(backends, envs, nil); err != nil {
				return nil, nil, err
			}
		}
		var specs []string
		for _, a := range slices.Concat(asks[key], needs[key]) {
			specs = append(specs, a.spec)
		}
		version, cerr := newestMeeting(ctx, c, p.Name, specs)
		if cerr != nil {
			return nil, nil, fmt.Errorf("%s, and pins.txt line %d pins %s: %w", strings.Join(unmet, "; "), p.Line, p.Version, cerr)
		}
		if out, err = setPinLine(out, p.Line, p.Name, version); err != nil {
			return nil, nil, err
		}
		notes = append(notes, fmt.Sprintf("%s, so pins.txt line %d moves %s from %s to %s, "+
			"the newest release that meets every build that asks for it and is at least 3 days old", strings.Join(unmet, "; "), p.Line, p.Name, p.Version, version))
	}
	return out, notes, nil
}
