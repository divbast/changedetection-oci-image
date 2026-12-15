// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"

	"github.com/BurntSushi/toml"
)

// What changedetection.io installs beside its requirements.txt, from its
// Dockerfile: Playwright, which the image builds from playwright-python's
// tag, and OpenCV, which the project requires in the range the Dockerfile
// asks for.
const (
	playwrightName = "playwright"
	opencvName     = "opencv-python-headless"
)

// Where Generate reads upstream's Dockerfile and playwright-python's
// setup.py and pyproject.toml, under Upstream.GitHub, each at the commit
// the Containerfile's ARG names.
const (
	upstreamDockerfile = "/dgtlmoon/changedetection.io/${CHANGEDETECTION_COMMIT}/Dockerfile"
	playwrightSetup    = "/microsoft/playwright-python/${PLAYWRIGHT_COMMIT}/setup.py"
	playwrightProject  = "/microsoft/playwright-python/${PLAYWRIGHT_COMMIT}/pyproject.toml"
)

// PlaywrightRepository is the repository whose tags renovate.json's
// manager for PLAYWRIGHT_VERSION reads, by this depName.
const PlaywrightRepository = "microsoft/playwright-python"

// PlaywrightGroup is the dependency group of the backends Playwright's
// build asks for, which its build venv takes over build's.
const PlaywrightGroup = "build-" + playwrightName

// PlaywrightTags returns the rule that holds Renovate's proposals of
// playwright-python's tags to the range dockerfile, upstream's at the
// Containerfile's CHANGEDETECTION_COMMIT, asks of playwright: without
// it, Renovate would propose a tag outside that range, whose pull request
// this tool then fails. It follows upstream's range, in upstream's own
// pull request.
func PlaywrightTags(dockerfile []byte) (TagBound, error) {
	spec, err := UpstreamRange(dockerfile, playwrightName)
	if err != nil {
		return TagBound{}, err
	}
	allowed, err := TagPattern(spec)
	if err != nil {
		return TagBound{}, fmt.Errorf("upstream's Dockerfile: %w", err)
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
var dockerfileRequirement = regexp.MustCompile(`(?m)(?:^|[\s"'])([A-Za-z0-9][A-Za-z0-9._-]*)((?:~=|==|!=|>=|<=|<|>)[^\s"'\;]+)`)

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

// Beside checks PLAYWRIGHT_VERSION, the playwright-python tag the
// Containerfile cf builds, meets the range dockerfile, upstream's at the
// commit cf pins, asks of playwright, and returns cf with the Playwright
// driver's ARGs written: PLAYWRIGHT_DRIVER_VERSION, the driver_version of
// playwright-python's setup.py at PLAYWRIGHT_COMMIT, and
// PLAYWRIGHT_CORE_SHA512, the sha512, in hex, npm's dist.integrity gives
// for that playwright-core release.
func Beside(ctx context.Context, up *Upstream, cf, dockerfile []byte) ([]byte, error) {
	version, err := arg(cf, "PLAYWRIGHT_VERSION")
	if err != nil {
		return nil, err
	}
	if rangeErr := within(dockerfile, playwrightName, version, "the Containerfile's PLAYWRIGHT_VERSION"); rangeErr != nil {
		return nil, rangeErr
	}
	setupURL, err := Expand(cf, up.GitHub+playwrightSetup)
	if err != nil {
		return nil, err
	}
	setup, err := up.get(ctx, setupURL)
	if err != nil {
		return nil, err
	}
	driver, err := DriverVersion(setup)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", setupURL, err)
	}
	sum, err := npmSHA512(ctx, up, driverPackage, driver)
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

// PlaywrightProject is what playwright-python's pyproject.toml, at the
// commit the image builds, says: the packages Playwright requires, which
// the project requires beside upstream's, and the build backends its
// [build-system] asks for, which its build venv takes; its text, for its
// licence; and where it is from.
type PlaywrightProject struct {
	Dependencies, BuildRequires []string
	Text                        []byte
	Where                       string
}

// ReadPlaywrightProject fetches playwright-python's pyproject.toml at the
// Containerfile cf's PLAYWRIGHT_COMMIT and reads it. One with no
// dependencies, or no [build-system] requires, is an error, never read as
// one that asks for nothing.
func ReadPlaywrightProject(ctx context.Context, up *Upstream, cf []byte) (PlaywrightProject, error) {
	where, err := Expand(cf, up.GitHub+playwrightProject)
	if err != nil {
		return PlaywrightProject{}, err
	}
	text, err := up.get(ctx, where)
	if err != nil {
		return PlaywrightProject{}, err
	}
	var p struct {
		Project struct {
			Dependencies *[]string `toml:"dependencies"`
		} `toml:"project"`
		BuildSystem struct {
			Requires *[]string `toml:"requires"`
		} `toml:"build-system"`
	}
	if _, err = toml.Decode(string(text), &p); err != nil {
		return PlaywrightProject{}, fmt.Errorf("%s: %w", where, err)
	}
	if p.Project.Dependencies == nil || p.BuildSystem.Requires == nil {
		return PlaywrightProject{}, fmt.Errorf("%s holds no [project] dependencies or no [build-system] requires, so nothing says what Playwright needs", where)
	}
	return PlaywrightProject{Dependencies: *p.Project.Dependencies, BuildRequires: *p.BuildSystem.Requires, Text: text, Where: where}, nil
}

// npmSHA512 returns the sha512, in hex, of the tarball of name's release
// version, from the registry's dist.integrity, which npm never lets
// change for a published release.
func npmSHA512(ctx context.Context, up *Upstream, name, version string) (string, error) {
	u := up.NPM + "/" + url.PathEscape(name) + "/" + url.PathEscape(version)
	body, err := up.get(ctx, u)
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
