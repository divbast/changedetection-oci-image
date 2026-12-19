// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package playwright

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// arg returns the value of the one ARG name=value line of containerfile.
func arg(containerfile []byte, name string) (string, error) {
	m := regexp.MustCompile(`(?m)^ARG `+regexp.QuoteMeta(name)+`=(.*)$`).FindAllSubmatch(containerfile, -1)
	if len(m) != 1 {
		return "", fmt.Errorf("the Containerfile must hold one ARG %s=<value> line, not %d", name, len(m))
	}
	return strings.TrimSpace(string(m[0][1])), nil
}

// argRef is ${NAME}, an ARG named in a URL.
var argRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Expand returns s with each ${NAME} in it the value of containerfile's one
// ARG NAME=<value> line, as a build stage reads it, so a URL can name the
// commit the Containerfile pins.
func Expand(containerfile []byte, s string) (string, error) {
	var errs []error
	out := argRef.ReplaceAllStringFunc(s, func(ref string) string {
		value, err := arg(containerfile, argRef.FindStringSubmatch(ref)[1])
		errs = append(errs, err)
		return value
	})
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	if strings.Contains(out, "${") {
		return "", fmt.Errorf("%s holds a ${ with no ARG name and } after it", s)
	}
	return out, nil
}

// SetArg returns containerfile with its one ARG name= line set to value.
func SetArg(containerfile []byte, name, value string) ([]byte, error) {
	if _, err := arg(containerfile, name); err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`(?m)^ARG ` + regexp.QuoteMeta(name) + `=.*$`)
	return re.ReplaceAllLiteral(bytes.Clone(containerfile), []byte("ARG "+name+"="+value)), nil
}
