// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package pins generates the image's Python locks from what the repository
// pins: the requirements python/requirements.in gives, the DHI Python
// image in the Containerfile, and python/pins.txt.
//
// The requirements are the app's own list, in requirements.in, or its
// upstream's, which requirements.in names by one -r line at the commit the
// Containerfile builds, or both: the upstream's, with requirements.in's
// own lines beside it, as one that stands for a package of upstream's the
// image takes another way. Either way they are "upstream" here: what
// pins.txt may add to, and never override.
package pins

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The files Generate reads and writes, by their paths in the repository.
const (
	ContainerfilePath    = "Containerfile"
	RequirementsPath     = "python/requirements.in"
	PinsPath             = "python/pins.txt"
	RequirementsLockPath = "python/requirements.lock"
	BuildLockPath        = "python/build.lock"
	FilesPath            = "python/files.txt"
)

// ScopedLockPath is where Generate writes the build backends of one
// package's build alone: python/build-<package>.lock.
func ScopedLockPath(scope string) string { return "python/build-" + scope + ".lock" }

// scopedLock is a lock file ScopedLockPath names, as it sits in python/.
var scopedLock = regexp.MustCompile(`^build-([a-z0-9][a-z0-9._-]*)\.lock$`)

// PlaywrightScope is the one package a pins.txt pin may be for the build
// of alone that the lock does not build from source: Playwright, which the
// image builds from playwright-python's tag.
const PlaywrightScope = playwrightName

// Sources are where Generate reads upstream from.
type Sources struct {
	PyPI *PyPI
	// Client fetches the file a -r line in requirements.in names.
	Client *http.Client
	// Delays are the waits between tries: DefaultDelays when nil.
	Delays []time.Duration
	// GitHub serves repositories' files by commit, as
	// https://raw.githubusercontent.com does, and NPM is the npm
	// registry's API.
	GitHub, NPM string
	// API is GitHub's REST API, which FollowUpstreamPlaywright asks for
	// playwright-python's tags.
	API *GitHubAPI
	// Crates is crates.io, which ShippedCrates reads each crate's
	// Cargo.toml from.
	Crates *CratesIO
}

// GitHubAPI is GitHub's REST API at Base, asked with Token when it is
// set, and the clock a tag's age is read against, Now, time.Now when nil.
type GitHubAPI struct {
	Base, Token string
	Now         func() time.Time
}

// DefaultSources are the public servers.
func DefaultSources() Sources {
	c := &http.Client{}
	return Sources{
		PyPI: &PyPI{Base: "https://pypi.org", Client: c}, Client: c,
		GitHub: "https://raw.githubusercontent.com", NPM: "https://registry.npmjs.org",
		API:    &GitHubAPI{Base: "https://api.github.com"},
		Crates: &CratesIO{Base: CratesBase, Client: c},
	}
}

// Options are how Generate runs.
type Options struct {
	// FollowUpstream has Generate write pins.txt to follow upstream's list,
	// as FollowUpstreamRequirements says, before it writes the locks from
	// it: the run in an upstream release's own pull request. Without it, a
	// pins.txt that no longer follows upstream's list fails, as Merge says,
	// so -check only reads.
	FollowUpstream bool
}

// fetchers bounds how many PyPI requests Generate makes at once.
const fetchers = 8

// Generate reads the Containerfile, requirements.in and pins.txt in root,
// and returns the contents those pins give the locks, by path:
//   - requirements.lock, from the requirements, for Linux and the
//     Containerfile's Python, merged with the pins they leave to pins.txt;
//   - build.lock, pins.txt's build backends for the venv every source
//     build shares;
//   - build-<package>.lock, for each package pins.txt pins backends for
//     the build of alone, those backends, which that build's venv takes
//     over build.lock's. The package must be one the lock builds from
//     source, or Playwright. A build-<package>.lock in python/ that no pin
//     is for is an error, since nothing would hold it to the pins;
//   - files.txt, every file of the locks by its sha256 and its URL, once;
//   - renovate-bounds.json, a Renovate preset with a rule for each pin
//     that upstream, a package of either lock, or a source release's
//     [build-system] or build hook, as BuildAskers reads them, bounds, as
//     Bounds says, so Renovate proposes no version of it the build would
//     refuse, Playwright's requirements among them, as PlaywrightAsker
//     gives them, and one that holds playwright-python's tags to the
//     range upstream's Dockerfile asks of playwright, as PlaywrightTags
//     says;
//   - pins.txt, with opts.FollowUpstream, written to follow upstream's
//     list, as FollowUpstreamRequirements says; and with each runtime pin
//     that Playwright's pyproject.toml
//     asks for at another version moved, as FollowPlaywrightRequirements
//     says, and each build.lock pin a source release's [build-system] or
//     build hook asks for at another version moved, as
//     FollowBuildRequirements says, and each pin for Playwright's build
//     alone that playwright-python's pyproject.toml asks for with == at
//     that version, as SetScopeBackends writes it, and each pin for another
//     package's build alone at the version that package's locked source
//     release asks for with == in its [build-system];
//   - the Containerfile, with PLAYWRIGHT_VERSION and PLAYWRIGHT_COMMIT
//     moved into the range upstream's Dockerfile asks for when they are
//     outside it, as FollowUpstreamPlaywright says, and the Playwright
//     driver's version and checksum Beside writes, after its checks of
//     what upstream's Dockerfile installs beside its requirements;
//   - build/licences.json, when root has one, with each python entry
//     Licences takes out taken out, and the Containerfile's LICENSES set
//     to the label Licences writes from it, each package's metadata and
//     the crates each source release maturin builds compiles in, as
//     ShippedCrates reads them, each crate's Cargo.toml from crates.io;
//   - ty.toml, when root has one, with its python-version the
//     Containerfile's Python, so ty checks the app's own code against
//     the Python the image runs;
//   - ruff.toml, when root has one, with its target-version that Python
//     too.
//
// The notes are what a person should know though nothing failed: each
// yanked release the requirements pin with ==, which the lock keeps.
//
// The same pins and the same upstream give the same bytes.
func Generate(ctx context.Context, src *Sources, root *os.Root, opts Options) (out map[string][]byte, notes []string, err error) {
	cf, err := root.ReadFile(ContainerfilePath)
	if err != nil {
		return nil, nil, err
	}
	args, err := ReadArgs(cf)
	if err != nil {
		return nil, nil, err
	}
	// A changedetection.io release can move the range of Playwright its
	// Dockerfile asks for; its own pull request then moves Playwright
	// into it, and everything below reads the new commit
	cf, moved, err := FollowUpstreamPlaywright(ctx, src, cf)
	if err != nil {
		return nil, nil, err
	}
	if moved != "" {
		notes = append(notes, moved)
	}
	ty, err := root.ReadFile(TyPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ty = nil
	case err != nil:
		return nil, nil, err
	default:
		if ty, err = TyConfig(ty, args.PythonVersion); err != nil {
			return nil, nil, err
		}
	}
	ruff, err := root.ReadFile(RuffPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ruff = nil
	case err != nil:
		return nil, nil, err
	default:
		if ruff, err = RuffConfig(ruff, args.PythonVersion); err != nil {
			return nil, nil, err
		}
	}
	pinsIn, err := root.ReadFile(PinsPath)
	if err != nil {
		return nil, nil, err
	}
	pins, err := ParsePins(bytes.NewReader(pinsIn))
	if err != nil {
		return nil, nil, err
	}
	lists, err := requirements(ctx, src, root, cf)
	if err != nil {
		return nil, nil, err
	}
	var reqs []Requirement
	from := map[string]string{}
	for _, l := range lists {
		got, parseErr := parseForArches(l.text, args.PythonVersion)
		if parseErr != nil {
			return nil, nil, fmt.Errorf("%s: %w", l.from, parseErr)
		}
		for _, r := range got {
			key := Normalize(r.Name)
			if other, ok := from[key]; ok {
				return nil, nil, fmt.Errorf("%s line %d asks for %s, which %s asks for too: name each package in one of them", l.from, r.Line, r.Name, other)
			}
			from[key] = l.from
			if r.Dropped != "" {
				notes = append(notes, fmt.Sprintf("%s line %d: %s's %s is dropped, as the lock takes the source release of each package with C code", l.from, r.Line, r.Name, r.Dropped))
			}
		}
		reqs = append(reqs, got...)
	}
	again := "Do not edit it: change the pins, then run go run ./cmd/divbast-pins again."
	header := make([]string, 0, 5)
	switch {
	case len(lists) == 1 && lists[0].from == RequirementsPath:
		header = append(header, "Generated by go run ./cmd/divbast-pins from "+RequirementsPath)
	case len(lists) == 1:
		header = append(header, "Generated by go run ./cmd/divbast-pins from the requirements "+RequirementsPath+" names,", lists[0].from)
	default:
		header = append(header, "Generated by go run ./cmd/divbast-pins from "+RequirementsPath, "and the requirements it names, "+lists[0].from+",")
	}
	header = append(header, "and python/pins.txt, for Linux and Python "+args.PythonVersion+".", again)
	pypi := *src.PyPI
	pypi.Delays = src.Delays
	pypi.Python = args.PythonVersion
	// An upstream release can move what its list asks for; its own pull
	// request then writes pins.txt to follow it, and -check says so
	if opts.FollowUpstream {
		followedUp, upNotes, upErr := FollowUpstreamRequirements(ctx, &pypi, pinsIn, pins, reqs, DistEnvs(args.PythonFullVersion))
		if upErr != nil {
			return nil, nil, upErr
		}
		if len(upNotes) > 0 {
			notes = append(notes, upNotes...)
			pinsIn = followedUp
			if pins, err = ParsePins(bytes.NewReader(pinsIn)); err != nil {
				return nil, nil, err
			}
		}
	}
	runtime, err := Merge(reqs, pins)
	if err != nil {
		if plan, planErr := planUpstream(pins, reqs); !opts.FollowUpstream && planErr == nil && !plan.empty() {
			err = errors.Join(err, errUpstreamMoved)
		}
		return nil, nil, err
	}
	locked, err := choose(ctx, &pypi, runtime, ChooseFiles)
	if err != nil {
		return nil, nil, err
	}
	if wheelsErr := CheckCompiledWheels(locked); wheelsErr != nil {
		return nil, nil, wheelsErr
	}
	// A new Playwright can ask for a pyee or greenlet the lock's is not;
	// its own pull request then moves pins.txt's pin, and the lock is
	// written again from it
	pwProject, pwWhere, err := playwrightProjectFile(ctx, src, cf)
	if err != nil {
		return nil, nil, err
	}
	followed, moves, err := FollowPlaywrightRequirements(ctx, &pypi, pinsIn, pins, pwProject, pwWhere, reqs, locked, DistEnvs(args.PythonFullVersion))
	if err != nil {
		return nil, nil, err
	}
	if len(moves) > 0 {
		notes = append(notes, moves...)
		pinsIn = followed
		if pins, err = ParsePins(bytes.NewReader(pinsIn)); err != nil {
			return nil, nil, err
		}
		if runtime, err = Merge(reqs, pins); err != nil {
			return nil, nil, err
		}
		if locked, err = choose(ctx, &pypi, runtime, ChooseFiles); err != nil {
			return nil, nil, err
		}
		if wheelsErr := CheckCompiledWheels(locked); wheelsErr != nil {
			return nil, nil, wheelsErr
		}
	}
	// Each build alone takes the backends its own pyproject.toml pins with
	// ==: Playwright's from its tag, each other package's from its locked
	// source release. pins.txt's pins for those builds are set to them, and
	// read again; the runtime pins are left as they are.
	sdists, err := readSdists(ctx, &pypi, locked)
	if err != nil {
		return nil, nil, err
	}
	projects, err := scopeProjects(ctx, src, sdists, cf, pins, locked)
	if err != nil {
		return nil, nil, err
	}
	pinsTxt := pinsIn
	for scope, p := range projects {
		pinsTxt = SetScopeBackends(pinsTxt, scope, p.text)
	}
	if pins, err = ParsePins(bytes.NewReader(pinsTxt)); err != nil {
		return nil, nil, err
	}
	var meetErrs []error
	for scope, p := range projects {
		if scope != PlaywrightScope {
			meetErrs = append(meetErrs, backendsMeet(p.text, p.where, pins, scope, DistEnvs(args.PythonFullVersion)))
		}
	}
	meetErrs = append(meetErrs, CheckBuildNotes(pins, locked))
	if meetErr := errors.Join(meetErrs...); meetErr != nil {
		return nil, nil, meetErr
	}
	chooseBuild := func(ctx context.Context, c *PyPI, p Pinned) (Locked, error) {
		return ChooseBuildFiles(ctx, c, p, args.PythonVersion)
	}
	backends, err := choose(ctx, &pypi, Build(pins), chooseBuild)
	if err != nil {
		return nil, nil, err
	}
	envs := DistEnvs(args.PythonFullVersion)
	playwrightVersion, err := arg(cf, "PLAYWRIGHT_VERSION")
	if err != nil {
		return nil, nil, err
	}
	// A new release of a package built from source can ask for a build
	// backend build.lock's is not; its own pull request then moves
	// pins.txt's pin, and build.lock is written again from it
	builds, err := BuildAskers(locked, sdists, pins, projects[PlaywrightScope].text, playwrightVersion)
	if err != nil {
		return nil, nil, err
	}
	followedBuild, buildMoves, err := FollowBuildRequirements(ctx, &pypi, pinsTxt, pins, builds, backends, envs)
	if err != nil {
		return nil, nil, err
	}
	if len(buildMoves) > 0 {
		notes = append(notes, buildMoves...)
		pinsTxt = followedBuild
		if pins, err = ParsePins(bytes.NewReader(pinsTxt)); err != nil {
			return nil, nil, err
		}
		if backends, err = choose(ctx, &pypi, Build(pins), chooseBuild); err != nil {
			return nil, nil, err
		}
	}
	scoped := map[string][]Locked{}
	for scope, pinned := range Scoped(pins) {
		if scoped[scope], err = choose(ctx, &pypi, pinned, chooseBuild); err != nil {
			return nil, nil, err
		}
	}
	if strayErr := strays(root, scoped); strayErr != nil {
		return nil, nil, strayErr
	}
	// A lock for a build alone that no build stage installs would hold
	// pins nothing builds with
	for scope := range scoped {
		if !bytes.Contains(cf, []byte(ScopedLockPath(scope))) {
			return nil, nil, fmt.Errorf("pins.txt pins backends for %s's build alone, and the Containerfile names no %s: "+
				"install it in the venv %s builds in, or drop the pins", scope, ScopedLockPath(scope), scope)
		}
	}
	extras, err := Extras(reqs, locked, envs)
	if err != nil {
		return nil, nil, err
	}
	if extrasErr := CheckExtras(extras, locked, envs); extrasErr != nil {
		return nil, nil, extrasErr
	}
	playwright, err := PlaywrightAsker(projects[PlaywrightScope].text, projects[PlaywrightScope].where, playwrightVersion)
	if err != nil {
		return nil, nil, err
	}
	bounds, groups, err := Bounds(pins, reqs, append(slices.Clone(locked), playwright), backends, scoped, builds, envs)
	if err != nil {
		return nil, nil, err
	}
	cfOut, err := Beside(ctx, src, cf, pins, locked, envs)
	if err != nil {
		return nil, nil, err
	}
	// The licences label follows the packages' metadata, in the same pull
	// request that moves them
	table, err := root.ReadFile(LicencesPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		table = nil
	case err != nil:
		return nil, nil, err
	default:
		metas, metaErr := packageMetadata(ctx, &pypi, locked, sdists)
		if metaErr != nil {
			return nil, nil, metaErr
		}
		metas = append(metas, ProjectMetadata(playwrightName, projects[PlaywrightScope].text))
		var crates []Crate
		for _, l := range locked {
			if !l.FromSource {
				continue
			}
			shipped, crateErr := ShippedCrates(ctx, src.Crates, l.Name, sdists[Normalize(l.Name)])
			if crateErr != nil {
				return nil, nil, crateErr
			}
			crates = append(crates, shipped...)
		}
		var label string
		var licenceNotes []string
		if table, label, licenceNotes, err = Licences(table, metas, crates); err != nil {
			return nil, nil, err
		}
		notes = append(notes, licenceNotes...)
		if cfOut, err = SetArg(cfOut, LicencesArg, `"`+label+`"`); err != nil {
			return nil, nil, err
		}
	}
	tags, err := PlaywrightTags(ctx, src, cf)
	if err != nil {
		return nil, nil, err
	}

	var req, build, list, limits bytes.Buffer
	everything := slices.Concat(locked, backends)
	out = map[string][]byte{}
	for scope, l := range scoped {
		var b bytes.Buffer
		err = WriteLock(&b, Lock{Header: []string{
			"Generated by go run ./cmd/divbast-pins from python/pins.txt: the build backends",
			scope + "'s build alone takes, installed over build.lock's into a venv of its own,",
			"which never ships.",
			again,
		}, Packages: l})
		if err != nil {
			return nil, nil, err
		}
		out[ScopedLockPath(scope)] = b.Bytes()
		everything = append(everything, l...)
	}
	err = errors.Join(
		WriteLock(&req, Lock{Header: header, Packages: locked}),
		WriteLock(&build, Lock{Header: []string{
			"Generated by go run ./cmd/divbast-pins from python/pins.txt: the build backends",
			"the source builds need, which never ship in the image.",
			again,
		}, Packages: backends}),
		WriteFiles(&list, []string{
			"Generated by go run ./cmd/divbast-pins: every file requirements.lock and the build locks",
			"let pip install, by its sha256 and the URL PyPI serves it at. The build fetches each",
			"and checks it before pip reads anything, so no package's code runs with the network on.",
			again,
		}, everything),
		WriteBounds(&limits, bounds, groups, []TagBound{tags}),
	)
	if err != nil {
		return nil, nil, err
	}
	for _, l := range locked {
		if l.Yanked {
			reason := "with no reason given"
			if l.YankedReason != "" {
				reason = "for " + l.YankedReason
			}
			notes = append(notes, fmt.Sprintf("%s %s, which the requirements pin with ==, is yanked on PyPI, %s: "+
				"kept, as pip installs a yanked release pinned with ==", l.Name, l.Version, reason))
		}
	}
	out[RequirementsLockPath] = req.Bytes()
	out[BuildLockPath] = build.Bytes()
	out[FilesPath] = list.Bytes()
	out[BoundsPath] = limits.Bytes()
	out[ContainerfilePath] = cfOut
	if table != nil {
		out[LicencesPath] = table
	}
	out[PinsPath] = pinsTxt
	if ty != nil {
		out[TyPath] = ty
	}
	if ruff != nil {
		out[RuffPath] = ruff
	}
	return out, notes, nil
}

// parseForArches reads a requirements file for each platform
// RequirementsEnvs gives, and returns what it asks for, which must be the
// same on each: the image takes one lock for every architecture.
func parseForArches(text []byte, python string) ([]Requirement, error) {
	envs := RequirementsEnvs(python)
	var first []Requirement
	for i, env := range envs {
		got, err := ParseRequirements(bytes.NewReader(text), env)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			first = got
			continue
		}
		if !slices.Equal(got, first) {
			return nil, fmt.Errorf("it asks for %s on %s, and %s on %s: the image takes one lock for every architecture, "+
				"so a requirement must be the same on each", describe(first, got), envs[0].PlatformMachine, describe(got, first), env.PlatformMachine)
		}
	}
	return first, nil
}

// describe names the requirements of a that b has not, by line, or says
// there are none.
func describe(a, b []Requirement) string {
	var out []string
	for _, r := range a {
		if !slices.Contains(b, r) {
			out = append(out, fmt.Sprintf("%s (line %d)", r, r.Line))
		}
	}
	if len(out) == 0 {
		return "nothing more"
	}
	return strings.Join(out, ", ")
}

// include is a -r line, which names another requirements file.
var include = regexp.MustCompile(`^(?:-r|--requirement)(?:\s+|=)(\S+)$`)

// pinnedByCommit is a full commit SHA, as a path segment of a URL.
var pinnedByCommit = regexp.MustCompile(`/[0-9a-f]{40}/`)

// list is one requirements file's text, and where it is from, for the
// lock's header and errors.
type list struct {
	text []byte
	from string
}

// requirements returns the requirements requirements.in gives: the file
// one -r line in it names, an https URL whose ${NAME}s are the Containerfile
// cf's ARGs and which names a full commit, so the same Containerfile always
// locks the same requirements; and requirements.in's own lines, when it has
// any. The -r line's file comes first. A requirements.in with two -r lines
// is an error.
func requirements(ctx context.Context, src *Sources, root *os.Root, cf []byte) ([]list, error) {
	in, err := root.ReadFile(RequirementsPath)
	if err != nil {
		return nil, err
	}
	var (
		urls []string
		own  bytes.Buffer
	)
	listed := false
	sc := bufio.NewScanner(bytes.NewReader(in))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		line = strings.TrimSpace(line)
		// The -r line leaves a blank one, so an error names the line of
		// requirements.in it is on
		if m := include.FindStringSubmatch(line); m != nil {
			urls = append(urls, m[1])
			own.WriteString("\n")
			continue
		}
		listed = listed || line != ""
		own.WriteString(sc.Text() + "\n")
	}
	if scanErr := sc.Err(); scanErr != nil {
		return nil, scanErr
	}
	switch {
	case len(urls) == 0:
		return []list{{in, RequirementsPath}}, nil
	case len(urls) > 1:
		return nil, fmt.Errorf("%s holds requirements and at most one -r line naming an upstream's, not more", RequirementsPath)
	}
	url, err := Expand(cf, urls[0])
	if err != nil {
		return nil, fmt.Errorf("%s's -r line: %w", RequirementsPath, err)
	}
	switch {
	case !strings.HasPrefix(url, "https://"):
		return nil, fmt.Errorf("%s's -r line names %s, which is not https", RequirementsPath, url)
	case !pinnedByCommit.MatchString(url):
		return nil, fmt.Errorf("%s's -r line names %s, at no full commit: name one by the Containerfile's ARG, as ${APP_COMMIT}", RequirementsPath, url)
	}
	text, err := get(ctx, src.Client, url, src.Delays)
	if err != nil {
		return nil, err
	}
	out := []list{{text, url}}
	if listed {
		out = append(out, list{own.Bytes(), RequirementsPath})
	}
	return out, nil
}

// strays refuses a build-<package>.lock in python/ that is for no package
// of scoped, naming each: nothing would regenerate it, or hold it to the
// pins, while the build still installed it.
func strays(root *os.Root, scoped map[string][]Locked) error {
	entries, err := fs.ReadDir(root.FS(), "python")
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		m := scopedLock.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		if _, ok := scoped[m[1]]; !ok {
			errs = append(errs, fmt.Errorf("python/%s is for %s's build alone, and pins.txt pins nothing for it: "+
				"delete it, and its .license, or pin its backends under # %s%s alone", e.Name(), m[1], KindBuild, m[1]))
		}
	}
	return errors.Join(errs...)
}

// project is a pyproject.toml's text, and where it is from.
type project struct {
	text  []byte
	where string
}

// readSdists fetches the source release of each package of locked the
// lock builds from source, a few at once, checks each against its sha256,
// and returns what ReadSdist reads of each, by the package's normalised
// name.
func readSdists(ctx context.Context, c *PyPI, locked []Locked) (map[string]Sdist, error) {
	var from []Locked
	for _, l := range locked {
		if l.FromSource {
			from = append(from, l)
		}
	}
	got := make([]Sdist, len(from))
	errs := make([]error, len(from))
	slots := make(chan struct{}, fetchers)
	var wg sync.WaitGroup
	for i, l := range from {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			got[i], errs[i] = ReadSdist(ctx, c, l.Files[0], HookFiles(l.Name)...)
		})
	}
	wg.Wait()
	out := map[string]Sdist{}
	for i, l := range from {
		out[Normalize(l.Name)] = got[i]
	}
	return out, errors.Join(errs...)
}

// packageMetadata returns the core metadata of each package of locked:
// the PKG-INFO of its source release, of sdists, for one built from
// source, and else the METADATA of its first wheel, which PyPI serves
// beside it, as PEP 658 says.
func packageMetadata(ctx context.Context, c *PyPI, locked []Locked, sdists map[string]Sdist) ([]Metadata, error) {
	out := make([]Metadata, len(locked))
	errs := make([]error, len(locked))
	slots := make(chan struct{}, fetchers)
	var wg sync.WaitGroup
	for i, l := range locked {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			text, where := sdists[Normalize(l.Name)].Metadata, l.Files[0].URL
			if !l.FromSource {
				where += ".metadata"
				if text, errs[i] = get(ctx, c.Client, where, c.Delays); errs[i] != nil {
					return
				}
			}
			if out[i], errs[i] = ParseMetadata(text); errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", where, errs[i])
			}
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

// scopeProjects returns, by scope, the pyproject.toml of each package
// pins.txt pins backends for the build of alone, and of Playwright,
// always: Playwright's from playwright-python's tag, each other's from
// its source release, of sdists. A scope the lock builds no source
// release of is an error, and so is one whose source release holds no
// pyproject.toml.
func scopeProjects(ctx context.Context, src *Sources, sdists map[string]Sdist, cf []byte, pins []Pin, locked []Locked) (map[string]project, error) {
	text, where, err := playwrightProjectFile(ctx, src, cf)
	if err != nil {
		return nil, err
	}
	out := map[string]project{PlaywrightScope: {text, where}}
	for scope := range Scoped(pins) {
		if scope == PlaywrightScope {
			continue
		}
		i := slices.IndexFunc(locked, func(l Locked) bool { return l.FromSource && Normalize(l.Name) == scope })
		if i < 0 {
			return nil, fmt.Errorf("pins.txt pins build backends for %s's build alone, and the lock builds no %s from source: "+
				"say %q only of a package it builds from source, or of %s", scope, scope, KindBuild+"<package> alone", PlaywrightScope)
		}
		s := sdists[scope]
		if s.Project == nil {
			return nil, fmt.Errorf("%s holds no pyproject.toml at its top", locked[i].Files[0].Name)
		}
		out[scope] = project{s.Project, s.Where + "#pyproject.toml"}
	}
	return out, nil
}

// buildNote is a build.lock pin's comment: the packages it builds, before
// "from source".
var buildNote = regexp.MustCompile(`^builds (.+?) from source\b`)

// noteNames splits the packages a build.lock pin's comment names.
var noteNames = regexp.MustCompile(`,\s*|\s+and\s+`)

// CheckBuildNotes refuses a build.lock pin whose comment names a package
// the lock builds no source release of: a pin left behind when the build
// that needed it went, which every shared build venv would still install.
func CheckBuildNotes(pins []Pin, locked []Locked) error {
	built := map[string]bool{}
	for i := range locked {
		if locked[i].FromSource {
			built[Normalize(locked[i].Name)] = true
		}
	}
	var errs []error
	for _, p := range pins {
		if p.Kind != KindBuild || p.Scope != "" {
			continue
		}
		m := buildNote.FindStringSubmatch(p.Note)
		if m == nil {
			continue
		}
		for _, name := range noteNames.Split(m[1], -1) {
			if name = strings.TrimSpace(name); name != "" && !built[Normalize(name)] {
				errs = append(errs, fmt.Errorf("pins.txt line %d says %s builds %s from source, and the lock builds no %s from source: "+
					"name only the packages it builds, or drop the pin if nothing needs it", p.Line, p.Name, name, name))
			}
		}
	}
	return errors.Join(errs...)
}

// choose runs pick on each of pinned, a few at once, and returns the
// results in pinned's order, or every error, joined.
func choose(ctx context.Context, c *PyPI, pinned []Pinned, pick func(context.Context, *PyPI, Pinned) (Locked, error)) ([]Locked, error) {
	out := make([]Locked, len(pinned))
	errs := make([]error, len(pinned))
	slots := make(chan struct{}, fetchers)
	var wg sync.WaitGroup
	for i, p := range pinned {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i], errs[i] = pick(ctx, c, p)
		})
	}
	wg.Wait()
	return out, errors.Join(errs...)
}
