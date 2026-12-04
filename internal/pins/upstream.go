// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// upstreamPlan is what pins.txt must change to follow upstream's list,
// as planUpstream reads it from the two alone, before PyPI is asked.
type upstreamPlan struct {
	// comments are the pins whose comment must say what upstream now asks
	// for, by pin index, with the comment each takes.
	comments map[int]string
	// moves are the pins, by index, whose version no longer meets what
	// upstream asks, with upstream's requirement.
	moves map[int]Requirement
	// adds are upstream's requirements no pin is for.
	adds []Requirement
	// pinnedUp are the pins, by index, of any kind but a build backend,
	// for a package upstream now pins with ==, whose pin stands; gone, the
	// "upstream leaves it unpinned" pins of a package upstream no longer
	// names.
	pinnedUp, gone []int
}

// empty reports whether pins.txt already follows upstream's list.
func (p *upstreamPlan) empty() bool {
	return len(p.comments) == 0 && len(p.moves) == 0 && len(p.adds) == 0 && len(p.pinnedUp) == 0 && len(p.gone) == 0
}

// planUpstream reads what pins must change to follow reqs, upstream's
// list: each "upstream leaves it unpinned" comment that no longer says
// upstream's requirement, each pin that no longer meets it, each package
// upstream leaves unpinned that no pin is for, and each such pin of a
// package upstream now pins with ==, or no longer names. A "needed by" pin
// of a package upstream now names unpinned takes upstream's comment, and
// one of a package upstream now pins with == goes. A build backend is
// never read, nor a "needed by" pin of a package upstream does not name.
func planUpstream(pins []Pin, reqs []Requirement) (upstreamPlan, error) {
	plan := upstreamPlan{comments: map[int]string{}, moves: map[int]Requirement{}}
	byName := map[string]int{}
	for i, p := range pins {
		if p.Kind != KindBuild {
			byName[Normalize(p.Name)] = i
		}
	}
	named := map[string]bool{}
	for _, r := range reqs {
		key := Normalize(r.Name)
		named[key] = true
		i, pinned := byName[key]
		if _, up := r.Pinned(); up {
			if pinned {
				plan.pinnedUp = append(plan.pinnedUp, i)
			}
			continue
		}
		if !pinned {
			plan.adds = append(plan.adds, r)
			continue
		}
		want := r.String()
		if pins[i].Kind != KindUnpinned || Normalize(strings.ReplaceAll(strings.TrimPrefix(pins[i].Note, KindUnpinned), " ", "")) != Normalize(want) {
			plan.comments[i] = KindUnpinned + want
		}
		if r.Specifier == "" {
			continue
		}
		ok, err := Satisfies(pins[i].Version, r.Specifier)
		if err != nil {
			return upstreamPlan{}, fmt.Errorf("%s: %w", r.Name, err)
		}
		if !ok {
			plan.moves[i] = r
		}
	}
	for i, p := range pins {
		if p.Kind == KindUnpinned && !named[Normalize(p.Name)] {
			plan.gone = append(plan.gone, i)
		}
	}
	return plan, nil
}

// FollowUpstreamRequirements returns pinsTxt written to follow reqs,
// upstream's list, and a note for each change, as an upstream release's
// own pull request needs it:
//   - each "upstream leaves it unpinned" comment says upstream's
//     requirement as upstream now writes it;
//   - a pin that no longer meets it moves to the newest release that does;
//     one that still meets it stays;
//   - a package upstream now leaves unpinned that no pin is for is pinned
//     at the newest release that meets upstream, under that comment, in
//     the order of the runtime pins' names;
//   - the pin of a package upstream now pins with ==, of any kind but a
//     build backend, goes: upstream's pin stands;
//   - the pin of a package upstream no longer names goes, unless a package
//     of the lock still requires it: then it stays, at its version, as one
//     that package needs.
//
// Then it settles the lock, as pip check reads it (no extra but those
// asked for, CPython on Linux, either architecture), one change at a time,
// reading the lock again after each, so a release it replaced asks
// nothing: each pin a requirement of a locked release no longer meets
// moves, up or down, and each requirement nothing pins is pinned under a
// "needed by" comment, until nothing changes; a new "needed by" pin
// nothing requires once it settles is left out. Each release it takes
// meets upstream and every package of the lock that asks for it, is
// final, is not yanked, and was uploaded at least ReleaseAge ago. A pin
// that cannot move waits while another can, since that move may take away
// what holds it. Each move takes the first pin that can move, in name
// order, so a release taken early can hold another that a different order
// would have freed; once the lock settles, each pin the run moved or added
// is raised to the newest release the settled lock allows. When no pin can
// move (with no release, none old enough, or a requirement that upstream's
// own == pin does not meet), or the lock comes back to one it held before,
// it fails, naming every package held and why, for a person to pin, so that
// pull request stays red; when the cause is a release not yet old enough,
// it passes once it runs again. A package it would add that has C code to
// build from source is refused, naming it: its build backends are a
// person's to pin. A build backend's pin is never touched. pinsTxt as it
// is, and no note, when it follows reqs already; PyPI is asked nothing when
// only comments change.
func FollowUpstreamRequirements(ctx context.Context, c *PyPI, pinsTxt []byte, pins []Pin, reqs []Requirement, envs []MarkerEnv) (out []byte, notes []string, err error) {
	plan, err := planUpstream(pins, reqs)
	if err != nil || plan.empty() {
		return pinsTxt, nil, err
	}
	edits := map[int]pinEdit{}
	if len(plan.moves) == 0 && len(plan.adds) == 0 && len(plan.pinnedUp) == 0 && len(plan.gone) == 0 {
		for i, note := range plan.comments {
			edits[i] = pinEdit{comment: note}
			notes = append(notes, commentNote(&pins[i], note, ""))
		}
		if out, err = editPins(pinsTxt, pins, edits, nil); err != nil {
			return nil, nil, err
		}
		slices.Sort(notes)
		return out, notes, nil
	}
	s := newSettler(c, pins, reqs, envs)
	if settleErr := s.settle(ctx); settleErr != nil {
		return nil, nil, settleErr
	}
	added, notes, err := s.changes(ctx, &plan, edits)
	if err != nil {
		return nil, nil, err
	}
	if out, err = editPins(pinsTxt, pins, edits, added); err != nil {
		return nil, nil, err
	}
	slices.Sort(notes)
	return out, notes, nil
}

// settleChanges bounds the changes settle makes, as a last guard: a
// lock that comes back to a state it has held is caught at once, and a
// chain of new packages, each needing the next, takes one change for each.
const settleChanges = 1000

// upEntry is one package of the runtime lock as settle reads it.
type upEntry struct {
	key, name, version string
	// fixed is a package upstream pins with ==, which never moves.
	fixed bool
	// pin is the index of its pins.txt pin, or -1 for none.
	pin int
	// req is upstream's requirement of a package it leaves unpinned.
	req *Requirement
	// optional is a pin that stays only while the lock requires it: one
	// of a package upstream no longer names, or a new "needed by" pin.
	optional bool
	// from is its version in pins.txt, "" for a new pin; why is what moved
	// or added it.
	from, why string
}

// settler is the state of FollowUpstreamRequirements's settle.
type settler struct {
	c       *PyPI
	pins    []Pin
	reqs    []Requirement
	envs    []MarkerEnv
	entries map[string]*upEntry
	cache   map[string]Locked
}

// newSettler reads the lock pins and reqs give, before any move: each of
// upstream's requirements at upstream's pin, pins.txt's, or none yet, and
// each other runtime pin of pins.txt.
func newSettler(c *PyPI, pins []Pin, reqs []Requirement, envs []MarkerEnv) *settler {
	s := &settler{c: c, pins: pins, reqs: reqs, envs: envs, entries: map[string]*upEntry{}, cache: map[string]Locked{}}
	pinOf := map[string]int{}
	for i, p := range pins {
		if p.Kind != KindBuild {
			pinOf[Normalize(p.Name)] = i
		}
	}
	for i := range reqs {
		r := &reqs[i]
		key := Normalize(r.Name)
		e := &upEntry{key: key, name: key, pin: -1}
		if j, ok := pinOf[key]; ok {
			e.pin, e.name, e.version, e.from = j, pins[j].Name, pins[j].Version, pins[j].Version
		}
		if v, ok := r.Pinned(); ok {
			e.fixed, e.version = true, v
		} else {
			e.req = r
		}
		s.entries[key] = e
	}
	for i, p := range pins {
		key := Normalize(p.Name)
		if p.Kind == KindBuild || s.entries[key] != nil {
			continue
		}
		s.entries[key] = &upEntry{key: key, name: p.Name, version: p.Version, from: p.Version, pin: i, optional: p.Kind == KindUnpinned}
	}
	return s
}

// sorted is the entries, in the order of their names.
func (s *settler) sorted() []*upEntry {
	out := make([]*upEntry, 0, len(s.entries))
	for _, k := range slices.Sorted(maps.Keys(s.entries)) {
		out = append(out, s.entries[k])
	}
	return out
}

// fetch fetches the release of each of entries not yet fetched, a few at
// once, and refuses a new pin whose release builds from source.
func (s *settler) fetch(ctx context.Context, entries []*upEntry) error {
	var need []Pinned
	for _, e := range entries {
		if _, ok := s.cache[e.name+"@"+e.version]; !ok {
			need = append(need, Pinned{Name: e.name, Version: e.version, Upstream: e.fixed})
		}
	}
	got, err := choose(ctx, s.c, need, ChooseFiles)
	if err != nil {
		return err
	}
	for _, l := range got {
		s.cache[l.Name+"@"+l.Version] = l
	}
	for _, e := range entries {
		if l := s.cache[e.name+"@"+e.version]; e.pin < 0 && !e.fixed && l.FromSource {
			return fmt.Errorf("%s: %s %s has C code to build from source, so this tool does not pin it: "+
				"pin it in pins.txt, with the build backends it needs, and run this again", e.why, e.name, e.version)
		}
	}
	return nil
}

// active is the lock as it stands, each release fetched: every entry with
// a version that is not optional, and each optional one a release of it
// requires, in turn. An optional entry nothing requires is never fetched.
func (s *settler) active(ctx context.Context) ([]*upEntry, []Locked, error) {
	in := map[string]bool{}
	for _, e := range s.entries {
		if e.version != "" && !e.optional {
			in[e.key] = true
		}
	}
	for {
		var entries []*upEntry
		for _, e := range s.sorted() {
			if in[e.key] {
				entries = append(entries, e)
			}
		}
		if err := s.fetch(ctx, entries); err != nil {
			return nil, nil, err
		}
		locked := make([]Locked, len(entries))
		for i, e := range entries {
			locked[i] = s.cache[e.name+"@"+e.version]
		}
		grew := false
		for _, e := range s.sorted() {
			if !in[e.key] && e.version != "" && len(requirers(locked, s.reqs, e.key, s.envs)) > 0 {
				in[e.key], grew = true, true
			}
		}
		if !grew {
			return entries, locked, nil
		}
	}
}

// state is every entry's version, as one string, for settle to tell a lock
// it has held before.
func (s *settler) state() string {
	var b strings.Builder
	for _, e := range s.sorted() {
		b.WriteString(e.key + "==" + e.version + "\n")
	}
	return b.String()
}

// settle moves and adds pins, one at a time, until the lock meets
// upstream's list and every requirement of every release in it, or fails,
// naming why. After each change it reads the lock again, so what a release
// it replaced asked never counts. Upstream's own asks come first: each
// package upstream adds or asks another range of goes to the newest
// release that meets upstream, and only then are the releases' own
// requirements judged, each pin they no longer meet moved, and each
// package they need that nothing pins added. A lock that comes back to a
// state it has held would go round for ever, and fails, naming the
// change that brought it back.
//
// A move takes the newest release the lock allows as it stands, and a
// release a later step replaces may have held it lower. So once the lock
// is settled, each pin the run moved or added is raised, one at a time, to
// the newest release the settled lock allows, and the lock settled again,
// until none rises. A raise the lock cannot settle after is undone, and
// that pin raised no further.
func (s *settler) settle(ctx context.Context) error {
	seen := map[string]bool{s.state(): true}
	held := map[string]bool{}
	var before map[string]upEntry
	raised := ""
	for n := 0; ; n++ {
		if n == settleChanges {
			return fmt.Errorf("the lock still changes after %d moves and additions; pin the packages it moves in pins.txt", settleChanges)
		}
		change, err := s.step(ctx)
		if err == nil && change != "" {
			if state := s.state(); seen[state] {
				err = fmt.Errorf("the lock goes round in a circle: %s brings back a lock it has held before, "+
					"so no lock meets every requirement this way; pin the packages in pins.txt", change)
			} else {
				seen[state] = true
			}
		}
		if err != nil {
			if before == nil {
				return err
			}
			s.restore(before)
			held[raised], before = true, nil
			continue
		}
		if change != "" {
			continue
		}
		e, v, err := s.raise(ctx, held)
		if err != nil || e == nil {
			return err
		}
		before, raised = s.snapshot(), e.key
		e.version = v
		state := s.state()
		if seen[state] {
			s.restore(before)
			held[raised], before = true, nil
			continue
		}
		seen[state] = true
	}
}

// raise finds the first pin the run moved or added, and that is not in
// held, which a newer release than its own meets upstream and every
// package of the lock that asks for it, and returns it with the newest.
func (s *settler) raise(ctx context.Context, held map[string]bool) (*upEntry, string, error) {
	entries, locked, err := s.active(ctx)
	if err != nil {
		return nil, "", err
	}
	extras, err := Extras(s.reqs, locked, s.envs)
	if err != nil {
		return nil, "", err
	}
	asks, err := asked(locked, s.envs, extras)
	if err != nil {
		return nil, "", err
	}
	for _, e := range entries {
		if e.fixed || e.version == e.from || held[e.key] {
			continue
		}
		want := ""
		if e.req != nil {
			want = e.req.Specifier
		}
		v, verr := newestMeeting(ctx, s.c, e.name, specsFor(want, asks[e.key]))
		if verr != nil {
			continue
		}
		if newer, serr := Satisfies(v, ">"+e.version); serr == nil && newer {
			return e, v, nil
		}
	}
	return nil, "", nil
}

// snapshot is a copy of every entry, for restore.
func (s *settler) snapshot() map[string]upEntry {
	out := make(map[string]upEntry, len(s.entries))
	for k, e := range s.entries {
		out[k] = *e
	}
	return out
}

// restore puts back the entries snapshot copied, and drops any added since.
func (s *settler) restore(snap map[string]upEntry) {
	s.entries = make(map[string]*upEntry, len(snap))
	for k, e := range snap {
		s.entries[k] = &e
	}
}

// step makes one change to the lock, as settle orders them, and says
// what it did, or "" when the lock is settled.
func (s *settler) step(ctx context.Context) (string, error) {
	// upstream's own asks, which nothing else may override
	for _, e := range s.sorted() {
		if e.fixed || e.req == nil {
			continue
		}
		if e.version != "" {
			if ok, err := Satisfies(e.version, e.req.Specifier); err != nil || ok || e.req.Specifier == "" {
				continue
			}
			e.why = "upstream now asks for " + e.req.String()
		} else {
			e.why = "upstream now asks for " + e.req.String() + ", which pins.txt does not pin"
		}
		v, err := newestMeeting(ctx, s.c, e.name, specsFor(e.req.Specifier, nil))
		if err != nil {
			if e.version != "" {
				return "", fmt.Errorf("%s, and pins.txt pins %s %s: %w", e.why, e.name, e.version, err)
			}
			return "", fmt.Errorf("%s: %w", e.why, err)
		}
		e.version = v
		return "moving " + e.key + " to " + v, nil
	}
	entries, locked, err := s.active(ctx)
	if err != nil {
		return "", err
	}
	extras, err := Extras(s.reqs, locked, s.envs)
	if err != nil {
		return "", err
	}
	asks, err := asked(locked, s.envs, extras)
	if err != nil {
		return "", err
	}
	// each pin a release's requirement no longer meets: the first that can
	// move does, and one that cannot waits, since a move of another may
	// take away what holds it; only when none can does the run fail
	var stuck []error
	for _, e := range entries {
		var unmet, all []string
		for _, a := range asks[e.key] {
			ask := a.who() + " requires " + e.key + a.spec
			all = append(all, ask)
			if ok, serr := Satisfies(e.version, a.spec); serr != nil || !ok {
				unmet = append(unmet, ask)
			}
		}
		if len(unmet) == 0 {
			continue
		}
		why := strings.Join(unmet, "; ")
		if e.fixed {
			stuck = append(stuck, fmt.Errorf("upstream pins %s==%s, and %s: upstream's pin stands, so the lock cannot meet both", e.key, e.version, why))
			continue
		}
		want := ""
		if e.req != nil {
			want = e.req.Specifier
		}
		v, moveErr := newestMeeting(ctx, s.c, e.name, specsFor(want, asks[e.key]))
		if moveErr != nil {
			stuck = append(stuck, fmt.Errorf("%s, and pins.txt pins %s %s: %w", strings.Join(all, "; "), e.name, e.version, moveErr))
			continue
		}
		e.version, e.why = v, why
		return "moving " + e.key + " to " + v + ", as " + why, nil
	}
	if len(stuck) > 0 {
		return "", errors.Join(stuck...)
	}
	// each requirement nothing pins
	for i, e := range entries {
		for _, entry := range locked[i].Requires {
			name, _, _, perr := ParseRequiresDist(entry)
			key := Normalize(name)
			if perr != nil || s.entries[key] != nil || !requires(&locked[i], key, s.envs, extras[e.key]) {
				continue
			}
			n := &upEntry{key: key, name: key, pin: -1, optional: true, why: locked[i].Name + " " + locked[i].Version + " requires " + key}
			if n.version, err = newestMeeting(ctx, s.c, key, specsFor("", asks[key])); err != nil {
				return "", fmt.Errorf("%s, which pins.txt and upstream's list leave out: %w", n.why, err)
			}
			s.entries[key] = n
			return "adding " + key + " " + n.version + ", as " + n.why, nil
		}
	}
	return "", nil
}

// changes records in edits each change settle made to a pins.txt pin,
// and returns the new pins and a note for each change.
func (s *settler) changes(ctx context.Context, plan *upstreamPlan, edits map[int]pinEdit) (added []Pin, notes []string, err error) {
	entries, locked, err := s.active(ctx)
	if err != nil {
		return nil, nil, err
	}
	in := map[string]bool{}
	for _, e := range entries {
		in[e.key] = true
	}
	for _, e := range s.sorted() {
		if e.pin < 0 {
			switch {
			case e.fixed || !in[e.key]:
			case e.req != nil:
				added = append(added, Pin{Name: e.key, Version: e.version, Kind: KindUnpinned, Note: KindUnpinned + e.req.String()})
				notes = append(notes, fmt.Sprintf("upstream now asks for %s, so pins.txt pins %s %s, the newest release that meets it and every package that asks for it, and is at least 3 days old",
					e.req, e.key, e.version))
			default:
				by := requirers(locked, s.reqs, e.key, s.envs)
				added = append(added, Pin{Name: e.key, Version: e.version, Kind: KindNeeded, Note: neededNote(by)})
				notes = append(notes, fmt.Sprintf("%s, which pins.txt and upstream's list leave out, so pins.txt pins %s %s, "+
					"the newest release that meets every package that asks for it and is at least 3 days old", requireText(by), e.key, e.version))
			}
			continue
		}
		p := &s.pins[e.pin]
		switch {
		case e.fixed:
			edits[e.pin] = pinEdit{drop: true}
			notes = append(notes, fmt.Sprintf("upstream now pins %s==%s, which stands, so pins.txt's pin on line %d goes", e.key, e.version, p.Line))
			continue
		case e.optional && !in[e.key]:
			edits[e.pin] = pinEdit{drop: true}
			notes = append(notes, fmt.Sprintf("upstream's list no longer names %s, and nothing in the lock requires it: pins.txt's pin on line %d goes", p.Name, p.Line))
			continue
		}
		edit := pinEdit{}
		if note, ok := plan.comments[e.pin]; ok && e.req != nil {
			edit.comment = note
			notes = append(notes, commentNote(p, note, e.version))
		}
		if e.optional && p.Kind == KindUnpinned {
			by := requirers(locked, s.reqs, e.key, s.envs)
			edit.comment = neededNote(by)
			notes = append(notes, fmt.Sprintf("upstream's list no longer names %s, and %s: pins.txt line %d says %q", p.Name, requireText(by), p.Line-1, edit.comment))
		}
		if e.version != e.from {
			edit.version = e.version
			notes = append(notes, fmt.Sprintf("%s, so pins.txt line %d moves %s from %s to %s, "+
				"the newest release that meets every package that asks for it and is at least 3 days old", e.why, p.Line, p.Name, e.from, e.version))
		}
		if edit != (pinEdit{}) {
			edits[e.pin] = edit
		}
	}
	return added, notes, nil
}

// commentNote is the note for p's comment, now note, with the version
// the pin settles at: the version stays, or moves, as another note says.
func commentNote(p *Pin, note, version string) string {
	still := ""
	if version == "" || version == p.Version {
		still = fmt.Sprintf(", and %s %s still meets it", p.Name, p.Version)
	}
	return fmt.Sprintf("upstream now asks for %s, so pins.txt line %d says %q%s", strings.TrimPrefix(note, KindUnpinned), p.Line-1, note, still)
}

// specsFor is want, when it is not "", and every specifier of asks.
func specsFor(want string, asks []ask) []string {
	var specs []string
	if want != "" {
		specs = append(specs, want)
	}
	for _, a := range asks {
		specs = append(specs, a.spec)
	}
	return specs
}

// requires reports whether l requires the package of normalised name key
// on any of envs, judged with the extras extras asks of l, at any version.
func requires(l *Locked, key string, envs []MarkerEnv, extras []string) bool {
	for _, entry := range l.Requires {
		name, _, marker, err := ParseRequiresDist(entry)
		if err != nil || Normalize(name) != key || Normalize(name) == Normalize(l.Name) {
			continue
		}
		if takes, err := anyEnv(marker, withExtras(envs, extras)); err == nil && takes {
			return true
		}
	}
	return false
}

// requirers are the packages of pkgs that require the package of
// normalised name key, in the order of their names.
func requirers(pkgs []Locked, reqs []Requirement, key string, envs []MarkerEnv) []Locked {
	extras, err := Extras(reqs, pkgs, envs)
	if err != nil {
		extras = nil
	}
	var by []Locked
	for i := range pkgs {
		if requires(&pkgs[i], key, envs, extras[Normalize(pkgs[i].Name)]) {
			by = append(by, pkgs[i])
		}
	}
	slices.SortFunc(by, func(a, b Locked) int { return cmp.Compare(Normalize(a.Name), Normalize(b.Name)) })
	return by
}

// requireText is "a 1.0 requires it", or "a 1.0, b 2.0 require it".
func requireText(by []Locked) string {
	names := make([]string, 0, len(by))
	for _, l := range by {
		names = append(names, Normalize(l.Name)+" "+l.Version)
	}
	if len(by) == 1 {
		return names[0] + " requires it"
	}
	return strings.Join(names, ", ") + " require it"
}

// neededNote is the comment of a pin the packages by need.
func neededNote(by []Locked) string {
	names := make([]string, 0, len(by))
	for _, l := range by {
		names = append(names, Normalize(l.Name)+" "+l.Version)
	}
	which := "which requires it"
	if len(by) > 1 {
		which = "which require it"
	}
	return KindNeeded + strings.Join(names, ", ") + ", " + which + ", though upstream's list leaves it out"
}

// pinEdit is one change to a pin of pins.txt: its comment, its version,
// or the whole pin gone.
type pinEdit struct {
	comment, version string
	drop             bool
}

// editPins returns pinsTxt with edits made to its pins, by index into
// pins, and each pin of added under its comment, before the first runtime
// pin whose name sorts after it, or after the last.
func editPins(pinsTxt []byte, pins []Pin, edits map[int]pinEdit, added []Pin) ([]byte, error) {
	lines := strings.Split(string(pinsTxt), "\n")
	gone := make([]bool, len(lines))
	for i, e := range edits {
		p := pins[i]
		at := p.Line - 1
		if at < 1 || at >= len(lines) || !strings.HasPrefix(lines[at], p.Name+"==") || !strings.HasPrefix(lines[at-1], "#") {
			return nil, fmt.Errorf("pins.txt line %d is not the pin of %s under its comment", p.Line, p.Name)
		}
		switch {
		case e.drop:
			gone[at-1], gone[at] = true, true
			if at+1 < len(lines) && strings.TrimSpace(lines[at+1]) == "" {
				gone[at+1] = true
			} else if at >= 2 && strings.TrimSpace(lines[at-2]) == "" {
				gone[at-2] = true
			}
		default:
			if e.comment != "" {
				lines[at-1] = "# " + e.comment
			}
			if e.version != "" {
				lines[at] = p.Name + "==" + e.version
			}
		}
	}
	before := map[int][]string{}
	for _, a := range added {
		block := []string{"# " + a.Note, a.Name + "==" + a.Version}
		at, last := -1, -1
		for i, p := range pins {
			if p.Kind == KindBuild || edits[i].drop {
				continue
			}
			last = p.Line
			if at < 0 && Normalize(p.Name) > Normalize(a.Name) {
				at = p.Line - 2
			}
		}
		switch {
		case at >= 0:
			before[at] = append(before[at], append(block, "")...)
		case last >= 0:
			before[last] = append(before[last], append([]string{""}, block...)...)
		default:
			before[0] = append(before[0], append(block, "")...)
		}
	}
	for at := range before {
		if len(added) > 1 {
			before[at] = sortBlocks(before[at])
		}
	}
	var b bytes.Buffer
	for i, line := range lines {
		for _, l := range before[i] {
			b.WriteString(l + "\n")
		}
		if gone[i] {
			continue
		}
		b.WriteString(line)
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	// A pin added after the last line, when no newline ends it
	for _, l := range before[len(lines)] {
		b.WriteString("\n" + l)
	}
	return b.Bytes(), nil
}

// sortBlocks puts blocks, each a comment and a pin with a blank line
// before or after, in the order of their pins' names, keeping where the
// blank lines fall.
func sortBlocks(lines []string) []string {
	lead := len(lines) > 0 && lines[0] == ""
	var blocks [][2]string
	for i := 0; i < len(lines); i++ {
		if lines[i] == "" {
			continue
		}
		blocks = append(blocks, [2]string{lines[i], lines[i+1]})
		i++
	}
	slices.SortFunc(blocks, func(a, b [2]string) int {
		an, _, _ := strings.Cut(a[1], "==")
		bn, _, _ := strings.Cut(b[1], "==")
		return cmp.Compare(Normalize(an), Normalize(bn))
	})
	out := make([]string, 0, len(lines))
	for _, bl := range blocks {
		if lead {
			out = append(out, "", bl[0], bl[1])
		} else {
			out = append(out, bl[0], bl[1], "")
		}
	}
	return out
}

// errUpstreamMoved is what -check adds to Merge's errors when pins.txt no
// longer follows upstream's list: the run without -check writes it.
var errUpstreamMoved = errors.New("go run ./cmd/divbast-pins writes pins.txt to follow upstream's list: run it, and commit what it writes")
