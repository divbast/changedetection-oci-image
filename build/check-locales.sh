#!/bin/bash
# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# check-locales DOCKERFILE
#
# The UTF-8 locales `locale -a` lists, C.utf8 aside, must be exactly the
# ones upstream's Dockerfile, DOCKERFILE, generates: the names of its one
# `for l in ...; do` loop over /etc/locale.gen. Upstream keeps that list
# in step with its UI translations, so a translation it adds fails the
# build here until the image generates its locale too, and a locale the
# image generates that upstream dropped fails it as well.
set -euo pipefail

if (($# != 1)); then
	echo "usage: check-locales DOCKERFILE" >&2
	exit 2
fi
dockerfile=$1

# The Dockerfile with each line that ends in a backslash joined to the next
joined=$(awk '{ if (sub(/\\$/, "")) printf "%s", $0; else print }' "${dockerfile}")
# Each command is read to the end before it is matched: grep -q stops at
# the first match, and under pipefail the command it leaves writing can
# fail the pipeline at random.
loops=$(grep -E 'for l in [^;]*;[[:space:]]*do.*locale\.gen' <<<"${joined}" || true)
count=0
if [[ -n "${loops}" ]]; then
	count=$(wc -l <<<"${loops}")
	count=$((count))
fi
if ((count != 1)); then
	echo "ERROR: ${dockerfile} holds ${count} 'for l in ...; do' loops over /etc/locale.gen, not one: read what it generates now, and change this check" >&2
	exit 1
fi
want=$(sed -E 's/.*for l in ([^;]*);.*/\1/' <<<"${loops}" | tr -s '[:blank:]' '\n' | sed '/^$/d' | sort -u)
bad=$(grep -Ev '^[a-z]{2,3}_[A-Z]{2}$' <<<"${want}" || true)
if [[ -z "${want}" || -n "${bad}" ]]; then
	echo "ERROR: ${dockerfile}'s loop names no locale, or names one that is not language_TERRITORY: ${bad:-none}" >&2
	exit 1
fi

listed=$(locale -a) || {
	echo "ERROR: locale -a failed" >&2
	exit 1
}
have=$(grep -Ei '\.utf-?8$' <<<"${listed}" | sed -E 's/\.[Uu][Tt][Ff]-?8$//' | grep -v '^C$' | sort -u || true)

missing=$(comm -23 <(printf '%s\n' "${want}") <(printf '%s\n' "${have}") | paste -sd ' ' -)
extra=$(comm -13 <(printf '%s\n' "${want}") <(printf '%s\n' "${have}") | sed '/^$/d' | paste -sd ' ' -)
if [[ -n "${missing}" ]]; then
	echo "ERROR: upstream's Dockerfile generates these locales, and the image has none of them: ${missing}" >&2
fi
if [[ -n "${extra}" ]]; then
	echo "ERROR: the image has these UTF-8 locales, which upstream's Dockerfile does not generate: ${extra}" >&2
fi
if [[ -n "${missing}" || -n "${extra}" ]]; then
	exit 1
fi
count=$(wc -l <<<"${want}")
names=$(paste -sd ' ' - <<<"${want}")
echo "$((count)) UTF-8 locales, as upstream's Dockerfile generates: ${names}"
