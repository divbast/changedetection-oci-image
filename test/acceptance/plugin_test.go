// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// The plugin recipe, which the README gives users word for word, and the
// projects of the packages the suite installs with it.
const (
	recipeDir = "testdata/plugin"
	// fixturePlugin is a plugin under changedetection.io's entry point
	// group, which needs pluggy, a package the image already has.
	fixturePlugin = "divbast_fixture_plugin-1.0-py3-none-any.whl"
	// clashWheel is a package named pluggy, at another version than the
	// image's, with nothing in it.
	clashWheel = "pluggy-0.0.1-py3-none-any.whl"
	// pluginText is what the fixture plugin's hook writes beside every
	// watch in the watch list.
	pluginText = "Divbast fixture plugin ran"
	// pythonDevLabel names the Python -dev image the recipe builds in.
	pythonDevLabel = "io.github.divbast.plugins.python-dev"
)

// clashLine is the recipe's refusal of a package the image already has.
const clashLine = "ERROR: the plugins need other versions of packages the image already has, " +
	"which Python would not load: pluggy. Choose plugin versions that work with the image's own packages."

// What pip prints when plugins.txt names a file with no hash, and one
// whose hash differs from the file's, in hash-checking mode.
const (
	noHashLine    = "ERROR: Hashes are required in --require-hashes mode, but they are missing from some requirements. Here is a list of those requirements along with the hashes their downloaded archives actually had. Add lines like these to your requirements files to prevent tampering. (If you did not enable --require-hashes manually, note that it turns on automatically when any package has a hash.)"
	wrongHashLine = "THESE PACKAGES DO NOT MATCH THE HASHES FROM THE REQUIREMENTS FILE. If you have updated the package versions, please update the hashes. Otherwise, examine the package contents carefully; someone may have tampered with them."
)

// pythonDev returns the Python -dev image the image's label names, as the
// README has a user read it.
func pythonDev(tb testing.TB, e harness.Engine, image string) string {
	tb.Helper()
	out, err := exec.CommandContext(tb.Context(), e.Name(), "image", "inspect", "--format", //nolint:gosec // G204: the engine and the image are the harness's own
		`{{ index .Config.Labels "`+pythonDevLabel+`" }}`, image).Output()
	if err != nil {
		tb.Fatalf("reading the label %s of %s: %v", pythonDevLabel, image, err)
	}
	dev := strings.TrimSpace(string(out))
	if !strings.HasPrefix(dev, "dhi.io/python:") || !strings.Contains(dev, "-dev@sha256:") {
		tb.Fatalf("the label %s is %q, not a DHI Python -dev image by digest", pythonDevLabel, dev)
	}
	return dev
}

// wheelCode is the shell command that builds the wheel of each project
// named in its arguments, from /src, into /out, in the -dev image: offline,
// with the setuptools the image has.
const wheelCode = `set -eu
for p in "$@"; do
  cp -r "/src/$p" "/tmp/$p"
  cd "/tmp/$p"
  python3 -m pip wheel -q --no-deps --no-build-isolation --no-index -w /out .
done`

// buildWheels builds the fixture plugin's wheel and the clashing one into
// a folder of tb's own, in dev, and returns the folder.
func buildWheels(tb testing.TB, e harness.Engine, dev string) string {
	tb.Helper()
	src, err := filepath.Abs(recipeDir)
	if err != nil {
		tb.Fatal(err)
	}
	out := tb.TempDir()
	res, err := e.Run(tb.Context(), tb, &harness.RunSpec{
		Image:      dev,
		Network:    "none",
		Confine:    harness.Confinement{User: "0:0", ReadOnly: true, NoNewPrivileges: true, TmpfsSize: "256m"},
		Mounts:     []harness.Mount{{Source: src, Target: "/src", ReadOnly: true}, {Source: out, Target: "/out"}},
		Entrypoint: []string{"sh", "-c", wheelCode, "wheels"},
		Args:       []string{"fixture", "clash"},
	})
	if err != nil || res.Code != 0 {
		tb.Fatalf("building the fixture wheels in %s: %v, exit %d: %s", dev, err, res.Code, res.Stderr)
	}
	return out
}

// recipeContext is a build folder as the recipe's comment asks for: the
// recipe as it is, each of wheels from the folder built, and plugins.txt
// naming each by its sha256. It returns the recipe's path there.
func recipeContext(tb testing.TB, built string, wheels ...string) string {
	tb.Helper()
	dir := tb.TempDir()
	out, err := os.OpenRoot(dir)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = out.Close() }() // every write is checked
	in, err := os.OpenRoot(built)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = in.Close() }() // read alone
	recipe, err := os.ReadFile(filepath.Join(recipeDir, "Containerfile"))
	if err != nil {
		tb.Fatal(err)
	}
	// Every file is readable by all: the engine's builder may run as
	// another user
	if err = out.WriteFile("Containerfile", recipe, 0o644); err != nil {
		tb.Fatal(err)
	}
	var list strings.Builder
	for _, w := range wheels {
		data, rerr := in.ReadFile(w)
		if rerr != nil {
			tb.Fatal(rerr)
		}
		if err = out.WriteFile(w, data, 0o644); err != nil {
			tb.Fatal(err)
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&list, "./%s --hash=sha256:%s\n", w, hex.EncodeToString(sum[:]))
	}
	if err = out.WriteFile("plugins.txt", []byte(list.String()), 0o644); err != nil {
		tb.Fatal(err)
	}
	return filepath.Join(dir, "Containerfile")
}

// storeLockFile is the file divbast/ci's harness flocks around every
// image build and removal in Podman's store, shared for a build and
// exclusive for a removal, in every process of this user on the host: the
// harness's storeFile, which it does not export. A removal forces out the
// parents it leaves dangling, and with them a build that is reading one,
// as a cached step, so a build here must hold the file as the harness's
// builds do.
func storeLockFile() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, fmt.Sprintf("divbast-harness-podman-store-%d.lock", os.Getuid()))
}

// storeEvery is how often holdStore looks again, as the harness does.
const storeEvery = 50 * time.Millisecond

// holdStore takes, on Podman, a shared hold of storeLockFile, as
// [harness.Engine.Build] does, waiting while a removal holds it, and
// returns what releases it and how long it waited. Docker needs none.
func holdStore(tb testing.TB, e harness.Engine) (release func(), waited time.Duration) {
	tb.Helper()
	if e.Name() != "podman" {
		return func() {}, 0
	}
	start := time.Now()
	f, err := os.OpenFile(storeLockFile(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		tb.Fatal(err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if err == nil {
			// Closing the file releases the lock
			return func() { _ = f.Close() }, time.Since(start)
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			tb.Fatalf("holding %s: %v", storeLockFile(), err)
		}
		if err = harness.Pause(tb.Context(), storeEvery); err != nil {
			_ = f.Close()
			tb.Fatalf("waiting for %s: %v", storeLockFile(), err)
		}
	}
}

// buildShowing builds containerfile with args, as [harness.Engine.Build]
// does, labelled as the harness labels what it makes and under the same
// hold of Podman's store, but printing each step's output, which that
// quiet build leaves out, for a build that must fail to say why. It tags
// nothing, and returns what the engine printed and its error.
func buildShowing(tb testing.TB, e harness.Engine, containerfile string, args map[string]string) (string, error) {
	tb.Helper()
	argv := []string{"build", "--label", e.Label(), "-f", containerfile}
	if e.Name() == "docker" {
		argv = append(argv, "--progress", "plain")
	} else {
		argv = append(argv, "--format", "docker")
	}
	for _, k := range slices.Sorted(maps.Keys(args)) {
		argv = append(argv, "--build-arg", k+"="+args[k])
	}
	argv = append(argv, filepath.Dir(containerfile))
	release, waited := holdStore(tb, e)
	defer release()
	tb.Logf("the build waited %s for Podman's store", waited.Round(time.Millisecond))
	out, err := exec.CommandContext(tb.Context(), e.Name(), argv...).CombinedOutput() //nolint:gosec // G204: the engine is the harness's own, the rest the test's
	return string(out), err
}

// refusedBuild builds the recipe in the folder containerfile names, which
// must fail, and checks a line of what it printed ends with want.
func refusedBuild(r *redactor, e harness.Engine, containerfile string, args map[string]string, what, want string) {
	r.Helper()
	out, err := buildShowing(r, e, containerfile, args)
	checks := harness.NewChecks(r)
	checks.True("the build fails", err != nil, "")
	checks.True(what, slices.ContainsFunc(strings.Split(out, "\n"), func(l string) bool {
		return strings.HasSuffix(strings.TrimSpace(l), want)
	}), harness.Clip(out))
}

// rewriteList replaces the plugins.txt beside containerfile with list.
func rewriteList(tb testing.TB, containerfile, list string) {
	tb.Helper()
	dir, err := os.OpenRoot(filepath.Dir(containerfile))
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = dir.Close() }() // the write is checked
	if err = dir.WriteFile("plugins.txt", []byte(list), 0o644); err != nil {
		tb.Fatal(err)
	}
}

// pluginsCode is Python that prints, as JSON, what /opt/plugins holds.
const pluginsCode = `import json, os, sys
json.dump(sorted(os.listdir("/opt/plugins")), sys.stdout)
`

// TestPluginRecipe builds the README's plugin recipe, as it is, on the
// image under test, in the -dev image its label names. With the fixture
// plugin, the new image holds the plugin and not pluggy, which it needs
// and the image already has; the app starts, and the plugin's hook writes
// its line beside each watch. The build stops, saying why, with a package
// beside it named as one the image has, at another version; with the
// plugin listed with no hash; and with the plugin under a hash that is
// not its own.
func TestPluginRecipe(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	dev := pythonDev(t, e, image)
	built := buildWheels(t, e, dev)
	args := map[string]string{"CHANGEDETECTION_IMAGE": image, "PYTHON_DEV_IMAGE": dev}

	t.Run("installs a plugin", func(t *testing.T) {
		t.Parallel()
		r := redacting(t)
		tag, err := e.Build(r.Context(), r, recipeContext(r, built, fixturePlugin), args)
		if err != nil {
			r.Fatal(err)
		}
		a := startApp(r, e, tag, started{})
		out, err := inPython(r.Context(), a.C, "", pluginsCode)
		if err != nil {
			r.Fatal(err)
		}
		var held []string
		if err = json.Unmarshal([]byte(out), &held); err != nil {
			r.Fatalf("/opt/plugins: %v: %s", err, out)
		}
		harness.Equal(harness.NewChecks(r), "/opt/plugins holds the plugin alone, not pluggy",
			fmt.Sprint([]string{"divbast_fixture_plugin", "divbast_fixture_plugin-1.0.dist-info"}), fmt.Sprint(held))
		harness.Contains(r, "the watch list shows the plugin's line", pluginText, a.page("/", nil))
	})
	t.Run("refuses a package the image has", func(t *testing.T) {
		t.Parallel()
		r := redacting(t)
		refusedBuild(r, e, recipeContext(r, built, fixturePlugin, clashWheel), args, "it says which package, and what to do", clashLine)
	})
	t.Run("refuses a package with no hash", func(t *testing.T) {
		t.Parallel()
		r := redacting(t)
		containerfile := recipeContext(r, built, fixturePlugin)
		rewriteList(r, containerfile, "./"+fixturePlugin+"\n")
		refusedBuild(r, e, containerfile, args, "pip asks for its hash", noHashLine)
	})
	t.Run("refuses a package whose hash differs", func(t *testing.T) {
		t.Parallel()
		r := redacting(t)
		containerfile := recipeContext(r, built, fixturePlugin)
		rewriteList(r, containerfile, "./"+fixturePlugin+" --hash=sha256:"+strings.Repeat("0", 64)+"\n")
		refusedBuild(r, e, containerfile, args, "pip says the hash differs", wrongHashLine)
	})
}
