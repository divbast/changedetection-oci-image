// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"errors"
	"fmt"
	"strings"
)

// extrasOf is, by the normalised name of each package reqs ask for with
// extras, those extras.
func extrasOf(reqs []Requirement) map[string][]string {
	out := map[string][]string{}
	for _, r := range reqs {
		if r.Extras != "" {
			out[Normalize(r.Name)] = strings.Split(r.Extras, ",")
		}
	}
	return out
}

// withExtras is envs, then a copy of each for every one of extras, judged
// as a package asked for with that extra is.
func withExtras(envs []MarkerEnv, extras []string) []MarkerEnv {
	out := append([]MarkerEnv(nil), envs...)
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

// CheckExtras refuses a lock that leaves out a package an extra of reqs
// asks for, as requests[socks] asks for PySocks. pip check reads no extra,
// so the build would never say so: the package would be missing, and
// what the extra gives with it. Each such package is named, with the
// pins.txt line that adds it.
func CheckExtras(reqs []Requirement, locked []Locked, envs []MarkerEnv) error {
	have := map[string]Locked{}
	for _, l := range locked {
		have[Normalize(l.Name)] = l
	}
	var errs []error
	for _, r := range reqs {
		if r.Extras == "" {
			continue
		}
		l, ok := have[Normalize(r.Name)]
		if !ok {
			continue
		}
		// The platforms as the extras see them, apart from the plain ones
		extraEnvs := withExtras(envs, strings.Split(r.Extras, ","))[len(envs):]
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
			extra, err := anyEnv(marker, extraEnvs)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s requires %q: %w", l.Name, l.Version, entry, err))
				continue
			}
			if plain || !extra {
				continue
			}
			if _, ok := have[Normalize(name)]; !ok {
				errs = append(errs, fmt.Errorf("%s asks for %s%s, which nothing pins, and pip check reads no extra: "+
					"pin it in pins.txt under # %s%s", r, name, spec, KindNeeded, r))
			}
		}
	}
	return errors.Join(errs...)
}
