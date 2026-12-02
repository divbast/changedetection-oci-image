// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package pins

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// upstream is testdata/requirements.txt, an upstream's requirements of
// each kind, parsed for the image.
func upstream(t *testing.T) []Requirement {
	t.Helper()
	f, err := os.Open("testdata/requirements.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	reqs, err := ParseRequirements(f, linux315)
	if err != nil {
		t.Fatalf("ParseRequirements() = %v", err)
	}
	return reqs
}

// byName finds the requirement for name, by its normalised name.
func byName(reqs []Requirement, name string) (Requirement, bool) {
	i := slices.IndexFunc(reqs, func(r Requirement) bool { return Normalize(r.Name) == Normalize(name) })
	if i < 0 {
		return Requirement{}, false
	}
	return reqs[i], true
}

func TestParseRequirements(t *testing.T) {
	t.Parallel()
	reqs := upstream(t)
	for name, spec := range map[string]string{
		"sabctools": "==10.0.0", "httptools": "==0.9.0", "CT3": "==3.4.0.post5",
		"pycparser": "==3.12", "more-itertools": "==11.2.1", "notify2": "==0.3.1",
		"cryptography": ">=3.0",
	} {
		r, ok := byName(reqs, name)
		if !ok || r.Specifier != spec {
			t.Errorf("%s: %+v, %t; want it with %q", name, r, ok, spec)
		}
	}
	for _, name := range []string{"pywin32", "winrt-runtime", "pyobjc-core", "pygobject", "dbus-python"} {
		if r, ok := byName(reqs, name); ok {
			t.Errorf("holds %+v, which is not for Linux and Python 3.15", r)
		}
	}
	// A version-less line beside a pin for the same package yields the pin
	// alone: pycparser and more-itertools
	if n := len(reqs); n != 9 {
		t.Errorf("%d requirements, want 9, one per package", n)
	}
}

func TestParseRequirementsRefuses(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, text, want string }{
		{"include", "-r other.txt\n", "-r other.txt"},
		{"url", "sabctools @ https://example.com/s.tar.gz\n", "@"},
		{"two-pins", "six==1.17.0\nsix==1.16.0\n", "six"},
		{"bad-marker", "six==1.17.0; os_name == 'posix'\n", "os_name"},
		{"no-name", "==1.0\n", "==1.0"},
		{"arbitrary-equality", "six===1.17.0\n", "==="},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseRequirements(strings.NewReader(tt.text), linux315)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseRequirements(%q) = %v, want an error naming %q", tt.text, err, tt.want)
			}
		})
	}
}

// pinsText is a pins.txt of each kind.
const pinsText = `# upstream leaves it unpinned: cryptography>=3.0
cryptography==50.0.2

# needed by python-dateutil, which upstream's list leaves out
tzdata==2026.2

# builds cffi from source
setuptools==82.0.1
`

func TestMergePins(t *testing.T) {
	t.Parallel()
	reqs := upstream(t)
	pins, err := ParsePins(strings.NewReader(pinsText))
	if err != nil {
		t.Fatalf("ParsePins() = %v", err)
	}
	got, err := Merge(reqs, pins)
	if err != nil {
		t.Fatalf("Merge() = %v", err)
	}
	if n := len(got); n != 10 {
		t.Errorf("Merge() gave %d packages, want upstream's 9 and tzdata", n)
	}
	for name, version := range map[string]string{"cryptography": "50.0.2", "tzdata": "2026.2", "sabctools": "10.0.0"} {
		i := slices.IndexFunc(got, func(p Pinned) bool { return p.Name == name })
		if i < 0 || got[i].Version != version {
			t.Errorf("Merge() has %s at %v, want %s", name, got, version)
		}
	}
	if slices.ContainsFunc(got, func(p Pinned) bool { return p.Name == "setuptools" }) {
		t.Error("Merge() put a build backend among the image's packages")
	}
	// Upstream's == pins, and those alone, are upstream's
	for name, upstream := range map[string]bool{"sabctools": true, "cryptography": false, "tzdata": false} {
		if i := slices.IndexFunc(got, func(p Pinned) bool { return p.Name == name }); i < 0 || got[i].Upstream != upstream {
			t.Errorf("Merge() has %s as %+v, want Upstream %t", name, got, upstream)
		}
	}
	if b := Build(pins); len(b) != 1 || b[0].Name != "setuptools" || b[0].Version != "82.0.1" {
		t.Errorf("Build() = %+v, want setuptools 82.0.1 alone", b)
	}

	for _, tt := range []struct{ name, pins, want string }{
		// Upstream leaves cryptography unpinned, and nothing pins it
		{"unpinned-missing", "", "cryptography>=3.0, which upstream leaves unpinned, needs a line in pins.txt: " +
			"cryptography==<version> under # upstream leaves it unpinned: cryptography>=3.0"},
		// Upstream's own pin wins
		{"overrides-upstream", pinsText + "\n# upstream leaves it unpinned: six\nsix==1.16.0\n", "six"},
		{"outside-range", "# upstream leaves it unpinned: cryptography>=3.0\ncryptography==2.9\n", "2.9"},
		{"needed-but-listed", pinsText + "\n# needed by apprise\nhttptools==2.0.0\n", "httptools"},
		{"comment-mismatch", "# upstream leaves it unpinned: cryptography>=4.0\ncryptography==50.0.2\n", ">=4.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pins, err := ParsePins(strings.NewReader(tt.pins))
			if err == nil {
				_, err = Merge(reqs, pins)
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Merge() = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestParsePinsRefuses(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, text, want string }{
		{"no-comment", "cryptography==50.0.2\n", "line 1"},
		{"unknown-kind", "# because\ncryptography==50.0.2\n", "because"},
		{"range", "# builds cffi from source\nsetuptools>=82\n", "setuptools>=82"},
		{"twice", "# builds cffi from source\nsetuptools==82.0.1\n# builds PyYAML from source\nsetuptools==82.0.0\n", "twice"},
		{"twice-runtime", "# needed by apprise\nsix==1.17.0\n# upstream leaves it unpinned: six\nsix==1.16.0\n", "twice"},
		{"twice-alone", "# builds jq alone, which asks for it exactly\ncython==3.2.3\n# builds jq alone\ncython==3.2.4\n", "twice"},
		{"build-neither", "# builds cffi\nsetuptools==82.0.1\n", "neither"},
		{"build-both", "# builds jq alone, from source\ncython==3.2.3\n", "both"},
		{"dangling", "# builds cffi from source\n", "line 1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParsePins(strings.NewReader(tt.text))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParsePins(%q) = %v, want an error naming %q", tt.text, err, tt.want)
			}
		})
	}
}

// TestParsePinsScopes is a package pinned once for each environment: the
// runtime, build.lock's venv, and one package's build alone.
func TestParsePinsScopes(t *testing.T) {
	t.Parallel()
	pins, err := ParsePins(strings.NewReader(`# needed by hatchling
packaging==26.4

# builds chardet from source, for hatchling
packaging==26.4

# builds lxml and numpy from source
cython==3.2.9

# builds jq alone, which asks for Cython 3.2.3 exactly
cython==3.2.3

# builds Playwright alone
setuptools==80.9.0
`))
	if err != nil {
		t.Fatalf("ParsePins() = %v", err)
	}
	types := make([]string, 0, len(pins))
	for _, p := range pins {
		types = append(types, p.DepType())
	}
	if want := []string{DepRuntime, DepBuild, DepBuild, "jq", "playwright"}; !slices.Equal(types, want) {
		t.Errorf("DepType() of each pin = %q, want %q", types, want)
	}
	if b := Build(pins); len(b) != 2 || b[0].Name != "packaging" || b[1].Name != "cython" || b[1].Version != "3.2.9" {
		t.Errorf("Build() = %+v, want build.lock's packaging and Cython 3.2.9 alone", b)
	}
	scoped := Scoped(pins)
	if len(scoped) != 2 || len(scoped["jq"]) != 1 || scoped["jq"][0].Version != "3.2.3" ||
		len(scoped["playwright"]) != 1 || scoped["playwright"][0].Name != "setuptools" {
		t.Errorf("Scoped() = %+v, want jq's Cython 3.2.3 and Playwright's setuptools", scoped)
	}
}

func TestVersionOrder(t *testing.T) {
	t.Parallel()
	// Each is lower than the next, as PEP 440 orders them
	order := []string{"1.0.dev1", "1.0a1", "1.0b2", "1.0rc1", "1.0", "1.0.post1", "1.0.1", "1.1", "3.0", "3.12", "50.0.2", "1!0.1"}
	for i := 0; i+1 < len(order); i++ {
		c, err := compareVersions(order[i], order[i+1])
		if err != nil || c >= 0 {
			t.Errorf("compareVersions(%s, %s) = %d, %v; want below 0", order[i], order[i+1], c, err)
		}
	}
	if c, err := compareVersions("3.0", "3.0.0"); err != nil || c != 0 {
		t.Errorf("compareVersions(3.0, 3.0.0) = %d, %v; want 0", c, err)
	}
	// PEP 440's separators around a pre-release, as s3transfer writes
	// <2.0a.0, are one version with none
	for _, v := range []string{"2.0a.0", "2.0.a0", "2.0-a0", "2.0_a_0"} {
		if c, err := compareVersions(v, "2.0a0"); err != nil || c != 0 {
			t.Errorf("compareVersions(%s, 2.0a0) = %d, %v; want 0", v, c, err)
		}
	}
	if ok, err := Satisfies("1.44.13", "<2.0a.0,>=1.37.4"); err != nil || !ok {
		t.Errorf("Satisfies(1.44.13, <2.0a.0,>=1.37.4) = %t, %v; want true", ok, err)
	}
	for spec, want := range map[string]bool{">=3.0": true, "<50": false, ">=80.9.0,<=82.0.1": false, "!=50.0.2": false, "==50.0.2": true} {
		got, err := Satisfies("50.0.2", spec)
		if err != nil || got != want {
			t.Errorf("Satisfies(50.0.2, %q) = %t, %v; want %t", spec, got, err, want)
		}
	}
	// A compatible release, and a prefix match, as upstream's lists write
	for _, tt := range []struct {
		version, spec string
		want          bool
	}{
		{"50.0.2", "~=50.0", true},
		{"50.1", "~=50.0.0", false},
		{"51.0", "~=50.0", false},
		{"9.2.1", "~=9.2", true},
		{"9.3", "~=9.2", true},
		{"10.0", "~=9.2", false},
		{"9.1", "~=9.2", false},
		{"1.16.0", "~=1.16.0", true},
		{"1.16.3", "~=1.16.0", true},
		{"1.17.0", "~=1.16.0", false},
		{"2.0.1", "!=2.0.*", false},
		{"2.0", "!=2.0.*", false},
		{"2.1.0", "!=2.0.*", true},
		{"2.0.0rc1", "==2.0.*", true},
		{"2.10", "==2.1.*", false},
		{"1.0.post1", "==1.*", true},
	} {
		got, err := Satisfies(tt.version, tt.spec)
		if err != nil || got != tt.want {
			t.Errorf("Satisfies(%s, %q) = %t, %v; want %t", tt.version, tt.spec, got, err, tt.want)
		}
	}
	// PEP 440's exclusive comparisons: >V takes no post-release of V, and
	// <V no pre-release of V, unless V is one itself
	for _, tt := range []struct {
		version, spec string
		want          bool
	}{
		{"1.3.0.post0", ">1.3.0", false},
		{"1.3.0.post1", ">1.3.0.post0", true},
		{"1.3.1", ">1.3.0", true},
		{"2.0rc1", "<2.0", false},
		{"2.0rc1", "<2.0rc2", true},
		{"2.0.dev1", "<2.0", false},
		{"1.9", "<2.0", true},
		{"1.3.0.post0", ">=1.3.0", true},
	} {
		got, err := Satisfies(tt.version, tt.spec)
		if err != nil || got != tt.want {
			t.Errorf("Satisfies(%s, %q) = %t, %v; want %t", tt.version, tt.spec, got, err, tt.want)
		}
	}
	for _, spec := range []string{"===50.0.2", "~=50", ">=50.*", "~=50.*"} {
		if _, err := Satisfies("50.0.2", spec); err == nil {
			t.Errorf("Satisfies(50.0.2, %q): nil error, want one naming it", spec)
		}
	}
}

// TestParseRequirementsShapes is the forms changedetection.io's list
// writes: a space before the specifier, extras, several clauses, and a
// package named twice under markers on the machine, which is read for each
// architecture the image builds for and gives both the same list.
func TestParseRequirementsShapes(t *testing.T) {
	t.Parallel()
	const text = `pytest ~=9.2
requests[socks]
openapi-core[flask] ~= 0.23
lxml !=5.2.0,!=5.2.1,>=6.1.3,<7
litellm>=1.106.2; platform_machine != "armv7l"
litellm>=1.91.5; platform_machine == "armv7l"
jq~=1.13; python_version >= "3.8" and sys_platform == "darwin"
jq~=1.3; python_version >= "3.8" and sys_platform == "linux"
`
	want := []Requirement{
		{Name: "pytest", Specifier: "~=9.2", Line: 1},
		{Name: "requests", Line: 2, Extras: "socks"},
		{Name: "openapi-core", Specifier: "~=0.23", Line: 3, Extras: "flask"},
		{Name: "lxml", Specifier: "!=5.2.0,!=5.2.1,>=6.1.3,<7", Line: 4},
		{Name: "litellm", Specifier: ">=1.106.2", Line: 5},
		{Name: "jq", Specifier: "~=1.3", Line: 8},
	}
	envs := RequirementsEnvs("3.15")
	if len(envs) != 2 {
		t.Fatalf("RequirementsEnvs gave %d platforms; want one each for x86_64 and aarch64", len(envs))
	}
	for _, env := range envs {
		got, err := ParseRequirements(strings.NewReader(text), env)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseRequirements() on %s =\n%+v, %v\nwant\n%+v", env.PlatformMachine, got, err, want)
		}
	}
	// Extras are sorted, normalised and joined; a bracket left open is
	// no requirement
	got, err := ParseRequirements(strings.NewReader("requests[Socks, use_chardet]>=2\n"), envs[0])
	if err != nil || len(got) != 1 || got[0].Extras != "socks,use-chardet" || got[0].Specifier != ">=2" {
		t.Errorf("ParseRequirements of two extras = %+v, %v; want extras socks,use-chardet and >=2", got, err)
	}
	if _, err = ParseRequirements(strings.NewReader("requests[socks\n"), envs[0]); err == nil {
		t.Error("ParseRequirements of an open bracket: nil error, want one")
	}
}

// TestParseRequirementsOptions is a per-line option after a requirement:
// --only-binary, which asks pip for a package's wheel and never its
// source, is dropped and recorded, since the image builds every package
// with C code from source; any other is refused.
func TestParseRequirementsOptions(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Requirement{
		"Pillow>=9.0.0 --only-binary=Pillow\n": {Name: "Pillow", Specifier: ">=9.0.0", Line: 1, Dropped: "--only-binary=Pillow"},
		"# a comment\nPillow>=9.0.0 --only-binary=Pillow  # the image's own\n": {
			Name: "Pillow", Specifier: ">=9.0.0", Line: 2, Dropped: "--only-binary=Pillow",
		},
		"Pillow>=9.0.0 ; sys_platform == 'linux' --only-binary=Pillow\n": {Name: "Pillow", Specifier: ">=9.0.0", Line: 1, Dropped: "--only-binary=Pillow"},
		"Pillow>=9.0.0\n": {Name: "Pillow", Specifier: ">=9.0.0", Line: 1},
	} {
		reqs, err := ParseRequirements(strings.NewReader(text), linux315)
		if err != nil || len(reqs) != 1 || reqs[0] != want {
			t.Errorf("ParseRequirements(%q) = %+v, %v; want %+v alone", text, reqs, err, want)
		}
	}
	reqs, err := ParseRequirements(strings.NewReader("Pillow>=9.0.0 ; sys_platform == 'win32' --only-binary=Pillow\n"), linux315)
	if err != nil || len(reqs) != 0 {
		t.Errorf("ParseRequirements of a Windows-only line = %+v, %v; want none", reqs, err)
	}
	for _, text := range []string{
		"six==1.17.0 --hash=sha256:0000\n",
		"six==1.17.0 --only-binary=six --hash=sha256:0000\n",
		"six==1.17.0 --no-binary=six\n",
		"six==1.17.0 --only-binary\n",
	} {
		_, err = ParseRequirements(strings.NewReader(text), linux315)
		if err == nil || !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), "--") {
			t.Errorf("ParseRequirements(%q) = %v, want an error naming line 1 and the option", text, err)
		}
	}

	// The lock's comment for the package says what was dropped
	pins, err := ParsePins(strings.NewReader("# upstream leaves it unpinned: Pillow>=9.0.0\nPillow==13.0.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Merge([]Requirement{{Name: "Pillow", Specifier: ">=9.0.0", Line: 1, Dropped: "--only-binary=Pillow"}}, pins)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Why, "--only-binary=Pillow") {
		t.Errorf("Merge() = %+v, %v; want Pillow, its comment naming the dropped --only-binary=Pillow", got, err)
	}
}
