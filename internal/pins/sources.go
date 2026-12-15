// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// SourcesPath is where the app's Python requirements come from, by its
// path in the repository.
const SourcesPath = "python/sources.toml"

// Sources is python/sources.toml: what the image's Python packages are
// resolved from, and how some of them are built.
type Sources struct {
	// Requirements are the URLs of upstream's own requirements files, each
	// https, at a full commit, with the Containerfile's ARGs as ${NAME}.
	Requirements []string `toml:"requirements"`
	// Extra are the requirements the app adds to upstream's, each with the
	// reason it is there.
	Extra []Extra `toml:"extra"`
	// LeaveOut are the packages upstream's requirements name that the
	// image does not install, each with the reason.
	LeaveOut []Named `toml:"leave_out"`
	// Drop are the packages a package of the set requires but never
	// imports, which the image does not install, each with the reason.
	Drop []Named `toml:"drop"`
	// Build are the build backends the source releases need, which never
	// ship: the dependency group build.
	Build []string `toml:"build"`
	// Alone are the packages whose source release asks, in its
	// [build-system], for a backend at a version no other build takes,
	// each with the reason: each builds in a venv of its own, build's
	// backends with those it pins with == over them, the dependency group
	// build-<name>.
	Alone []Named `toml:"alone"`
	// Wheels are the packages the image takes PyPI's compiled wheels of,
	// one for each architecture, rather than building their source
	// releases, each with the reason.
	Wheels []Named `toml:"wheels"`
}

// Extra is one requirement the app adds, and why.
type Extra struct {
	Requirement string `toml:"requirement"`
	Reason      string `toml:"reason"`
}

// Named is one package, by its name, and why it is listed.
type Named struct {
	Name   string `toml:"name"`
	Reason string `toml:"reason"`
}

// packageName is a package's name, as a requirement starts with it.
var packageName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// sourcesKeys are sources.toml's keys, each required, in the order an
// error names them.
var sourcesKeys = []string{"requirements", "extra", "leave_out", "drop", "build", "alone", "wheels"}

// ParseSources reads python/sources.toml. A key it does not know, a
// missing list, or an extra, a leave_out, a drop, an alone or a wheels
// entry with no reason is an error, since a typo would otherwise drop,
// keep or build a requirement another way without a word.
func ParseSources(data []byte) (Sources, error) {
	var s Sources
	md, err := toml.Decode(string(data), &s)
	if err != nil {
		return Sources{}, fmt.Errorf("%s: %w", SourcesPath, err)
	}
	var errs []error
	if keys := md.Undecoded(); len(keys) > 0 {
		names := make([]string, 0, len(keys))
		for _, k := range keys {
			names = append(names, k.String())
		}
		errs = append(errs, fmt.Errorf("%s: unknown key(s) %s: it holds %s alone", SourcesPath, strings.Join(names, ", "), strings.Join(sourcesKeys, ", ")))
	}
	for _, key := range sourcesKeys {
		if !md.IsDefined(key) {
			errs = append(errs, fmt.Errorf("%s: no %s: write %s = [] when there is none", SourcesPath, key, key))
		}
	}
	for i, e := range s.Extra {
		if strings.TrimSpace(e.Requirement) == "" || strings.TrimSpace(e.Reason) == "" {
			errs = append(errs, fmt.Errorf("%s: extra %d needs both a requirement and the reason it is there", SourcesPath, i+1))
		}
	}
	for key, list := range map[string][]Named{"leave_out": s.LeaveOut, "drop": s.Drop, "alone": s.Alone, "wheels": s.Wheels} {
		for i, n := range list {
			if !packageName.MatchString(n.Name) || strings.TrimSpace(n.Reason) == "" {
				errs = append(errs, fmt.Errorf("%s: %s %d needs both a package's name and the reason it is there", SourcesPath, key, i+1))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Sources{}, err
	}
	return s, nil
}
