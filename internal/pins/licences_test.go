// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"reflect"
	"strings"
	"testing"
)

// TestParseMetadata reads what check-licences.py's declared() reads: the
// License field's first line, after its leading space and folded lines,
// and the licence classifiers, sorted and without their prefix.
func TestParseMetadata(t *testing.T) {
	t.Parallel()
	text := "Metadata-Version: 2.1\nName: Flask-RESTful\nVersion: 0.3.10\nLicense: \n        BSD\n        Copyright the authors\n" +
		"Classifier: Topic :: Internet\nClassifier: License :: Public Domain\nClassifier: License :: OSI Approved :: BSD License\n" +
		"Requires-Dist: aniso8601>=0.82\nRequires-Dist: six>=1.3.0\nLicense-Expression: \n\nLicense-Expression: MIT\nRequires-Dist: pytz\n"
	m, err := ParseMetadata([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	want := Metadata{
		Name: "Flask-RESTful", Declared: "License: BSD; Classifiers: OSI Approved :: BSD License, Public Domain",
		Requires: []string{"aniso8601>=0.82", "six>=1.3.0"},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("ParseMetadata() = %+v; want %+v, an empty License-Expression and nothing after the headers read as none", m, want)
	}
	if _, err = ParseMetadata([]byte("Version: 1\n")); err == nil {
		t.Error("ParseMetadata() of metadata with no Name = nil; want an error")
	}
}

// licencesTable is a build/licences.json, written as the repository's is.
const licencesTable = `{
  "own": {
    "this repository": "BSD-2-Clause",
    "upstream": "Apache-2.0"
  },
  "python": {
    "zeta": {
      "metadata": "License: BSD; Classifiers: ",
      "spdx": "BSD-3-Clause"
    },
    "old-pkg": {
      "metadata": "License: MIT; Classifiers: ",
      "spdx": "MIT"
    },
    "gone": {
      "metadata": "License: ISC; Classifiers: ",
      "spdx": "ISC"
    }
  },
  "npm": {},
  "other": [
    "Zlib",
    "(Apache-2.0 OR MIT)"
  ]
}
`

// TestLicences writes the label from the table's own and other terms,
// each package's metadata and each crate's licence, takes out the entry of a package that now
// declares an expression and of one the image no longer ships, leaving
// the rest of the table as it is written, and notes, leaving out its
// terms, a package it cannot resolve.
func TestLicences(t *testing.T) {
	t.Parallel()
	metas := []Metadata{
		{Name: "Zeta", Declared: "License: BSD; Classifiers: "},
		{Name: "old_pkg", Expression: "MIT or 0BSD", HasExpression: true},
		{Name: "unread", Declared: "License: GPL; Classifiers: "},
		ProjectMetadata("playwright", []byte("[project]\nname = \"playwright\"\nlicense = \"Apache-2.0 WITH LLVM-exception\"\n")),
	}
	crates := []Crate{{"winapi", "0.3.9", "MIT OR BSL-1.0"}, {"zlib-rs", "0.5.0", "Zlib"}}
	out, label, notes, err := Licences([]byte(licencesTable), metas, crates)
	if err != nil {
		t.Fatal(err)
	}
	if want := "BSD-2-Clause AND Apache-2.0 AND BSD-3-Clause AND Zlib AND (0BSD OR MIT) AND (Apache-2.0 OR MIT) AND (Apache-2.0 WITH LLVM-exception) AND (BSL-1.0 OR MIT)"; label != want {
		t.Errorf("Licences() label =\n%s\nwant\n%s", label, want)
	}
	want := strings.Replace(licencesTable, `,
    "old-pkg": {
      "metadata": "License: MIT; Classifiers: ",
      "spdx": "MIT"
    },
    "gone": {
      "metadata": "License: ISC; Classifiers: ",
      "spdx": "ISC"
    }`, "", 1)
	if string(out) != want {
		t.Errorf("Licences() table =\n%s\nwant\n%s", out, want)
	}
	joined := strings.Join(notes, "\n")
	for _, w := range []string{"old-pkg now declares License-Expression: MIT or 0BSD", "no longer ships gone", "unread declares no License-Expression"} {
		if !strings.Contains(joined, w) {
			t.Errorf("notes =\n%s\nwant one saying %q", joined, w)
		}
	}

	// Metadata other than the entry's: the entry's terms are left out
	metas[0].Declared = "License: MIT; Classifiers: "
	_, label, notes, err = Licences([]byte(licencesTable), metas[:1], nil)
	if err != nil || strings.Contains(label, "BSD-3-Clause") || len(notes) != 3 || !strings.Contains(notes[2], "zeta's metadata now says") {
		t.Errorf("Licences() with zeta's metadata changed = %q, %q, %v; want no BSD-3-Clause, and a note naming zeta", label, notes, err)
	}

	// A table the check could not read either
	for _, bad := range []string{`{"own": {"this repository": "BSD-2-Clause"}}`, `{"own": {"this repository": "BSD-2-Clause"}, "other": ["MIT AND"]}`} {
		if _, _, _, err = Licences([]byte(bad), nil, nil); err == nil {
			t.Errorf("Licences(%s) = nil; want an error", bad)
		}
	}
	if _, _, _, err = Licences([]byte(licencesTable), nil, []Crate{{"odd", "1.0.0", "MIT OR"}}); err == nil || !strings.Contains(err.Error(), "odd 1.0.0") {
		t.Errorf("Licences() with a crate licence that is no SPDX expression = %v; want an error naming the crate", err)
	}
}

// TestSPDXTerms writes each expression in check-licences.py's normal
// form, splitting its top-level AND.
func TestSPDXTerms(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{"MIT", []string{"MIT"}},
		{"mit and Zlib", []string{"mit", "Zlib"}},
		{"(MIT OR Apache-2.0) AND (Zlib AND ISC)", []string{"ISC", "Zlib", "(Apache-2.0 OR MIT)"}},
		{"((B OR A) OR C) OR A", []string{"((A OR B) OR A OR C)"}},
		{"GPL-2.0-or-later WITH Autoconf-exception-2.0", []string{"(GPL-2.0-or-later WITH Autoconf-exception-2.0)"}},
		{"MIT OR MIT", []string{"MIT"}},
	} {
		set := map[string]bool{}
		if err := SPDXTerms(tt.in, set); err != nil {
			t.Errorf("SPDXTerms(%q) = %v", tt.in, err)
			continue
		}
		if got := sortedTerms(set); strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("SPDXTerms(%q) = %q; want %q", tt.in, got, tt.want)
		}
	}
	for _, bad := range []string{"MIT OR", "(MIT", "MIT / Zlib", "MIT WITH AND", "MIT Zlib"} {
		if err := SPDXTerms(bad, map[string]bool{}); err == nil {
			t.Errorf("SPDXTerms(%q) = nil; want an error", bad)
		}
	}
}
