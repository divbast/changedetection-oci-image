// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// distExtras is the extras in brackets after a Requires-Dist entry's name.
var distExtras = regexp.MustCompile(`^\s*[A-Za-z0-9][A-Za-z0-9._-]*\s*\[([^\]]*)\]`)

// requiresDistExtras returns the extras a Requires-Dist entry asks of the
// package it names, normalised, as requests[socks] asks socks of requests.
func requiresDistExtras(entry string) []string {
	m := distExtras.FindStringSubmatch(entry)
	if m == nil {
		return nil
	}
	var out []string
	for e := range strings.SplitSeq(m[1], ",") {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, Normalize(e))
		}
	}
	return out
}

// withExtras is envs, then a copy of each for every one of extras, judged
// as a package asked for with that extra is.
func withExtras(envs []MarkerEnv, extras []string) []MarkerEnv {
	out := slices.Clone(envs)
	for _, e := range extras {
		for _, env := range envs {
			d := DistEnv{}
			if env.Dist != nil {
				d = *env.Dist
			}
			d.Extra = e
			env.Dist = &d
			out = append(out, env)
		}
	}
	return out
}

// Extras gives, by the normalised name of each locked package, the extras
// something asks of it: reqs, upstream's requirements, and then every
// Requires-Dist entry of a locked package that its platforms, and the
// extras asked of it so far, take, as requests[socks] asks for
// pysocks[x], until no new extra turns up. Each list is sorted.
func Extras(reqs []Requirement, locked []Locked, envs []MarkerEnv) (map[string][]string, error) {
	asked := map[string][]string{}
	add := func(name string, extras ...string) bool {
		key, grew := Normalize(name), false
		for _, e := range extras {
			if !slices.Contains(asked[key], e) {
				asked[key] = append(asked[key], e)
				grew = true
			}
		}
		slices.Sort(asked[key])
		return grew
	}
	for _, r := range reqs {
		if r.Extras != "" {
			add(r.Name, strings.Split(r.Extras, ",")...)
		}
	}
	for grew := true; grew; {
		grew = false
		var errs []error
		for _, l := range locked {
			for _, entry := range l.Requires {
				extras := requiresDistExtras(entry)
				if len(extras) == 0 {
					continue
				}
				name, _, marker, err := ParseRequiresDist(entry)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s %s: %w", l.Name, l.Version, err))
					continue
				}
				takes, err := anyEnv(marker, withExtras(envs, asked[Normalize(l.Name)]))
				if err != nil {
					errs = append(errs, fmt.Errorf("%s %s requires %q: %w", l.Name, l.Version, entry, err))
					continue
				}
				if takes && add(name, extras...) {
					grew = true
				}
			}
		}
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
	}
	return asked, nil
}

// CheckExtras refuses a lock that leaves out a package an extra asks for,
// with asked the extras each locked package is asked for, as Extras gives
// them: requests[socks] asks for PySocks, and an extra may ask another
// package for an extra of its own. pip check reads no extra, so the build
// would never say so: the package would be missing, and what the extra
// gives with it. Each such package is named, with the pins.txt line that
// adds it.
func CheckExtras(asked map[string][]string, locked []Locked, envs []MarkerEnv) error {
	have := map[string]Locked{}
	for _, l := range locked {
		have[Normalize(l.Name)] = l
	}
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(asked)) {
		l, ok := have[key]
		if !ok {
			continue
		}
		for _, extra := range asked[key] {
			who := l.Name + "[" + extra + "]"
			extraEnvs := withExtras(envs, []string{extra})[len(envs):]
			for _, entry := range l.Requires {
				name, spec, marker, err := ParseRequiresDist(entry)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s %s: %w", l.Name, l.Version, err))
					continue
				}
				plain, err := anyEnv(marker, envs)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s %s requires %q: %w", l.Name, l.Version, entry, err))
					continue
				}
				brought, err := anyEnv(marker, extraEnvs)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s %s requires %q: %w", l.Name, l.Version, entry, err))
					continue
				}
				if plain || !brought {
					continue
				}
				if _, ok := have[Normalize(name)]; !ok {
					errs = append(errs, fmt.Errorf("%s asks for %s%s, which nothing pins, and pip check reads no extra: "+
						"pin it in pins.txt under # %s%s", who, name, spec, KindNeeded, who))
				}
			}
		}
	}
	return errors.Join(errs...)
}
