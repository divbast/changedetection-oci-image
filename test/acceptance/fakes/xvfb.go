// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// procDir is where the kernel lists the container's processes.
const procDir = "/proc"

// watchingName is the name, in the temporary directory, of what watchXvfb
// writes once it watches, and before its first look, so a test knows it
// can start the browser. Both subcommands, `xvfb` and `watching`, run as
// separate processes and find it by this name.
const watchingName = "fakes-xvfb-watching"

// watchingFile is where watchingName is: the temporary directory, which in
// the container is /tmp, the one place its read-only filesystem lets it
// write.
func watchingFile() string {
	return filepath.Join(os.TempDir(), watchingName)
}

// xvfbEvery is how often watchXvfb looks: a fetch keeps its browser for a
// few seconds, so a look every 20 ms cannot miss it.
const xvfbEvery = 20 * time.Millisecond

// seen is what one look at the processes found: whether an Xvfb runs,
// and, of each browser's main process, whether its command line asks for
// no window.
type seen struct {
	xvfb     bool
	browsers []bool
}

// watchXvfb looks at the processes in procDir every xvfbEvery, for up to
// seconds, until an Xvfb and a browser run together, and prints what the
// browser's command line said.
func watchXvfb(seconds string) error {
	n, err := strconv.Atoi(seconds)
	if err != nil || n < 1 {
		return fmt.Errorf("xvfb: %q is not a whole number of seconds", seconds)
	}
	deadline := time.Now().Add(time.Duration(n) * time.Second)
	if err = os.WriteFile(watchingFile(), nil, 0o600); err != nil {
		return fmt.Errorf("xvfb: %w", err)
	}
	for time.Now().Before(deadline) {
		s := look(procDir)
		if s.xvfb && len(s.browsers) > 0 {
			fmt.Printf("xvfb seen: headless %t\n", slices.Contains(s.browsers, true)) //nolint:forbidigo // the line is the subcommand's answer
			return nil
		}
		time.Sleep(xvfbEvery)
	}
	return fmt.Errorf("xvfb: no Xvfb ran beside a browser within %s", seconds+"s")
}

// watching reports, with its error, whether watchXvfb has started to
// watch.
func watching() error {
	if _, err := os.Stat(watchingFile()); err != nil {
		return fmt.Errorf("xvfb: not watching yet: %w", err)
	}
	return nil
}

// look lists the processes under root, as the kernel's /proc lays them
// out: a process whose program is Xvfb, and each browser's main process,
// the chromium whose command line names no --type= of a helper, with
// whether it asks for --headless. A process that ends while it is read is
// left out.
func look(root string) seen {
	var s seen
	proc, err := os.OpenRoot(root)
	if err != nil {
		return s
	}
	defer func() { _ = proc.Close() }() // read alone
	entries, err := os.ReadDir(root)
	if err != nil {
		return s
	}
	for _, e := range entries {
		if _, aerr := strconv.Atoi(e.Name()); aerr != nil {
			continue
		}
		raw, rerr := proc.ReadFile(filepath.Join(e.Name(), "cmdline"))
		if rerr != nil || len(raw) == 0 {
			continue
		}
		args := bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0})
		switch filepath.Base(string(args[0])) {
		case "Xvfb":
			s.xvfb = true
		case "chromium":
			if slices.ContainsFunc(args, func(a []byte) bool { return bytes.HasPrefix(a, []byte("--type=")) }) {
				continue
			}
			s.browsers = append(s.browsers, slices.ContainsFunc(args, func(a []byte) bool {
				return bytes.Equal(a, []byte("--headless")) || bytes.HasPrefix(a, []byte("--headless="))
			}))
		}
	}
	return s
}
