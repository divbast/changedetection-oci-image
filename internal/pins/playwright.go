// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// What changedetection.io installs beside its requirements.txt, from its
// Dockerfile: Playwright, which the image builds from playwright-python's
// tag, and OpenCV, which pins.txt pins.
const (
	playwrightName = "playwright"
	opencvName     = "opencv-python-headless"
)

// Where Beside reads upstream's Dockerfile and playwright-python's
// setup.py, under Sources.GitHub, each at the commit the Containerfile's
// ARG names.
const (
	upstreamDockerfile = "/dgtlmoon/changedetection.io/${CHANGEDETECTION_COMMIT}/Dockerfile"
	playwrightSetup    = "/microsoft/playwright-python/${PLAYWRIGHT_COMMIT}/setup.py"
	playwrightProject  = "/microsoft/playwright-python/${PLAYWRIGHT_COMMIT}/pyproject.toml"
)

// PlaywrightRepository is the repository whose tags renovate.json's
// manager for PLAYWRIGHT_VERSION reads, by this depName.
const PlaywrightRepository = "microsoft/playwright-python"

// PlaywrightTags returns the rule that holds Renovate's proposals of
// playwright-python's tags to the range upstream's Dockerfile asks of
// playwright, at the Containerfile's CHANGEDETECTION_COMMIT: without it,
// Renovate would propose a tag outside that range, whose pull request
// this tool then fails. It follows upstream's range, in upstream's own
// pull request.
func PlaywrightTags(ctx context.Context, src *Sources, cf []byte) (TagBound, error) {
	dockerfileURL, err := Expand(cf, src.GitHub+upstreamDockerfile)
	if err != nil {
		return TagBound{}, err
	}
	dockerfile, err := get(ctx, src.Client, dockerfileURL, src.Delays)
	if err != nil {
		return TagBound{}, err
	}
	spec, err := UpstreamRange(dockerfile, playwrightName)
	if err != nil {
		return TagBound{}, err
	}
	allowed, err := TagPattern(spec)
	if err != nil {
		return TagBound{}, fmt.Errorf("%s: %w", dockerfileURL, err)
	}
	return TagBound{DepName: PlaywrightRepository, Package: playwrightName, Spec: spec, Allowed: allowed}, nil
}

// The npm package that is Playwright's driver, which the build puts in
// playwright-python's driver/package, checked by its sha512.
const driverPackage = "playwright-core"

// The Containerfile's ARGs Beside writes: the driver's version and the
// sha512 of its npm tarball, in hex. Each must be a line of its own.
const (
	DriverVersionArg = "PLAYWRIGHT_DRIVER_VERSION"
	DriverSHA512Arg  = "PLAYWRIGHT_CORE_SHA512"
)

// dockerfileRequirement is a requirement a Dockerfile's pip or uv names
// on a command line: a name and its specifier, bare or in quotes.
var dockerfileRequirement = regexp.MustCompile(`(?m)(?:^|[\s"'])([A-Za-z0-9][A-Za-z0-9._-]*)((?:~=|==|!=|>=|<=|<|>)[^\s"'\\;]+)`)

// UpstreamRange returns the one specifier the Dockerfile asks of name, a
// package it installs beside its requirements, such as "~=1.56.0" for
// playwright~=1.56.0. A Dockerfile that asks nothing of name, or more than
// one thing, is an error: the tool would be guessing.
func UpstreamRange(dockerfile []byte, name string) (string, error) {
	var found []string
	for _, m := range dockerfileRequirement.FindAllSubmatch(dockerfile, -1) {
		if Normalize(string(m[1])) == Normalize(name) && !slices.Contains(found, string(m[2])) {
			found = append(found, string(m[2]))
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("upstream's Dockerfile must ask one version range of %s, and asks %d: %q", name, len(found), found)
	}
	return found[0], nil
}

// driverVersion is setup.py's driver_version = "<version>" line.
var driverVersion = regexp.MustCompile(`(?m)^driver_version\s*=\s*["']([0-9A-Za-z.+-]+)["']\s*$`)

// DriverVersion returns the version of Playwright's driver that
// playwright-python's setup.py bundles, which is not the Python package's
// own: playwright-python 1.56.0 bundles driver 1.56.1.
func DriverVersion(setup []byte) (string, error) {
	m := driverVersion.FindAllSubmatch(setup, -1)
	if len(m) != 1 {
		return "", fmt.Errorf("playwright-python's setup.py must hold one driver_version = \"<version>\" line, not %d", len(m))
	}
	return string(m[0][1]), nil
}

// Beside checks what upstream's Dockerfile, at the commit the Containerfile
// cf pins, installs beside its requirements, and returns cf with the
// Playwright driver's ARGs written:
//   - PLAYWRIGHT_VERSION, the playwright-python tag the image builds, must
//     meet the range the Dockerfile asks of playwright;
//   - pins.txt must pin opencv-python-headless, within the range the
//     Dockerfile asks of it;
//   - the lock must hold each package playwright-python's pyproject.toml
//     at PLAYWRIGHT_COMMIT requires, at a release that meets it: the image
//     builds Playwright outside the lock, so nothing else holds its
//     requirements to the lock's releases before the build;
//   - Playwright's build venv, build.lock's pins with pins.txt's for
//     Playwright's build alone over them, must hold each package that
//     pyproject.toml's [build-system] requires asks for, at a version that
//     meets it, as the build's --check-build-dependencies will ask;
//   - PLAYWRIGHT_DRIVER_VERSION is set to the driver_version of
//     playwright-python's setup.py at PLAYWRIGHT_COMMIT, and
//     PLAYWRIGHT_CORE_SHA512 to the sha512, in hex, npm's dist.integrity
//     gives for that playwright-core release.
//
// Every failed check is an error, all of them joined.
func Beside(ctx context.Context, src *Sources, cf []byte, pins []Pin, locked []Locked, envs []MarkerEnv) ([]byte, error) {
	dockerfileURL, err := Expand(cf, src.GitHub+upstreamDockerfile)
	if err != nil {
		return nil, err
	}
	dockerfile, err := get(ctx, src.Client, dockerfileURL, src.Delays)
	if err != nil {
		return nil, err
	}
	var errs []error
	version, err := arg(cf, "PLAYWRIGHT_VERSION")
	errs = append(errs, err, within(dockerfile, playwrightName, version, "the Containerfile's PLAYWRIGHT_VERSION"))
	i := slices.IndexFunc(pins, func(p Pin) bool { return Normalize(p.Name) == opencvName })
	if i < 0 {
		errs = append(errs, fmt.Errorf("upstream's Dockerfile installs %s beside its requirements, and pins.txt pins none: pin it under # %s<why>", opencvName, KindNeeded))
	} else {
		errs = append(errs, within(dockerfile, opencvName, pins[i].Version, fmt.Sprintf("pins.txt line %d", pins[i].Line)))
	}
	project, projectURL, err := playwrightProjectFile(ctx, src, cf)
	if err != nil {
		return nil, err
	}
	errs = append(errs, lockedMeets(project, projectURL, locked, envs), backendsMeet(project, projectURL, pins, PlaywrightScope, envs))
	if checkErr := errors.Join(errs...); checkErr != nil {
		return nil, checkErr
	}

	setupURL, err := Expand(cf, src.GitHub+playwrightSetup)
	if err != nil {
		return nil, err
	}
	setup, err := get(ctx, src.Client, setupURL, src.Delays)
	if err != nil {
		return nil, err
	}
	driver, err := DriverVersion(setup)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", setupURL, err)
	}
	sum, err := npmSHA512(ctx, src, driverPackage, driver)
	if err != nil {
		return nil, err
	}
	out, err := SetArg(cf, DriverVersionArg, driver)
	if err != nil {
		return nil, err
	}
	return SetArg(out, DriverSHA512Arg, sum)
}

// within checks version, from what, meets the range the Dockerfile asks of
// name, naming both when it does not.
func within(dockerfile []byte, name, version, what string) error {
	if version == "" {
		return fmt.Errorf("%s is empty, so nothing says which %s the image builds: set it to a release in the range upstream's Dockerfile asks", what, name)
	}
	spec, err := UpstreamRange(dockerfile, name)
	if err != nil {
		return err
	}
	ok, err := Satisfies(version, spec)
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w", name, err)
	case !ok:
		return fmt.Errorf("%s gives %s %s, which upstream's Dockerfile does not install: it asks for %s%s", what, name, version, name, spec)
	}
	return nil
}

// projectDependencies opens pyproject.toml's dependencies array, and
// buildRequires the requires array of its [build-system] table: the first
// key of that name after the table's header, before any other table.
var (
	projectDependencies = regexp.MustCompile(`(?m)^dependencies\s*=\s*\[`)
	buildRequires       = regexp.MustCompile(`\[build-system\][ \t]*\r?\n(?:\r?\n|[^\[\r\n][^\n]*\n)*?requires\s*=\s*\[`)
)

// dependencies returns the body of project's dependencies array, up to the
// ] that closes it outside any quoted string, or false when there is none.
func dependencies(project []byte) ([]byte, bool) {
	return array(project, projectDependencies)
}

// array returns the body of the TOML array opener opens in project, up to
// the ] that closes it outside any quoted string, with its comments left
// out, or false when there is none. A comment runs from a # outside any
// quoted string to the line's end, so a quote or a bracket in one is no
// part of the array.
func array(project []byte, opener *regexp.Regexp) ([]byte, bool) {
	loc := opener.FindIndex(project)
	if loc == nil {
		return nil, false
	}
	var out []byte
	var quote byte
	comment := false
	for _, c := range project[loc[1]:] {
		switch {
		case comment:
			if c != '\n' {
				continue
			}
			comment = false
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			comment = true
			continue
		case c == ']':
			return out, true
		}
		out = append(out, c)
	}
	return nil, false
}

// quoted is one quoted string of a TOML array.
var quoted = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)

// lockedMeets checks locked holds each package project, playwright-python's
// pyproject.toml, from where, requires on any of envs, at a release that
// meets the requirement. A pyproject.toml with no dependencies array is an
// error, never read as one that requires nothing.
func lockedMeets(project []byte, where string, locked []Locked, envs []MarkerEnv) error {
	deps, ok := dependencies(project)
	if !ok {
		return fmt.Errorf("%s holds no dependencies = [...] array this tool reads, so nothing says what Playwright requires", where)
	}
	have := map[string]Locked{}
	for _, l := range locked {
		have[Normalize(l.Name)] = l
	}
	var errs []error
	for _, q := range quoted.FindAllSubmatch(deps, -1) {
		entry := string(q[1]) + string(q[2])
		name, spec, marker, err := ParseRequiresDist(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
			continue
		}
		takes, err := anyEnv(marker, envs)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s requires %q: %w", where, entry, err))
			continue
		}
		if !takes {
			continue
		}
		l, ok := have[Normalize(name)]
		if !ok {
			errs = append(errs, fmt.Errorf("playwright-python requires %s%s, which the lock leaves out: pin it in pins.txt under # %splaywright", name, spec, KindNeeded))
			continue
		}
		if spec == "" {
			continue
		}
		if ok, err = Satisfies(l.Version, spec); err != nil || !ok {
			errs = append(errs, errors.Join(err, fmt.Errorf("playwright-python requires %s%s, and the lock holds %s %s: pin a release that meets it", name, spec, l.Name, l.Version)))
		}
	}
	return errors.Join(errs...)
}

// PlaywrightAsker returns Playwright, at version, as a package of the
// lock's whose Requires-Dist is what project, playwright-python's
// pyproject.toml, from where, requires: the image builds Playwright from
// its tag, so the lock holds no release of it whose metadata Bounds could
// read, and Bounds takes it as one more asker, so Renovate proposes no
// pyee or greenlet that Playwright would refuse. A pyproject.toml with no
// dependencies array is an error.
func PlaywrightAsker(project []byte, where, version string) (Locked, error) {
	deps, ok := dependencies(project)
	if !ok {
		return Locked{}, fmt.Errorf("%s holds no dependencies = [...] array this tool reads, so nothing says what Playwright requires", where)
	}
	l := Locked{Name: playwrightName, Version: version}
	for _, q := range quoted.FindAllSubmatch(deps, -1) {
		l.Requires = append(l.Requires, string(q[1])+string(q[2]))
	}
	return l, nil
}

// scopeLine is a pins.txt pin under a "# builds <scope> alone" comment:
// the comment line, then the pin's name.
var scopeLine = regexp.MustCompile(`(?m)^(# builds ([A-Za-z0-9][A-Za-z0-9._-]*) alone\b[^\n]*\n)([A-Za-z0-9][A-Za-z0-9._-]*)==\S+$`)

// SetScopeBackends returns pinsTxt with each pin for scope's build alone,
// under a "# builds <scope> alone" comment, that names a package project,
// scope's pyproject.toml, asks for with == in its [build-system] requires
// set to that version: so an update of scope moves the backends its own
// build asks for in the same pull request. Anything else in pinsTxt is
// left as it is, and backendsMeet then checks what is left.
func SetScopeBackends(pinsTxt []byte, scope string, project []byte) []byte {
	reqs, ok := array(project, buildRequires)
	if !ok {
		return pinsTxt
	}
	exact := map[string]string{}
	for _, q := range quoted.FindAllSubmatch(reqs, -1) {
		name, spec, marker, err := ParseRequiresDist(string(q[1]) + string(q[2]))
		version, isExact := strings.CutPrefix(spec, "==")
		if err == nil && marker == "" && isExact && !strings.ContainsAny(version, ",*") {
			exact[Normalize(name)] = version
		}
	}
	return scopeLine.ReplaceAllFunc(pinsTxt, func(m []byte) []byte {
		sub := scopeLine.FindSubmatch(m)
		version, ok := exact[Normalize(string(sub[3]))]
		if !ok || Normalize(string(sub[2])) != scope {
			return m
		}
		return []byte(string(sub[1]) + string(sub[3]) + "==" + version)
	})
}

// playwrightProjectFile fetches playwright-python's pyproject.toml at the
// Containerfile cf's PLAYWRIGHT_COMMIT, and returns it and its URL.
func playwrightProjectFile(ctx context.Context, src *Sources, cf []byte) (project []byte, where string, err error) {
	where, err = Expand(cf, src.GitHub+playwrightProject)
	if err != nil {
		return nil, "", err
	}
	project, err = get(ctx, src.Client, where, src.Delays)
	return project, where, err
}

// backendsMeet checks the build venv of scope, build.lock's pins with the
// pins for scope's build alone laid over them, holds each package project,
// scope's pyproject.toml, from where, asks for in its [build-system]
// requires on any of envs, at a version that meets it, as the build's
// --check-build-dependencies will. A pyproject.toml with no such array is
// an error.
func backendsMeet(project []byte, where string, pins []Pin, scope string, envs []MarkerEnv) error {
	reqs, ok := array(project, buildRequires)
	if !ok {
		return fmt.Errorf("%s holds no [build-system] requires = [...] array this tool reads, so nothing says what %s's build needs", where, scope)
	}
	venv := map[string]Pin{}
	for _, p := range pins {
		if p.Kind == KindBuild && p.Scope == "" {
			venv[Normalize(p.Name)] = p
		}
	}
	for _, p := range pins {
		if p.Scope == scope {
			venv[Normalize(p.Name)] = p
		}
	}
	var errs []error
	for _, q := range quoted.FindAllSubmatch(reqs, -1) {
		entry := string(q[1]) + string(q[2])
		name, spec, marker, err := ParseRequiresDist(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
			continue
		}
		takes, err := anyEnv(marker, envs)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s asks for %q: %w", where, entry, err))
			continue
		}
		if !takes {
			continue
		}
		fix := fmt.Sprintf("pin %s%s in pins.txt under # %s%s alone", name, spec, KindBuild, scope)
		p, ok := venv[Normalize(name)]
		if !ok {
			errs = append(errs, fmt.Errorf("%s's build asks for %s%s, which its build venv leaves out: %s", scope, name, spec, fix))
			continue
		}
		if spec == "" {
			continue
		}
		if ok, err = Satisfies(p.Version, spec); err != nil || !ok {
			errs = append(errs, errors.Join(err, fmt.Errorf("%s's build asks for %s%s, and its build venv holds %s %s (pins.txt line %d): %s",
				scope, name, spec, p.Name, p.Version, p.Line, fix)))
		}
	}
	return errors.Join(errs...)
}

// npmSHA512 returns the sha512, in hex, of the tarball of name's release
// version, from the registry's dist.integrity, which npm never lets
// change for a published release.
func npmSHA512(ctx context.Context, src *Sources, name, version string) (string, error) {
	u := src.NPM + "/" + url.PathEscape(name) + "/" + url.PathEscape(version)
	body, err := get(ctx, src.Client, u, src.Delays)
	if err != nil {
		return "", err
	}
	var rel struct {
		Dist struct {
			Integrity string `json:"integrity"`
		} `json:"dist"`
	}
	if err = json.Unmarshal(body, &rel); err != nil {
		return "", fmt.Errorf("%s %s: the npm registry's answer is no release: %w", name, version, err)
	}
	b64, ok := bytes.CutPrefix([]byte(rel.Dist.Integrity), []byte("sha512-"))
	sum, err := base64.StdEncoding.DecodeString(string(b64))
	if !ok || err != nil || len(sum) != 64 {
		return "", fmt.Errorf("%s %s: the npm registry gives no sha512 integrity, but %q", name, version, rel.Dist.Integrity)
	}
	return hex.EncodeToString(sum), nil
}
