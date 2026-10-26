package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// state is what the launcher keeps across restarts ($DATA/state/launcher.json):
// the server versions to run and the releases that failed.
type state struct {
	// Server is the installed server release to run ("" is the image's
	// devserver); Previous is the one to roll back to.
	Server   string `json:"server"`
	Previous string `json:"previous"`
	// Bad lists, per component ("server", "engine", "skin", …), the release
	// tags that failed and are not installed automatically again.
	Bad map[string][]string `json:"bad"`
}

func (c config) stateFile() string { return filepath.Join(c.stateDir(), "launcher.json") }

func loadState(cfg config) (state, error) {
	st := state{Bad: map[string][]string{}}
	data, err := os.ReadFile(cfg.stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	if st.Bad == nil {
		st.Bad = map[string][]string{}
	}
	return st, nil
}

func (st state) save(cfg config) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(cfg.stateFile(), data)
}

func (st state) isBad(component, tag string) bool {
	return slices.Contains(st.Bad[component], tag)
}

func (st *state) markBad(component, tag string) {
	if !st.isBad(component, tag) {
		st.Bad[component] = append(st.Bad[component], tag)
	}
}

// writeAtomic replaces a file through a temporary file in its directory.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// newer reports whether release tag a (vMAJOR.MINOR.PATCH[-pre]) is newer
// than b. A tag that is not a version is older than any version; a
// prerelease is older than its release.
func newer(a, b string) bool {
	va, oka := parseVersion(a)
	vb, okb := parseVersion(b)
	switch {
	case !oka:
		return false
	case !okb:
		return true
	}
	for i := range 3 {
		if va.n[i] != vb.n[i] {
			return va.n[i] > vb.n[i]
		}
	}
	switch {
	case va.pre == vb.pre:
		return false
	case va.pre == "":
		return true
	case vb.pre == "":
		return false
	default:
		return va.pre > vb.pre
	}
}

type version struct {
	n   [3]int
	pre string
}

func parseVersion(tag string) (version, bool) {
	var v version
	rest, ok := strings.CutPrefix(tag, "v")
	if !ok {
		return v, false
	}
	rest, v.pre, _ = strings.Cut(rest, "-")
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.n[i] = n
	}
	return v, true
}
