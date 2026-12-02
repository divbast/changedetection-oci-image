// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package build

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The fixture's non-machine-readable copyright file, and what the table
// reads it as.
const (
	plainCopyright = "This package was debianized by someone.\n\nPermission is hereby granted, free of charge.\n"
	dep5Copyright  = "Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/\n\n" +
		"Files: *\nLicense: Expat\n\nFiles: doc/*\nLicense: GPL-2+ or Expat\n\nLicense: Expat\n Permission is hereby granted.\n"
)

// fixture is a tree check-licences.py reads, as libcheck lays it out,
// and the table and label it is checked against.
type fixture struct {
	// dists are the venv's packages: each name's METADATA
	dists map[string]string
	// sboms are the CycloneDX SBOMs a package's dist-info carries
	sboms map[string]string
	// notices is Playwright's driver's ThirdPartyNotices.txt
	notices string
	// packages are the DHI packages added, each with its copyright file;
	// a nodejs- one has none
	packages map[string]string
	// carrier is the poppler carrier's SBOM
	carrier string
	table   map[string]any
	expect  string
}

// good is a fixture that passes: a package with a License-Expression,
// one the table reads, a crate SBOM, a bundled npm package, a
// machine-readable and a plain copyright file, DHI's Node, and the
// carrier.
func good() fixture {
	return fixture{
		dists: map[string]string{
			"modern": "Metadata-Version: 2.4\nName: Modern\nVersion: 1\nLicense-Expression: MIT OR Apache-2.0\n",
			"old_pkg": "Metadata-Version: 2.1\nName: old_pkg\nVersion: 1\nLicense: BSD\n" +
				"Classifier: License :: OSI Approved :: BSD License\n",
		},
		sboms:    map[string]string{"modern": `{"components":[{"name":"a","licenses":[{"expression":"Apache-2.0  OR  MIT"}]},{"name":"b","licenses":[{"license":{"id":"Unicode-3.0"}}]}]}`},
		notices:  "microsoft/playwright-core\n\n-\tws@8.17.1 (https://github.com/websockets/ws)\n\n%% ws@8.17.1 NOTICES\n",
		packages: map[string]string{"libdep5": dep5Copyright, "libplain": plainCopyright, "nodejs-24": ""},
		carrier:  `{"components":[{"name":"poppler","licenses":[{"expression":"GPL-2.0-only OR GPL-3.0-only"}]},{"name":"libbz2","licenses":[{"license":{"name":"BSD-variant"}}]}]}`,
		table: map[string]any{
			"own":       map[string]any{"this repository": "BSD-2-Clause", "upstream": "Apache-2.0"},
			"python":    map[string]any{"old-pkg": map[string]any{"metadata": "License: BSD; Classifiers: OSI Approved :: BSD License", "spdx": "BSD-3-Clause"}},
			"npm":       map[string]any{"ws": "MIT"},
			"debian":    map[string]any{"Expat": "MIT", "GPL-2+ or Expat": "GPL-2.0-or-later OR MIT"},
			"copyright": map[string]any{"libplain": map[string]any{"sha256": sum(plainCopyright), "spdx": "X11"}},
			"node":      map[string]any{"nodejs-24": map[string]any{"components": map[string]any{"Node.js": "MIT", "ICU": "Unicode-3.0 AND ICU"}}},
			"sbom":      map[string]any{"BSD-variant": "bzip2-1.0.6"},
		},
		expect: "BSD-2-Clause AND Apache-2.0 AND BSD-3-Clause AND bzip2-1.0.6 AND ICU AND MIT AND Unicode-3.0 AND X11 " +
			"AND (Apache-2.0 OR MIT) AND (GPL-2.0-only OR GPL-3.0-only) AND (GPL-2.0-or-later OR MIT)",
	}
}

// sum is data's sha256, in hex.
func sum(data string) string {
	s := sha256.Sum256([]byte(data))
	return hex.EncodeToString(s[:])
}

// section replaces f's table section name with a copy, and returns it, to change.
func (f *fixture) section(name string) map[string]any {
	s, ok := f.table[name].(map[string]any)
	if !ok {
		panic(name)
	}
	c := maps.Clone(s)
	f.table[name] = c
	return c
}

// checkLicences writes f and runs ./check-licences.py over it, with the
// host's Python.
func checkLicences(t *testing.T, f *fixture) result {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("check-licences.py runs on Python, and there is no python3 on PATH: %v", err)
	}
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	for name, meta := range f.dists {
		write(t, filepath.Join(site, name+"-1.dist-info", "METADATA"), meta)
		if s, ok := f.sboms[name]; ok {
			write(t, filepath.Join(site, name+"-1.dist-info", "sboms", name+".cyclonedx.json"), s)
		}
	}
	write(t, filepath.Join(dir, "notices.txt"), f.notices)
	added := filepath.Join(dir, "added")
	if err = os.MkdirAll(added, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, copyright := range f.packages {
		write(t, filepath.Join(added, name), "Package: "+name+"\n")
		write(t, filepath.Join(added, name+".md5sums"), "")
		if copyright != "" {
			write(t, filepath.Join(dir, "root", "usr", "share", "doc", name, "copyright"), copyright)
		}
	}
	write(t, filepath.Join(dir, "carrier.cdx.json"), f.carrier)
	table, err := json.Marshal(f.table)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "licences.json"), string(table))
	cmd := exec.CommandContext(t.Context(), python, "-I", "check-licences.py", //nolint:gosec // G204: the script is this package's own, and the paths the test's fixture
		"--table", filepath.Join(dir, "licences.json"), "--site", site, "--notices", filepath.Join(dir, "notices.txt"),
		"--added", added, "--root", filepath.Join(dir, "root"), "--sbom", filepath.Join(dir, "carrier.cdx.json"), "--expect", f.expect)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("check-licences.py: %v", err)
		}
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
}

func TestCheckLicencesPasses(t *testing.T) {
	t.Parallel()
	g := good()
	r := checkLicences(t, &g)
	if r.code != 0 || r.stdout != "the licences label names the 11 terms of what the image ships\n" || r.stderr != "" {
		t.Errorf("check-licences = %+v; want 0 and the 11 terms", r)
	}
}

func TestCheckLicencesFails(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		change func(*fixture)
		want   []string
	}{
		{"label-leaves-out", func(f *fixture) { f.expect = strings.Replace(f.expect, " AND X11", "", 1) }, []string{
			"leaves out X11, which the image ships", "set LICENSES in the Containerfile to: " + good().expect,
		}},
		{"label-names-more", func(f *fixture) { f.expect += " AND Zlib" }, []string{"names Zlib, which nothing the image ships declares"}},
		{"label-out-of-order", func(f *fixture) {
			f.expect = strings.Replace(f.expect, "BSD-2-Clause AND Apache-2.0", "Apache-2.0 AND BSD-2-Clause", 1)
		}, []string{"set LICENSES in the Containerfile to: " + good().expect}},
		{"label-unreadable", func(f *fixture) { f.expect += " AND (MIT" }, []string{"the licences label: ", "ends too soon"}},
		{"python-unknown", func(f *fixture) {
			f.dists["new_pkg"] = "Metadata-Version: 2.1\nName: New.Pkg\nVersion: 1\nLicense: MIT\n"
		}, []string{"new-pkg declares no License-Expression, and build/licences.json does not name it", "'License: MIT; Classifiers: '"}},
		{"python-metadata-changed", func(f *fixture) {
			f.dists["old_pkg"] = strings.Replace(f.dists["old_pkg"], "License: BSD\n", "License: GPL\n", 1)
		}, []string{"old-pkg's metadata now says 'License: GPL; Classifiers: OSI Approved :: BSD License'"}},
		{"python-gone", func(f *fixture) { delete(f.dists, "old_pkg") }, []string{"names old-pkg, which the image no longer ships"}},
		{"python-now-declares", func(f *fixture) {
			f.dists["old_pkg"] += "License-Expression: BSD-3-Clause\n"
		}, []string{"old-pkg now declares License-Expression: BSD-3-Clause"}},
		{"python-bad-expression", func(f *fixture) {
			f.dists["modern"] = strings.Replace(f.dists["modern"], "MIT OR Apache-2.0", "MIT OR / Apache-2.0", 1)
		}, []string{"modern's License-Expression", "no part of an SPDX expression"}},
		{"sbom-name-unknown", func(f *fixture) { f.carrier = strings.Replace(f.carrier, "BSD-variant", "BSD-ish", 1) }, []string{
			"gives libbz2 the licence 'BSD-ish', which build/licences.json's sbom table has no SPDX name for",
		}},
		{"crate-expression-unreadable", func(f *fixture) {
			f.sboms["modern"] = strings.Replace(f.sboms["modern"], "Apache-2.0  OR  MIT", "Apache-2.0 OR", 1)
		}, []string{"modern's modern.cyclonedx.json, a", "ends too soon"}},
		{"npm-unknown", func(f *fixture) {
			f.notices = strings.Replace(f.notices, "-\tws@", "-\tyaml@2.6.0 (https://github.com/eemeli/yaml)\n-\tws@", 1)
		}, []string{"bundles the npm package yaml, which build/licences.json's npm table does not name"}},
		{"npm-none", func(f *fixture) { f.notices = "microsoft/playwright-core\n" }, []string{"lists no npm package"}},
		{"debian-name-unknown", func(f *fixture) {
			f.packages["libdep5"] = strings.Replace(dep5Copyright, "Files: *\nLicense: Expat", "Files: *\nLicense: Beerware", 1)
		}, []string{"libdep5's copyright file names the licence 'Beerware'"}},
		{"copyright-changed", func(f *fixture) { f.packages["libplain"] += "More.\n" }, []string{
			"libplain's copyright file changed since build/licences.json read it",
		}},
		{"copyright-unknown", func(f *fixture) { f.packages["libother"] = plainCopyright }, []string{
			"libother's copyright file is not machine-readable, and build/licences.json's copyright table does not name it",
		}},
		{"copyright-missing", func(f *fixture) { f.packages["libnodoc"] = "" }, []string{"libnodoc ships no /usr/share/doc/libnodoc/copyright"}},
		{"copyright-gone", func(f *fixture) { delete(f.packages, "libplain") }, []string{"names libplain, which the image no longer ships"}},
		{"node-unknown", func(f *fixture) {
			delete(f.packages, "nodejs-24")
			f.packages["nodejs-26"] = ""
		}, []string{"ships DHI's nodejs-26, which build/licences.json's node table does not name"}},
		{"table-expression-unreadable", func(f *fixture) {
			f.section("debian")["Expat"] = "MIT AND"
		}, []string{"build/licences.json's SPDX name for libdep5's 'Expat'", "ends too soon"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := good()
			f.dists, f.sboms, f.packages = maps.Clone(f.dists), maps.Clone(f.sboms), maps.Clone(f.packages)
			tt.change(&f)
			r := checkLicences(t, &f)
			if r.code != 1 || r.stdout != "" {
				t.Errorf("check-licences = %+v; want 1 and nothing on stdout", r)
			}
			for _, w := range tt.want {
				if !strings.Contains(r.stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, r.stderr)
				}
			}
		})
	}
}

// TestLicencesTableReads runs the check's own parser over every
// expression build/licences.json holds, so that a table the build would
// refuse fails here first.
func TestLicencesTableReads(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("licences.json")
	if err != nil {
		t.Fatal(err)
	}
	var table map[string]json.RawMessage
	if err = json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, section := range []string{"own", "python", "npm", "debian", "copyright", "node", "sbom"} {
		if _, ok := table[section]; !ok {
			t.Errorf("build/licences.json has no %s section", section)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	code := `import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("check", "check-licences.py")
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)
table = json.load(open("licences.json"))
exprs = list(table["own"].values()) + [e["spdx"] for e in table["python"].values()] + list(table["npm"].values())
exprs += list(table["debian"].values()) + [e["spdx"] for e in table["copyright"].values()] + list(table["sbom"].values())
exprs += [x for n in table["node"].values() for x in n["components"].values()]
for e in exprs:
    check.terms(e)
print(len(exprs))
`
	out, err := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", code).CombinedOutput() //nolint:gosec // G204: the code is the test's own
	if err != nil {
		t.Fatalf("an expression in build/licences.json does not parse: %v: %s", err, out)
	}
}
