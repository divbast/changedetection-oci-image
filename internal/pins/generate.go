// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package pins generates the image's Python project, pyproject.toml, from
// what python/sources.toml names, what upstream's Dockerfile and
// playwright-python's pyproject.toml ask for, and the DHI Python the
// Containerfile pins, has uv lock it into uv.lock, and writes what follows
// from the lock: the Containerfile's licences label, the packages it
// builds from source and Playwright's driver, build/licences.json, and the
// Renovate bounds on playwright-python's tags.
//
// Upstream's own requirements file is changedetection.io's
// requirements.txt, at the commit the Containerfile builds, less the
// packages the image leaves out, each with its reason. uv resolves the
// whole set, so nothing here chooses a version.
package pins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

// The files Generate reads and writes, by their paths in the repository.
const (
	ContainerfilePath = "Containerfile"
	PyprojectPath     = "pyproject.toml"
	LockPath          = "uv.lock"
)

// FromSourceArg is the Containerfile's ARG that names, comma-separated, the
// packages the image builds from their source releases: every package of
// the runtime set with C or Rust code, which is any with a compiled wheel
// or no wheel, but those sources.toml's wheels takes compiled wheels of.
// The build fetches every other package as its wheel.
const FromSourceArg = "PYTHON_FROM_SOURCE"

// maxIncludes bounds how many requirements files one source's -r lines
// may reach, so a loop of them ends.
const maxIncludes = 16

// fetchers bounds how many fetches Finish makes at once.
const fetchers = 8

// maxLocks bounds how many times Settle has uv lock the project, each
// time with the groups alone read from the lock before.
const maxLocks = 4

// pinnedByCommit is a full commit SHA, as a path segment of a URL.
var pinnedByCommit = regexp.MustCompile(`/[0-9a-f]{40}/`)

// Plan is what the repository and upstream say of the project before uv
// locks it.
type Plan struct {
	// Containerfile is the Containerfile, with Playwright moved into
	// upstream's range when Prepare follows it.
	Containerfile []byte
	Args          Args
	Sources       Sources
	// Dockerfile is upstream's, at CHANGEDETECTION_COMMIT.
	Dockerfile []byte
	Playwright PlaywrightProject
	// Project is pyproject.toml, but for its groups alone, which follow
	// from the lock, and its group build, which Settle sets from the lock.
	Project Project
	// hand is python/sources.toml's build, normalised.
	hand []string
	// Ty and Ruff are ty.toml and ruff.toml with the Containerfile's
	// Python, each nil when the repository has none.
	Ty, Ruff []byte
	Notes    []string
}

// Prepare reads the Containerfile, sources.toml, ty.toml and ruff.toml in
// root, fetches each requirements file sources.toml names, and those their
// -r lines name, upstream's Dockerfile and playwright-python's
// pyproject.toml, and returns the Plan. When follow is set, it first moves
// PLAYWRIGHT_VERSION into the range upstream's Dockerfile asks, as
// FollowUpstreamPlaywright does. It runs nothing and writes nothing.
func Prepare(ctx context.Context, up *Upstream, root *os.Root, follow bool) (*Plan, error) {
	p := &Plan{}
	var err error
	if p.Containerfile, err = root.ReadFile(ContainerfilePath); err != nil {
		return nil, err
	}
	if p.Args, err = ReadArgs(p.Containerfile); err != nil {
		return nil, err
	}
	if p.Ty, err = config(root, TyPath, p.Args.PythonVersion, TyConfig); err != nil {
		return nil, err
	}
	if p.Ruff, err = config(root, RuffPath, p.Args.PythonVersion, RuffConfig); err != nil {
		return nil, err
	}
	data, err := root.ReadFile(SourcesPath)
	if err != nil {
		return nil, err
	}
	if p.Sources, err = ParseSources(data); err != nil {
		return nil, err
	}
	dockerfileURL, err := Expand(p.Containerfile, up.GitHub+upstreamDockerfile)
	if err != nil {
		return nil, err
	}
	if p.Dockerfile, err = up.get(ctx, dockerfileURL); err != nil {
		return nil, err
	}
	if follow {
		var note string
		if p.Containerfile, note, err = FollowUpstreamPlaywright(ctx, up, p.Containerfile, p.Dockerfile); err != nil {
			return nil, err
		}
		if note != "" {
			p.Notes = append(p.Notes, note)
		}
	}
	if p.Playwright, err = ReadPlaywrightProject(ctx, up, p.Containerfile); err != nil {
		return nil, err
	}
	if p.Project, err = p.project(ctx, up); err != nil {
		return nil, err
	}
	p.hand = p.Project.Build
	return p, nil
}

// config returns the file at path in root with its Python set by set, or
// nil when root has none.
func config(root *os.Root, path, python string, set func([]byte, string) ([]byte, error)) ([]byte, error) {
	data, err := root.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return set(data, python)
}

// project returns pyproject.toml's project, but for its groups alone:
// upstream's requirements less leave_out, then extra, then what upstream's
// Dockerfile installs beside them, OpenCV in its range, and what
// Playwright requires; build's backends; and drop.
func (p *Plan) project(ctx context.Context, up *Upstream) (Project, error) {
	var deps []string
	add := func(r string) {
		if !slices.Contains(deps, r) {
			deps = append(deps, r)
		}
	}
	for _, raw := range p.Sources.Requirements {
		u, err := Expand(p.Containerfile, raw)
		if err != nil {
			return Project{}, fmt.Errorf("%s: requirements %s: %w", SourcesPath, raw, err)
		}
		reqs, err := up.requirements(ctx, u)
		if err != nil {
			return Project{}, err
		}
		for _, r := range reqs {
			add(r)
		}
	}
	deps, err := leaveOut(deps, p.Sources.LeaveOut)
	if err != nil {
		return Project{}, err
	}
	for _, e := range p.Sources.Extra {
		r, reqErr := NormalizeRequirement(e.Requirement)
		if reqErr != nil {
			return Project{}, fmt.Errorf("%s: extra: %w", SourcesPath, reqErr)
		}
		add(r)
	}
	opencv, err := UpstreamRange(p.Dockerfile, opencvName)
	if err != nil {
		return Project{}, err
	}
	add(opencvName + opencv)
	for _, d := range p.Playwright.Dependencies {
		r, reqErr := NormalizeRequirement(d)
		if reqErr != nil {
			return Project{}, fmt.Errorf("%s: %w", p.Playwright.Where, reqErr)
		}
		add(r)
	}
	var build []string
	for _, b := range p.Sources.Build {
		r, reqErr := NormalizeRequirement(b)
		if reqErr != nil {
			return Project{}, fmt.Errorf("%s: build: %w", SourcesPath, reqErr)
		}
		if !slices.Contains(build, r) {
			build = append(build, r)
		}
	}
	var drop []string
	for _, d := range p.Sources.Drop {
		n := Normalize(d.Name)
		for _, r := range deps {
			if Normalize(requirementName(r)) == n {
				return Project{}, fmt.Errorf("%s: drop %s: the project's own dependencies name it, so it cannot be dropped: leave it out of upstream's with leave_out, or take it out of extra", SourcesPath, d.Name)
			}
		}
		if !slices.Contains(drop, n) {
			drop = append(drop, n)
		}
	}
	return Project{Python: p.Args.PythonVersion, Dependencies: deps, Build: build, Drop: drop}, nil
}

// Pyproject returns pyproject.toml with the groups alone given.
func (p *Plan) Pyproject(alone []Group) ([]byte, error) {
	pr := p.Project
	pr.Alone = alone
	return Pyproject(&pr)
}

// undropped returns pyproject.toml with the groups alone given and
// without drop's overrides, which CheckDrops resolves.
func (p *Plan) undropped(alone []Group) ([]byte, error) {
	pr := p.Project
	pr.Alone, pr.Drop = alone, nil
	return Pyproject(&pr)
}

// AloneGroups returns the groups of each build alone: for each of
// sources.toml's alone, the backends its source release's pyproject.toml,
// at the version lock holds, pins with == in its [build-system], read
// from the archive, checked by its sha256 and never run; and Playwright's,
// from playwright-python's pyproject.toml at PLAYWRIGHT_COMMIT. A package
// lock does not hold yet, as before the first lock, takes no backend: the
// next lock reads it. A build alone that pins nothing with == is an
// error: it needs no venv of its own.
func (p *Plan) AloneGroups(ctx context.Context, up *Upstream, lock []byte) ([]Group, error) {
	var locked map[string]Locked
	if lock != nil {
		var err error
		if locked, err = ReadLock(lock); err != nil {
			return nil, err
		}
	}
	groups := make([]Group, len(p.Sources.Alone), len(p.Sources.Alone)+1)
	errs := make([]error, len(p.Sources.Alone))
	each(len(p.Sources.Alone), func(i int) {
		a := p.Sources.Alone[i]
		name := Normalize(a.Name)
		groups[i] = Group{Name: "build-" + name, Reason: fmt.Sprintf("%s builds alone, with what its source release's [build-system] pins with ==: %s", name, a.Reason)}
		var found []Locked
		for _, l := range locked {
			if l.Name == name {
				found = append(found, l)
			}
		}
		switch {
		case len(found) == 0:
			return
		case len(found) > 1 || found[0].Sdist == nil:
			errs[i] = fmt.Errorf("%s: alone %s: %s must hold one source release of it, and holds %d releases", SourcesPath, a.Name, LockPath, len(found))
			return
		}
		s, err := ReadSdist(ctx, up, *found[0].Sdist)
		if err != nil {
			errs[i] = err
			return
		}
		groups[i].Requires, errs[i] = exactRequires(s.Project, found[0].Sdist.URL)
	})
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	requires, err := exactRequires(p.Playwright.Text, p.Playwright.Where)
	if err != nil {
		return nil, err
	}
	return append(groups, Group{
		Name:     PlaywrightGroup,
		Reason:   "Playwright builds alone, from its tag, with what playwright-python's [build-system] pins with ==",
		Requires: requires,
	}), nil
}

// exactRequires returns the entries of project's [build-system] requires
// that pin a version with ==, normalised; where names project.
func exactRequires(project []byte, where string) ([]string, error) {
	var pr struct {
		BuildSystem struct {
			Requires []string `toml:"requires"`
		} `toml:"build-system"`
	}
	if _, err := toml.Decode(string(project), &pr); err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	var out []string
	for _, r := range pr.BuildSystem.Requires {
		n, err := NormalizeRequirement(r)
		if err != nil {
			return nil, fmt.Errorf("%s: [build-system] requires: %w", where, err)
		}
		if m := requirementLine.FindStringSubmatch(n); strings.HasPrefix(m[3], "==") && !strings.Contains(m[3], ",") {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: its [build-system] pins no backend with ==, so its build needs no venv of its own: take it out of %s's alone", where, SourcesPath)
	}
	return out, nil
}

// Settle has uv lock the project, starting from lock, the uv.lock there is
// now, nil for none, and keeping every version it allows, then reads the
// groups alone and the group build, which b gives, from the new lock, and
// locks again until they stay. It returns pyproject.toml, uv.lock and the
// groups alone. In check, it locks nothing: it returns pyproject.toml
// with the groups lock gives, and lock.
func (p *Plan) Settle(ctx context.Context, up *Upstream, b *Backends, lock []byte, check bool) (pyproject, out []byte, alone []Group, err error) {
	if alone, err = p.AloneGroups(ctx, up, lock); err != nil {
		return nil, nil, nil, err
	}
	if pyproject, err = p.Pyproject(alone); err != nil {
		return nil, nil, nil, err
	}
	if p.Project.Build, err = b.For(ctx, pyproject, lock); err != nil {
		return nil, nil, nil, err
	}
	if pyproject, err = p.Pyproject(alone); err != nil || check {
		return pyproject, lock, alone, err
	}
	var moved []string
	for range maxLocks {
		if lock, err = Lock(ctx, up, pyproject, lock); err != nil {
			return nil, nil, nil, err
		}
		next, groupErr := p.AloneGroups(ctx, up, lock)
		if groupErr != nil {
			return nil, nil, nil, groupErr
		}
		build, buildErr := b.For(ctx, pyproject, lock)
		if buildErr != nil {
			return nil, nil, nil, buildErr
		}
		moved = moved[:0]
		for i, g := range next {
			if i >= len(alone) || !slices.Equal(g.Requires, alone[i].Requires) {
				moved = append(moved, g.Name)
			}
		}
		if !slices.Equal(build, p.Project.Build) {
			moved = append(moved, BuildGroup)
		}
		if len(moved) == 0 {
			return pyproject, lock, alone, nil
		}
		alone, p.Project.Build = next, build
		if pyproject, err = p.Pyproject(alone); err != nil {
			return nil, nil, nil, err
		}
	}
	return nil, nil, nil, fmt.Errorf("the groups did not settle after %d locks: each lock moved a package whose build then asked for other backends, last in %s", maxLocks, strings.Join(moved, ", "))
}

// Finish returns every file that follows from pyproject and lock, the
// uv.lock it resolves to, with the groups alone given, by its path: pyproject.toml and uv.lock
// themselves, the Containerfile, build/licences.json,
// python/renovate-bounds.json, ty.toml and ruff.toml; and notes for the
// person running it. It fetches each source release the image builds,
// checked by its sha256 and never run, for its metadata and crates, and
// the metadata of each wheel it takes.
func (p *Plan) Finish(ctx context.Context, up *Upstream, root *os.Root, pyproject, lock []byte, alone []Group) (files map[string][]byte, notes []string, err error) {
	runtime, err := p.runtime(ctx, up, pyproject, lock)
	if err != nil {
		return nil, nil, err
	}
	compiled, err := Compiled(ctx, up, runtime)
	if err != nil {
		return nil, nil, err
	}
	fromSource, err := p.formats(runtime, compiled)
	if err != nil {
		return nil, nil, err
	}
	cf, err := Beside(ctx, up, p.Containerfile, p.Dockerfile)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(fromSource))
	for _, l := range fromSource {
		names = append(names, l.Name)
	}
	if cf, err = SetArg(cf, FromSourceArg, strings.Join(names, ",")); err != nil {
		return nil, nil, err
	}
	notes = slices.Clone(p.Notes)
	table, err := root.ReadFile(LicencesPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		table = nil
	case err != nil:
		return nil, nil, err
	default:
		var label string
		var licenceNotes []string
		if table, label, licenceNotes, err = p.licences(ctx, up, table, runtime, fromSource); err != nil {
			return nil, nil, err
		}
		notes = append(notes, licenceNotes...)
		if cf, err = SetArg(cf, LicencesArg, `"`+label+`"`); err != nil {
			return nil, nil, err
		}
	}
	tags, err := PlaywrightTags(p.Dockerfile)
	if err != nil {
		return nil, nil, err
	}
	caps, err := lockCaps(ctx, up, lock, DistEnvs(p.Args.PythonFullVersion))
	if err != nil {
		return nil, nil, err
	}
	var bounds bytes.Buffer
	if boundsErr := WriteBounds(&bounds, []TagBound{tags}, p.twice(alone), caps); boundsErr != nil {
		return nil, nil, boundsErr
	}
	files = map[string][]byte{
		PyprojectPath:     pyproject,
		LockPath:          lock,
		ContainerfilePath: cf,
		BoundsPath:        bounds.Bytes(),
	}
	for path, data := range map[string][]byte{LicencesPath: table, TyPath: p.Ty, RuffPath: p.Ruff} {
		if data != nil {
			files[path] = data
		}
	}
	return files, notes, nil
}

// twice returns, by their normalised names, the build backends the group
// build names that a group of alone pins at another version, which
// uv.lock then holds at two.
func (p *Plan) twice(alone []Group) []string {
	var out []string
	for _, b := range p.Project.Build {
		name := Normalize(requirementName(b))
		for _, g := range alone {
			if slices.ContainsFunc(g.Requires, func(r string) bool { return Normalize(requirementName(r)) == name }) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// runtime returns the releases of lock the app's venv installs, the
// project's dependencies with no group, by name: what uv export gives,
// each line's marker judged for the image's Python on each architecture,
// which must give the same set, since the image takes one lock for both.
func (p *Plan) runtime(ctx context.Context, up *Upstream, pyproject, lock []byte) ([]Locked, error) {
	if lock == nil {
		return nil, fmt.Errorf("there is no %s: run go run ./cmd/divbast-pins, and commit what it writes", LockPath)
	}
	locked, err := ReadLock(lock)
	if err != nil {
		return nil, err
	}
	exported, err := Export(ctx, up, pyproject, lock, "--no-dev")
	if err != nil {
		return nil, err
	}
	envs := DistEnvs(p.Args.PythonFullVersion)
	sets := make([][]string, len(envs))
	for line := range strings.Lines(string(exported)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		req, marker, _ := strings.Cut(line, ";")
		name, version, ok := strings.Cut(strings.TrimSpace(req), "==")
		if !ok {
			return nil, fmt.Errorf("uv export wrote %q, which pins no version", line)
		}
		for i, env := range envs {
			in := true
			if m := strings.TrimSpace(marker); m != "" {
				if in, err = EvalMarker(m, env); err != nil {
					return nil, fmt.Errorf("uv export: %s: %w", name, err)
				}
			}
			if in {
				sets[i] = append(sets[i], lockKey(name, version))
			}
		}
	}
	for i := range sets {
		slices.Sort(sets[i])
		if !slices.Equal(sets[i], sets[0]) {
			return nil, fmt.Errorf("the app's packages differ between %s and %s: %s on one, %s on the other; the image takes one lock for both",
				envs[0].Dist.PlatformMachine, envs[i].Dist.PlatformMachine, strings.Join(sets[0], " "), strings.Join(sets[i], " "))
		}
	}
	out := make([]Locked, 0, len(sets[0]))
	for _, k := range sets[0] {
		l, ok := locked[k]
		if !ok {
			return nil, fmt.Errorf("uv export names %s, which %s does not hold from PyPI", k, LockPath)
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Locked) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// formats returns the packages of runtime the image builds from their
// source releases, in name order: each compiled names, but those
// sources.toml's wheels names. A package of wheels must be in
// runtime, have compiled wheels, and one for each architecture; a package
// built from source must have a source release; and a package of alone
// must be built from source. Each mistake is an error.
func (p *Plan) formats(runtime []Locked, compiled map[string]bool) ([]Locked, error) {
	byName := map[string]Locked{}
	for _, l := range runtime {
		byName[l.Name] = l
	}
	var errs []error
	wheels := map[string]bool{}
	python := strings.ReplaceAll(p.Args.PythonVersion, ".", "")
	for _, w := range p.Sources.Wheels {
		n := Normalize(w.Name)
		wheels[n] = true
		l, ok := byName[n]
		switch {
		case !ok:
			errs = append(errs, fmt.Errorf("%s: wheels %s: the app's packages no longer hold it: take it out", SourcesPath, w.Name))
			continue
		case !compiled[l.Name]:
			errs = append(errs, fmt.Errorf("%s: wheels %s: %s %s ships no compiled wheel, so the build takes its pure wheel anyway: take it out", SourcesPath, w.Name, l.Name, l.Version))
			continue
		}
		for _, arch := range arches {
			if _, found := l.CompiledWheelFor(python, arch); !found {
				errs = append(errs, fmt.Errorf("%s: wheels %s: %s %s has no manylinux wheel for CPython %s on %s that needs glibc 2.%d or older",
					SourcesPath, w.Name, l.Name, l.Version, p.Args.PythonVersion, arch, maxGlibc))
			}
		}
	}
	var out []Locked
	for _, l := range runtime {
		if !compiled[l.Name] || wheels[l.Name] {
			continue
		}
		if l.Sdist == nil {
			errs = append(errs, fmt.Errorf("%s %s has compiled wheels and no source release to build: name it in %s's wheels, with the reason, to take its wheels", l.Name, l.Version, SourcesPath))
			continue
		}
		out = append(out, l)
	}
	for _, a := range p.Sources.Alone {
		if !slices.ContainsFunc(out, func(l Locked) bool { return l.Name == Normalize(a.Name) }) {
			errs = append(errs, fmt.Errorf("%s: alone %s: the image does not build it from source, so it needs no build of its own: take it out", SourcesPath, a.Name))
		}
	}
	return out, errors.Join(errs...)
}

// Compiled returns, by name, which packages of runtime have C or Rust
// code: those with a compiled wheel or no wheel in uv.lock, and those
// whose release on PyPI ships a compiled wheel for any Python or
// platform. uv.lock holds only the wheels the image's Python can take, so
// a release with compiled wheels for older Pythons alone, and a pure one
// beside them, as frozenlist 1.8.0, reads as pure there; its source
// release still builds its C code.
func Compiled(ctx context.Context, up *Upstream, runtime []Locked) (map[string]bool, error) {
	compiled := make([]bool, len(runtime))
	errs := make([]error, len(runtime))
	each(len(runtime), func(i int) {
		l := runtime[i]
		if !l.Pure() {
			compiled[i] = true
			return
		}
		if l.Sdist == nil {
			return
		}
		u := up.PyPI + "/" + url.PathEscape(l.Name) + "/" + url.PathEscape(l.Version) + "/json"
		body, err := up.get(ctx, u)
		if err != nil {
			errs[i] = err
			return
		}
		var rel struct {
			URLs []struct {
				Filename string `json:"filename"`
			} `json:"urls"`
		}
		if err = json.Unmarshal(body, &rel); err != nil {
			errs[i] = fmt.Errorf("%s: PyPI's answer is no release: %w", u, err)
			return
		}
		for _, f := range rel.URLs {
			if _, _, platform := wheelTags(f.Filename); strings.HasSuffix(f.Filename, ".whl") && platform != "any" {
				compiled[i] = true
			}
		}
	})
	out := map[string]bool{}
	for i, l := range runtime {
		out[l.Name] = compiled[i]
	}
	return out, errors.Join(errs...)
}

// licences returns build/licences.json, the label and notes, as Licences
// writes them, from the metadata of each package of runtime and
// Playwright's, and the crates each of fromSource compiles in.
func (p *Plan) licences(ctx context.Context, up *Upstream, table []byte, runtime, fromSource []Locked) (out []byte, label string, notes []string, err error) {
	sdists := make([]Sdist, len(fromSource))
	errs := make([]error, len(fromSource))
	each(len(fromSource), func(i int) { sdists[i], errs[i] = ReadSdist(ctx, up, *fromSource[i].Sdist) })
	if sdistErr := errors.Join(errs...); sdistErr != nil {
		return nil, "", nil, sdistErr
	}
	bySdist := map[string]Sdist{}
	for i, l := range fromSource {
		bySdist[l.Name] = sdists[i]
	}
	metas := make([]Metadata, len(runtime), len(runtime)+1)
	errs = make([]error, len(runtime))
	each(len(runtime), func(i int) {
		l := runtime[i]
		var text []byte
		var where string
		if s, ok := bySdist[l.Name]; ok {
			text, where = s.Metadata, s.Where
		} else {
			// A wheel's core metadata, which PyPI serves beside it, as
			// PEP 658 says
			where = l.Wheels[0].URL + ".metadata"
			if text, errs[i] = up.get(ctx, where); errs[i] != nil {
				return
			}
		}
		if metas[i], errs[i] = ParseMetadata(text); errs[i] != nil {
			errs[i] = fmt.Errorf("%s: %w", where, errs[i])
		}
	})
	if metaErr := errors.Join(errs...); metaErr != nil {
		return nil, "", nil, metaErr
	}
	metas = append(metas, ProjectMetadata(playwrightName, p.Playwright.Text))
	var crates []Crate
	for i, l := range fromSource {
		shipped, crateErr := ShippedCrates(ctx, up, l.Name, sdists[i])
		if crateErr != nil {
			return nil, "", nil, crateErr
		}
		crates = append(crates, shipped...)
	}
	return Licences(table, metas, crates)
}

// lockCaps returns Caps of every release lock holds, judged for envs:
// each release's Requires-Dist from its wheel's core metadata, which PyPI
// serves beside it, as uv reads it, or, for a release lock holds no wheel
// of, from PyPI's JSON API.
func lockCaps(ctx context.Context, up *Upstream, lock []byte, envs []MarkerEnv) (map[string]Cap, error) {
	locked, err := ReadLock(lock)
	if err != nil {
		return nil, err
	}
	extras, err := LockExtras(lock)
	if err != nil {
		return nil, err
	}
	releases := slices.SortedFunc(maps.Values(locked), func(a, b Locked) int { return strings.Compare(lockKey(a.Name, a.Version), lockKey(b.Name, b.Version)) })
	askers := make([]Asker, len(releases))
	errs := make([]error, len(releases))
	each(len(releases), func(i int) {
		l := releases[i]
		askers[i] = Asker{Name: l.Name, Version: l.Version, Extras: extras[l.Name]}
		if len(l.Wheels) > 0 {
			where := l.Wheels[0].URL + ".metadata"
			text, getErr := up.get(ctx, where)
			if getErr != nil {
				errs[i] = getErr
				return
			}
			m, parseErr := ParseMetadata(text)
			if parseErr != nil {
				errs[i] = fmt.Errorf("%s: %w", where, parseErr)
			}
			askers[i].Requires = m.Requires
			return
		}
		u := up.PyPI + "/" + url.PathEscape(l.Name) + "/" + url.PathEscape(l.Version) + "/json"
		body, getErr := up.get(ctx, u)
		if getErr != nil {
			errs[i] = getErr
			return
		}
		var rel struct {
			Info struct {
				RequiresDist []string `json:"requires_dist"`
			} `json:"info"`
		}
		if jsonErr := json.Unmarshal(body, &rel); jsonErr != nil {
			errs[i] = fmt.Errorf("%s: PyPI's answer is no release: %w", u, jsonErr)
		}
		askers[i].Requires = rel.Info.RequiresDist
	})
	if fetchErr := errors.Join(errs...); fetchErr != nil {
		return nil, fetchErr
	}
	return Caps(askers, envs)
}

// each runs f for 0 to n-1, fetchers at once.
func each(n int, f func(i int)) {
	slots := make(chan struct{}, fetchers)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			f(i)
		})
	}
	wg.Wait()
}

// leaveOut returns deps without each requirement for a package out names.
// A name that no requirement in deps has is an error, so one upstream has
// dropped is not kept for nothing.
func leaveOut(deps []string, out []Named) ([]string, error) {
	var errs []error
	for _, l := range out {
		name := Normalize(l.Name)
		n := len(deps)
		deps = slices.DeleteFunc(deps, func(r string) bool { return Normalize(requirementName(r)) == name })
		if len(deps) == n {
			errs = append(errs, fmt.Errorf("%s leaves out %s, which upstream's requirements do not name: remove it", SourcesPath, l.Name))
		}
	}
	return deps, errors.Join(errs...)
}

// requirementName is the package a normalised requirement names.
func requirementName(r string) string {
	return requirementLine.FindStringSubmatch(r)[1]
}

// requirements fetches the requirements file at u, which must be https at
// a full commit, and each one its -r lines name, relative to it, and
// returns their requirements, in order.
func (up *Upstream) requirements(ctx context.Context, u string) ([]string, error) {
	var out, seen []string
	queue := []string{u}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if slices.Contains(seen, cur) {
			continue
		}
		if seen = append(seen, cur); len(seen) > maxIncludes {
			return nil, fmt.Errorf("%s: its -r lines reach more than %d files", u, maxIncludes)
		}
		switch {
		case !strings.HasPrefix(cur, "https://"):
			return nil, fmt.Errorf("%s names %s, which is not https", SourcesPath, cur)
		case !pinnedByCommit.MatchString(cur):
			return nil, fmt.Errorf("%s names %s, at no full commit: name one by the Containerfile's ARG, as ${CHANGEDETECTION_COMMIT}", SourcesPath, cur)
		}
		text, err := up.get(ctx, cur)
		if err != nil {
			return nil, err
		}
		reqs, includes, err := ParseRequirements(text)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", cur, err)
		}
		out = append(out, reqs...)
		base, err := url.Parse(cur)
		if err != nil {
			return nil, err
		}
		for _, inc := range includes {
			ref, err := url.Parse(inc)
			if err != nil {
				return nil, fmt.Errorf("%s: -r %s: %w", cur, inc, err)
			}
			queue = append(queue, base.ResolveReference(ref).String())
		}
	}
	return out, nil
}

// inProject writes pyproject and lock, nil for none, into a directory of
// its own, runs f there, and removes it, so uv writes nothing in the
// repository.
func inProject(pyproject, lock []byte, f func(dir string) error) error {
	dir, err := os.MkdirTemp("", "divbast-pins-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }() // a temporary copy, nothing to lose
	if writeErr := os.WriteFile(filepath.Join(dir, PyprojectPath), pyproject, 0o600); writeErr != nil {
		return writeErr
	}
	if lock != nil {
		if writeErr := os.WriteFile(filepath.Join(dir, LockPath), lock, 0o600); writeErr != nil {
			return writeErr
		}
	}
	return f(dir)
}

// Lock resolves pyproject, the contents of pyproject.toml, with uv,
// starting from lock, the uv.lock there is now, nil for none, so that
// every version it allows stays. It returns the uv.lock uv writes, and
// writes nothing in the repository, so a set uv cannot resolve leaves
// every file as it was.
func Lock(ctx context.Context, up *Upstream, pyproject, lock []byte) ([]byte, error) {
	var out []byte
	err := inProject(pyproject, lock, func(dir string) error {
		if err := up.UV.Lock(ctx, dir); err != nil {
			return err
		}
		var err error
		out, err = os.ReadFile(filepath.Join(dir, LockPath)) //nolint:gosec // G304: the file uv just wrote in this function's own directory
		return err
	})
	return out, err
}

// Export runs uv export on pyproject and lock, with args, from the lock
// alone.
func Export(ctx context.Context, up *Upstream, pyproject, lock []byte, args ...string) ([]byte, error) {
	var out []byte
	err := inProject(pyproject, lock, func(dir string) error {
		var err error
		out, err = up.UV.Export(ctx, dir, args...)
		return err
	})
	return out, err
}

// CheckDrops fails if any of sources.toml's drops is no longer needed: it
// has uv lock pyproject.toml without their overrides, with the groups
// alone given, keeping lock's versions, and each dropped package must be
// in what uv resolves, so some package still requires it. A resolve that
// fails is an error too: it cannot say.
func (p *Plan) CheckDrops(ctx context.Context, up *Upstream, alone []Group, lock []byte) error {
	if len(p.Project.Drop) == 0 {
		return nil
	}
	pyproject, err := p.undropped(alone)
	if err != nil {
		return err
	}
	undropped, err := Lock(ctx, up, pyproject, lock)
	if err != nil {
		return fmt.Errorf("resolve without %s's drop, to see each is still needed: %w", SourcesPath, err)
	}
	var stale []string
	for _, n := range p.Project.Drop {
		if !bytes.Contains(undropped, []byte("[[package]]\nname = \""+n+"\"\n")) {
			stale = append(stale, n)
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("%s: drop %s is no longer needed: no package of the set requires it, so take it out", SourcesPath, strings.Join(stale, ", "))
	}
	return nil
}
