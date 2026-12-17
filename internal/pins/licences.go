// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// LicencesPath is the table build/check-licences.py reads the image's
// licences by, which Licences keeps in step with the locks.
const LicencesPath = "build/licences.json"

// LicencesArg is the Containerfile's ARG that holds the image's licences
// label.
const LicencesArg = "LICENSES"

// Metadata is what a Python package's core metadata says of it: its
// METADATA, as a wheel carries it, or the PKG-INFO of its source release.
type Metadata struct {
	Name, Expression string
	// HasExpression is true when it declares a License-Expression
	HasExpression bool
	// Declared is what it says of its licence without one, as
	// check-licences.py's declared() writes it
	Declared string
	// Requires are its Requires-Dist entries, in order
	Requires []string
}

// ParseMetadata reads core metadata's headers as Python's email parser,
// which check-licences.py reads them with, does: up to the first empty
// line, a line that starts with a space or a tab going on the one before.
func ParseMetadata(text []byte) (Metadata, error) {
	type field struct{ name, value string }
	var fields []field
	sc := bufio.NewScanner(bytes.NewReader(text))
	sc.Buffer(nil, maxProject)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && len(fields) > 0 {
			fields[len(fields)-1].value += "\n" + line
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields = append(fields, field{strings.ToLower(strings.TrimSpace(name)), strings.TrimLeft(value, " \t")})
	}
	if err := sc.Err(); err != nil {
		return Metadata{}, err
	}
	var m Metadata
	var licence *string
	var classifiers []string
	for _, f := range fields {
		switch f.name {
		case "name":
			if m.Name == "" {
				m.Name = f.value
			}
		case "license-expression":
			if !m.HasExpression {
				m.Expression, m.HasExpression = f.value, strings.TrimSpace(f.value) != ""
			}
		case "license":
			if licence == nil {
				licence = &f.value
			}
		case "requires-dist":
			m.Requires = append(m.Requires, f.value)
		case "classifier":
			if strings.HasPrefix(f.value, "License ::") {
				classifiers = append(classifiers, strings.TrimPrefix(f.value, "License :: "))
			}
		}
	}
	if m.Name == "" {
		return Metadata{}, errors.New("the metadata names no package")
	}
	first := ""
	if licence != nil {
		if lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(*licence), "\r", "\n"), "\n"); len(lines) > 0 {
			first = strings.TrimSpace(lines[0])
		}
	}
	slices.Sort(classifiers)
	m.Declared = "License: " + first + "; Classifiers: " + strings.Join(classifiers, ", ")
	return m, nil
}

// projectLicence is a pyproject.toml's [project] license, as an SPDX
// expression in a string.
var projectLicence = regexp.MustCompile(`(?m)^license\s*=\s*"([^"]*)"\s*$`)

// ProjectMetadata is the metadata of a package built from its
// pyproject.toml, project, as name: what it declares as license, as a
// License-Expression, which setuptools writes from a string; none, when
// its license is not one.
func ProjectMetadata(name string, project []byte) Metadata {
	m := Metadata{Name: name, Declared: "License: ; Classifiers: "}
	if l := projectLicence.FindSubmatch(project); l != nil {
		m.Expression, m.HasExpression = string(l[1]), true
	}
	return m
}

// Licences returns the licences label of an image whose Python packages
// have metas, and compile in crates, with table, build/licences.json,
// giving what the rest of the image ships, and the table as it should be,
// as check-licences.py reads them:
//   - table's own terms, first this repository's, then the rest;
//   - each package's License-Expression, or, for one that declares none,
//     the expression table's python entry for it gives, which holds when
//     the entry's metadata is the package's;
//   - each crate's licence, as the SBOM maturin writes beside the wheel
//     gives it (ShippedCrates);
//   - table's other terms, which the build reads from what the tool cannot
//     see before it: the npm packages of Playwright's driver, the DHI
//     packages, Node and the poppler carrier, and check-licences.py holds
//     to the tree.
//
// A python entry for a package that now declares a License-Expression is
// taken out, and so is one for a package no meta names: the expression,
// or the package's absence, wins, and the label follows it. A package
// that declares no License-Expression and has no entry, or whose entry
// was read from other metadata, is a note, and its terms are left out:
// only a person reading its licence files can say them, and the build's
// check fails, naming it, until one does. A table or an expression that
// cannot be read is an error.
func Licences(table []byte, metas []Metadata, crates []Crate) (out []byte, label string, notes []string, err error) {
	var t struct {
		Own    map[string]string `json:"own"`
		Python map[string]struct {
			Metadata string `json:"metadata"`
			SPDX     string `json:"spdx"`
		} `json:"python"`
		Other *[]string `json:"other"`
	}
	if err = json.Unmarshal(table, &t); err != nil {
		return nil, "", nil, fmt.Errorf("%s: %w", LicencesPath, err)
	}
	mine, ok := t.Own["this repository"]
	if !ok || t.Other == nil {
		return nil, "", nil, fmt.Errorf("%s names no own licence of this repository, or no other terms", LicencesPath)
	}
	first := map[string]bool{}
	if err = SPDXTerms(mine, first); err != nil {
		return nil, "", nil, fmt.Errorf("%s's own licence: %w", LicencesPath, err)
	}
	found := map[string]bool{}
	var errs []error
	for what, expression := range t.Own {
		errs = append(errs, wrap(LicencesPath+"'s own licence of "+what, SPDXTerms(expression, found)))
	}
	for _, term := range *t.Other {
		errs = append(errs, wrap(LicencesPath+"'s other terms", SPDXTerms(term, found)))
	}
	for _, c := range crates {
		errs = append(errs, wrap("the licence of the crate "+c.Name+" "+c.Version, SPDXTerms(c.Licence, found)))
	}
	var drop []string
	seen := map[string]bool{}
	for _, m := range metas {
		name := Normalize(m.Name)
		seen[name] = true
		entry, listed := t.Python[name]
		switch {
		case m.HasExpression:
			errs = append(errs, wrap(name+"'s License-Expression", SPDXTerms(m.Expression, found)))
			if listed {
				drop = append(drop, name)
				notes = append(notes, fmt.Sprintf("%s now declares License-Expression: %s, so its entry in %s is taken out", name, m.Expression, LicencesPath))
			}
		case !listed:
			notes = append(notes, fmt.Sprintf("%s declares no License-Expression, and %s does not name it: read its licence files, and add it, "+
				"with its metadata, %q; the build fails until then", name, LicencesPath, m.Declared))
		case entry.Metadata != m.Declared:
			notes = append(notes, fmt.Sprintf("%s's metadata now says %q, where %s read %q: read its licence files again, and update its entry; "+
				"the build fails until then", name, m.Declared, LicencesPath, entry.Metadata))
		default:
			errs = append(errs, wrap(LicencesPath+"'s entry for "+name, SPDXTerms(entry.SPDX, found)))
		}
	}
	for name := range t.Python {
		if !seen[name] {
			drop = append(drop, name)
			notes = append(notes, fmt.Sprintf("the image no longer ships %s, so its entry in %s is taken out", name, LicencesPath))
		}
	}
	if jerr := errors.Join(errs...); jerr != nil {
		return nil, "", nil, jerr
	}
	slices.Sort(notes)
	var words []string
	for term := range first {
		words = append(words, term)
		delete(found, term)
	}
	slices.Sort(words)
	label = strings.Join(append(words, sortedTerms(found)...), " AND ")
	if len(drop) == 0 {
		return table, label, notes, nil
	}
	if out, err = dropPython(table, drop); err != nil {
		return nil, "", nil, err
	}
	return out, label, notes, nil
}

// wrap names what an error is of, or is nil.
func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// member is one member of a JSON object, its value as it is written.
type member struct {
	key   string
	value json.RawMessage
}

// members returns an object's members, in their order.
func members(raw []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.Join(err, errors.New("not a JSON object"))
	}
	var out []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("a key is %v", tok)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		out = append(out, member{key, value})
	}
	return out, nil
}

// object writes members as a compact JSON object.
func object(ms []member) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key) //nolint:errchkjson // a string always marshals
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// dropPython returns table with the python entries of names taken out,
// every other member in its place, indented by two spaces as it is.
func dropPython(table []byte, names []string) ([]byte, error) {
	top, err := members(table)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", LicencesPath, err)
	}
	for i := range top {
		if top[i].key != "python" {
			continue
		}
		python, perr := members(top[i].value)
		if perr != nil {
			return nil, fmt.Errorf("%s's python table: %w", LicencesPath, perr)
		}
		python = slices.DeleteFunc(python, func(m member) bool { return slices.Contains(names, m.key) })
		top[i].value = object(python)
	}
	var compact, out bytes.Buffer
	if err := json.Compact(&compact, object(top)); err != nil {
		return nil, err
	}
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
