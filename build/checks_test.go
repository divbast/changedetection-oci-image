// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package build tests the scripts the Containerfile runs inside its build
// stages: check-locales.sh, against fixture Dockerfiles and a stub locale
// that answers as glibc's does, and check-licences.py, against fixture
// trees laid out as the libcheck stage's, with the host's python3. It
// sees every way each script can fail fail.
package build

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// upstream are the locales changedetection.io's Dockerfile generates, in
// the loop it writes them in.
const upstream = `# This list mirrors the UI translations
RUN for l in cs_CZ de_DE en_GB en_US es_ES fr_FR id_ID it_IT ja_JP ko_KR \
             pl_PL pt_BR ru_RU tr_TR uk_UA zh_CN zh_TW; do \
      sed -i "s/^# *${l}.UTF-8 UTF-8/${l}.UTF-8 UTF-8/" /etc/locale.gen; \
    done \
    && locale-gen
`

// generated is what locale -a lists once the image has upstream's
// locales, as glibc names them, beside C, C.utf8 and POSIX.
var generated = []string{
	"C", "C.utf8", "POSIX", "cs_CZ.utf8", "de_DE.utf8", "en_GB.utf8", "en_US.utf8", "es_ES.utf8", "fr_FR.utf8", "id_ID.utf8",
	"it_IT.utf8", "ja_JP.utf8", "ko_KR.utf8", "pl_PL.utf8", "pt_BR.utf8", "ru_RU.utf8", "tr_TR.utf8", "uk_UA.utf8", "zh_CN.utf8", "zh_TW.utf8",
}

// result is how the script ended.
type result struct {
	code           int
	stdout, stderr string
}

// checkLocales runs ./check-locales.sh on a Dockerfile holding dockerfile,
// with a stub locale first on its PATH that prints listed, one a line, and
// exits with code.
func checkLocales(t *testing.T, dockerfile string, listed []string, code int) result {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Dockerfile")
	write(t, path, dockerfile)
	stub := "#!/bin/sh\nprintf '%s\\n' " + quote(listed) + "\nexit " + strconv.Itoa(code) + "\n"
	bin := filepath.Join(dir, "bin")
	write(t, filepath.Join(bin, "locale"), stub)
	if err := os.Chmod(filepath.Join(bin, "locale"), 0o700); err != nil { //nolint:gosec // G302: the stub must run
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "./check-locales.sh", path) //nolint:gosec // G204: the script is this package's own, and path the test's fixture
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatalf("check-locales.sh: %v", err)
		}
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
}

// quote is each of words in single quotes, for the stub's printf.
func quote(words []string) string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		out = append(out, "'"+w+"'")
	}
	return strings.Join(out, " ")
}

// write writes data to the file at path, making its directory.
func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// without is list with each of drop left out.
func without(list []string, drop ...string) []string {
	var out []string
	for _, l := range list {
		keep := true
		for _, d := range drop {
			keep = keep && l != d
		}
		if keep {
			out = append(out, l)
		}
	}
	return out
}

func TestCheckLocalesPasses(t *testing.T) {
	t.Parallel()
	r := checkLocales(t, upstream, generated, 0)
	if r.code != 0 || !strings.HasPrefix(r.stdout, "17 UTF-8 locales") || r.stderr != "" {
		t.Errorf("check-locales = %+v; want 0 and the 17 locales named", r)
	}
	// glibc may write the codeset as UTF-8 too
	spelled := append(without(generated, "de_DE.utf8"), "de_DE.UTF-8")
	if r := checkLocales(t, upstream, spelled, 0); r.code != 0 {
		t.Errorf("check-locales with de_DE.UTF-8 = %+v; want 0", r)
	}
}

func TestCheckLocalesFails(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, dockerfile string
		listed           []string
		code             int
		want             string
	}{
		// Upstream adds a translation, and its locale with it
		{"upstream-adds", strings.Replace(upstream, "zh_TW;", "zh_TW nl_NL;", 1), generated, 0, "image has none of them: nl_NL"},
		// The image misses one upstream generates
		{"image-misses", upstream, without(generated, "ja_JP.utf8"), 0, "image has none of them: ja_JP"},
		// The image has one upstream does not generate
		{"image-extra", upstream, append(generated, "sv_SE.utf8"), 0, "does not generate: sv_SE"},
		// Upstream's loop is gone, or there are two
		{"no-loop", "RUN locale-gen\n", generated, 0, "0 'for l in"},
		{"two-loops", upstream + upstream, generated, 0, "2 'for l in"},
		// A name the check cannot read as a locale
		{"bad-name", strings.Replace(upstream, "zh_TW;", "zh_TW $EXTRA;", 1), generated, 0, "language_TERRITORY"},
		// locale -a itself fails
		{"locale-fails", upstream, generated, 1, "locale -a failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := checkLocales(t, tt.dockerfile, tt.listed, tt.code)
			if r.code != 1 || !strings.Contains(r.stderr, tt.want) {
				t.Errorf("check-locales = %+v; want 1, and stderr naming %q", r, tt.want)
			}
		})
	}
}
