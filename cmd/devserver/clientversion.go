package main

import (
	"strconv"
	"strings"
)

// clientVersion is a semantic version (MAJOR.MINOR.PATCH, an optional
// -prerelease and +build), as GarupaEditor's version is written.
type clientVersion struct {
	core [3]int
	pre  []string // the pre-release identifiers; nil for a release
}

// parseClientVersion reads a semantic version; ok is false for anything
// else.
func parseClientVersion(s string) (clientVersion, bool) {
	var v clientVersion
	s, _, _ = strings.Cut(s, "+") // build metadata does not order
	main, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(main, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || (len(p) > 1 && p[0] == '0') {
			return v, false
		}
		v.core[i] = n
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if id == "" {
				return v, false
			}
		}
	}
	return v, true
}

// compare orders versions as semantic versioning does: by the core, then a
// pre-release before its release, then the pre-release identifiers one by
// one (numeric ones by value and before alphanumeric ones, which compare as
// text; more identifiers after equal ones are later).
func (a clientVersion) compare(b clientVersion) int {
	for i := range 3 {
		if a.core[i] != b.core[i] {
			return sign(a.core[i] - b.core[i])
		}
	}
	switch {
	case a.pre == nil && b.pre == nil:
		return 0
	case a.pre == nil:
		return 1
	case b.pre == nil:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, y := a.pre[i], b.pre[i]
		nx, errx := strconv.Atoi(x)
		ny, erry := strconv.Atoi(y)
		switch {
		case errx == nil && erry == nil:
			if nx != ny {
				return sign(nx - ny)
			}
		case errx == nil:
			return -1
		case erry == nil:
			return 1
		case x != y:
			return strings.Compare(x, y)
		}
	}
	return sign(len(a.pre) - len(b.pre))
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
