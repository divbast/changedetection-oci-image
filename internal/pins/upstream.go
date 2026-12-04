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
	// pinnedUp are the pins, by index, for a package upstream now pins
	// with ==, whose pin stands; gone, those for a package upstream no
	// longer names.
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
// of a package upstream now names unpinned takes upstream's comment. A
// build backend is never read, nor a "needed by" pin of a package
// upstream does not name, nor one upstream pins with ==, which Merge
// refuses.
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
			if pinned && pins[i].Kind == KindUnpinned {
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
//     the order of the runtime pins' names, and so is each package it
//     needs that pins.txt and upstream's list leave out, under a "needed
//     by" comment, and each package those need, in turn;
//   - the pin of a package upstream now pins with ==, or no longer names,
//     goes, unless a package of the lock still requires it: then it stays,
//     at its version, as one that package needs.
//
// Each release it takes meets what upstream and every package of the lock
// ask of it, is final, is not yanked, and was uploaded at least ReleaseAge
// ago. With none, or none old enough, it fails, naming the package and
// why, so that pull request stays red; once a release is old enough, it
// passes when it runs again. A package it would add that has C code to
// build from source is refused, naming it: its build backends are a
// person's to pin. A build backend's pin is never touched, nor is a
// "needed by" pin's version, but where upstream's list now names it.
// pinsTxt as it is, and no note, when it follows reqs already; PyPI is
// asked nothing when only comments change.
func FollowUpstreamRequirements(ctx context.Context, c *PyPI, pinsTxt []byte, pins []Pin, reqs []Requirement, envs []MarkerEnv) (out []byte, notes []string, err error) {
	plan, err := planUpstream(pins, reqs)
	if err != nil || plan.empty() {
		return pinsTxt, nil, err
	}
	edits := map[int]pinEdit{}
	for i, note := range plan.comments {
		edits[i] = pinEdit{comment: note}
		if _, moving := plan.moves[i]; !moving {
			notes = append(notes, fmt.Sprintf("upstream now asks for %s, so pins.txt line %d says %q, and %s %s still meets it",
				strings.TrimPrefix(note, KindUnpinned), pins[i].Line-1, note, pins[i].Name, pins[i].Version))
		}
	}
	for _, i := range plan.pinnedUp {
		edits[i] = pinEdit{drop: true}
		notes = append(notes, fmt.Sprintf("upstream now pins %s with ==, which stands, so pins.txt's pin on line %d goes", pins[i].Name, pins[i].Line))
	}
	var added []Pin
	if len(plan.moves) > 0 || len(plan.adds) > 0 || len(plan.gone) > 0 {
		f := upstreamFollower{c: c, pins: pins, reqs: reqs, envs: envs, plan: &plan}
		if lockErr := f.lock(ctx); lockErr != nil {
			return nil, nil, lockErr
		}
		goneNotes := f.leave(edits)
		moveNotes, moveErr := f.move(ctx, edits)
		if moveErr != nil {
			return nil, nil, moveErr
		}
		var addNotes []string
		if added, addNotes, err = f.add(ctx); err != nil {
			return nil, nil, err
		}
		notes = slices.Concat(notes, goneNotes, moveNotes, addNotes)
	}
	if out, err = editPins(pinsTxt, pins, edits, added); err != nil {
		return nil, nil, err
	}
	slices.Sort(notes)
	return out, notes, nil
}

// upstreamFollower is what FollowUpstreamRequirements reads once PyPI is
// asked: the lock as pins.txt stands, and what each package of it asks.
type upstreamFollower struct {
	c      *PyPI
	pins   []Pin
	reqs   []Requirement
	envs   []MarkerEnv
	plan   *upstreamPlan
	locked []Locked
	// kept is the lock without the packages whose pins go.
	kept []Locked
}

// lock reads the lock pins.txt gives as it stands: upstream's own pins,
// and every runtime pin at its version, those that go included, and none
// for a package to be added.
func (f *upstreamFollower) lock(ctx context.Context) error {
	var current []Pinned
	upstream := map[string]bool{}
	for _, r := range f.reqs {
		if v, ok := r.Pinned(); ok {
			upstream[Normalize(r.Name)] = true
			current = append(current, Pinned{Name: r.Name, Version: v, Upstream: true})
		}
	}
	for _, p := range f.pins {
		if p.Kind != KindBuild && !upstream[Normalize(p.Name)] {
			current = append(current, Pinned{Name: p.Name, Version: p.Version})
		}
	}
	var err error
	f.locked, err = choose(ctx, f.c, current, ChooseFiles)
	return err
}

// leave decides each pin of a package upstream no longer names: it goes,
// unless a package of the lock that stays requires it, when it stays as
// one that package needs. It records each in edits, keeps f.kept, and
// returns a note for each.
func (f *upstreamFollower) leave(edits map[int]pinEdit) []string {
	going := map[string]int{}
	for _, i := range f.plan.gone {
		going[Normalize(f.pins[i].Name)] = i
	}
	needed := map[string][]Locked{}
	for grew := true; grew; {
		grew = false
		var stay []Locked
		for _, l := range f.locked {
			if _, ok := going[Normalize(l.Name)]; !ok {
				stay = append(stay, l)
			}
		}
		for _, key := range slices.Sorted(maps.Keys(going)) {
			if by := requirers(stay, f.reqs, key, f.envs); len(by) > 0 {
				needed[key] = by
				delete(going, key)
				grew = true
			}
		}
	}
	notes := make([]string, 0, len(needed)+len(going))
	for key, by := range needed {
		i := slices.IndexFunc(f.pins, func(p Pin) bool { return p.Kind == KindUnpinned && Normalize(p.Name) == key })
		note := neededNote(by)
		edits[i] = pinEdit{comment: note}
		notes = append(notes, fmt.Sprintf("upstream's list no longer names %s, and %s: pins.txt line %d says %q",
			f.pins[i].Name, requireText(by), f.pins[i].Line-1, note))
	}
	for _, i := range going {
		edits[i] = pinEdit{drop: true}
		notes = append(notes, fmt.Sprintf("upstream's list no longer names %s, and nothing in the lock requires it: pins.txt's pin on line %d goes",
			f.pins[i].Name, f.pins[i].Line))
	}
	for _, l := range f.locked {
		if _, ok := going[Normalize(l.Name)]; !ok {
			f.kept = append(f.kept, l)
		}
	}
	return notes
}

// move moves each pin that no longer meets upstream to the newest
// release that meets upstream and every package of the lock that asks
// for it, records each in edits, and returns a note for each.
func (f *upstreamFollower) move(ctx context.Context, edits map[int]pinEdit) ([]string, error) {
	asks, err := f.asks(f.kept)
	if err != nil {
		return nil, err
	}
	var notes []string
	for _, i := range slices.Sorted(maps.Keys(f.plan.moves)) {
		r, p := f.plan.moves[i], f.pins[i]
		version, err := newestMeeting(ctx, f.c, p.Name, specsFor(r.Specifier, asks[Normalize(p.Name)]))
		if err != nil {
			return nil, fmt.Errorf("upstream now asks for %s, and pins.txt line %d pins %s %s, which does not meet it: %w", r, p.Line, p.Name, p.Version, err)
		}
		e := edits[i]
		e.version = version
		edits[i] = e
		notes = append(notes, fmt.Sprintf("upstream now asks for %s, so pins.txt line %d says so, and line %d moves %s from %s to %s, "+
			"the newest release that meets it and is at least 3 days old", r, p.Line-1, p.Line, p.Name, p.Version, version))
	}
	return notes, nil
}

// add pins each package upstream now leaves unpinned that no pin is for,
// and then each package one of those needs that pins.txt and upstream's
// list leave out, until none is left; and returns the new pins, and a
// note for each.
func (f *upstreamFollower) add(ctx context.Context) ([]Pin, []string, error) {
	if len(f.plan.adds) == 0 {
		return nil, nil, nil
	}
	have := map[string]bool{}
	for _, l := range f.kept {
		have[Normalize(l.Name)] = true
	}
	for _, r := range f.reqs {
		have[Normalize(r.Name)] = true
	}
	all := slices.Clone(f.kept)
	var (
		out   []Pin
		notes []string
		fresh []Locked
	)
	pin := func(name, want, why string, asks []ask) error {
		version, err := newestMeeting(ctx, f.c, name, specsFor(want, asks))
		if err != nil {
			return fmt.Errorf("%s: %w", why, err)
		}
		l, err := ChooseFiles(ctx, f.c, Pinned{Name: name, Version: version})
		if err != nil {
			return fmt.Errorf("%s: %w", why, err)
		}
		if l.FromSource {
			return fmt.Errorf("%s: %s %s has C code to build from source, so this tool does not pin it: "+
				"pin it in pins.txt, with the build backends it needs, and run this again", why, name, version)
		}
		have[Normalize(name)] = true
		all = append(all, l)
		fresh = append(fresh, l)
		return nil
	}
	asks, err := f.asks(all)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range f.plan.adds {
		if pinErr := pin(r.Name, r.Specifier, "upstream now asks for "+r.String()+", which pins.txt does not pin", asks[Normalize(r.Name)]); pinErr != nil {
			return nil, nil, pinErr
		}
		l := all[len(all)-1]
		out = append(out, Pin{Name: Normalize(r.Name), Version: l.Version, Kind: KindUnpinned, Note: KindUnpinned + r.String()})
		notes = append(notes, fmt.Sprintf("upstream now asks for %s, so pins.txt pins %s %s, the newest release that meets it and is at least 3 days old",
			r, r.Name, l.Version))
	}
	// Each package a new pin needs that nothing pins, in turn
	for len(fresh) > 0 {
		from := fresh
		fresh = nil
		if asks, err = f.asks(all); err != nil {
			return nil, nil, err
		}
		for _, key := range missing(from, f.reqs, all, have, f.envs) {
			by := requirers(from, f.reqs, key, f.envs)
			why := requireText(by) + ", which pins.txt and upstream's list leave out"
			if pinErr := pin(key, "", why, asks[key]); pinErr != nil {
				return nil, nil, pinErr
			}
			l := all[len(all)-1]
			out = append(out, Pin{Name: key, Version: l.Version, Kind: KindNeeded})
			notes = append(notes, fmt.Sprintf("%s, so pins.txt pins %s %s, the newest release that meets every package that asks for it and is at least 3 days old",
				why, key, l.Version))
		}
	}
	for i := range out {
		if out[i].Kind == KindNeeded {
			out[i].Note = neededNote(requirers(all, f.reqs, out[i].Name, f.envs))
		}
	}
	return out, notes, nil
}

// asks is what each package of pkgs asks of each it requires, with the
// extras upstream and pkgs ask of it.
func (f *upstreamFollower) asks(pkgs []Locked) (map[string][]ask, error) {
	extras, err := Extras(f.reqs, pkgs, f.envs)
	if err != nil {
		return nil, err
	}
	return asked(pkgs, f.envs, extras)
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

// missing are the packages, by normalised name and in order, that a
// package of from requires and have does not hold.
func missing(from []Locked, reqs []Requirement, all []Locked, have map[string]bool, envs []MarkerEnv) []string {
	extras, err := Extras(reqs, all, envs)
	if err != nil {
		extras = nil
	}
	seen := map[string]bool{}
	for i := range from {
		for _, entry := range from[i].Requires {
			name, _, _, perr := ParseRequiresDist(entry)
			key := Normalize(name)
			if perr != nil || have[key] || seen[key] {
				continue
			}
			if requires(&from[i], key, envs, extras[Normalize(from[i].Name)]) {
				seen[key] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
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
