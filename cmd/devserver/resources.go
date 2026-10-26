package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// resourceList is the engine's resources.json: the resource names it
// declares. Every item of a type must provide Ordinary; the #HABAHIRO item
// must provide Habahiro in addition.
type resourceList struct {
	Skin, Effect, Particle resourceNames
}

type resourceNames struct {
	Ordinary []string `json:"ordinary"`
	Habahiro []string `json:"habahiro"`
}

// packedNames reads the sprite, clip and effect names of every skin, effect
// and particle item in the loaded packs, keyed by "<type>/<item name>".
func packedNames(packs []string) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for _, pack := range packs {
		raw, err := os.ReadFile(filepath.Join(pack, "db.json"))
		if err != nil {
			return nil, err
		}
		var db map[string]json.RawMessage
		if err := json.Unmarshal(raw, &db); err != nil {
			return nil, fmt.Errorf("%s: %w", pack, err)
		}
		for _, kind := range []struct{ list, typ, field string }{
			{"skins", "skin", "sprites"}, {"effects", "effect", "clips"}, {"particles", "particle", "effects"},
		} {
			var items []struct {
				Name string `json:"name"`
				Data struct {
					Hash string `json:"hash"`
				} `json:"data"`
			}
			if db[kind.list] != nil {
				if err := json.Unmarshal(db[kind.list], &items); err != nil {
					return nil, fmt.Errorf("%s %s: %w", pack, kind.list, err)
				}
			}
			for _, item := range items {
				data, err := os.ReadFile(filepath.Join(pack, "repository", item.Data.Hash))
				if err != nil {
					return nil, fmt.Errorf("%s %s data: %w", kind.typ, item.Name, err)
				}
				zr, err := gzip.NewReader(bytes.NewReader(data))
				if err != nil {
					return nil, fmt.Errorf("%s %s data: %w", kind.typ, item.Name, err)
				}
				plain, err := io.ReadAll(zr)
				if err != nil {
					return nil, fmt.Errorf("%s %s data: %w", kind.typ, item.Name, err)
				}
				var parsed map[string]json.RawMessage
				var entries []struct {
					Name string `json:"name"`
				}
				if err := json.Unmarshal(plain, &parsed); err != nil {
					return nil, fmt.Errorf("%s %s data: %w", kind.typ, item.Name, err)
				}
				if err := json.Unmarshal(parsed[kind.field], &entries); err != nil {
					return nil, fmt.Errorf("%s %s data %s: %w", kind.typ, item.Name, kind.field, err)
				}
				names := map[string]bool{}
				for _, entry := range entries {
					names[entry.Name] = true
				}
				out[kind.typ+"/"+item.Name] = names
			}
		}
	}
	return out, nil
}

// checkResources reports resource names the engine declares (its
// resources.json) that the items it uses do not provide. The ordinary items
// must provide the ordinary names; the #HABAHIRO items also the HABAHIRO ones.
// An empty listPath skips the check.
func checkResources(listPath string, packs []string, engine engineNames) error {
	if listPath == "" {
		return nil
	}
	raw, err := os.ReadFile(listPath)
	if err != nil {
		return fmt.Errorf("resource list: %w", err)
	}
	var list resourceList
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("resource list %s: %w", listPath, err)
	}
	names, err := packedNames(packs)
	if err != nil {
		return fmt.Errorf("reading pack resources: %w", err)
	}
	type check struct {
		typ, item string
		required  []string
	}
	checks := []check{
		{"skin", engine.Skin, list.Skin.Ordinary},
		{"effect", engine.Effect, list.Effect.Ordinary},
		{"particle", engine.Particle, list.Particle.Ordinary},
	}
	// every HABAHIRO item (one per directional flick setting)
	for key := range names {
		typ, item, _ := strings.Cut(key, "/")
		if !isHabahiroItem(item) {
			continue
		}
		switch typ {
		case "skin":
			checks = append(checks, check{typ, item, append(append([]string(nil), list.Skin.Ordinary...), list.Skin.Habahiro...)})
		case "particle":
			checks = append(checks, check{typ, item, append(append([]string(nil), list.Particle.Ordinary...), list.Particle.Habahiro...)})
		}
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].typ+checks[i].item < checks[j].typ+checks[j].item })
	var problems []string
	for _, check := range checks {
		have, ok := names[check.typ+"/"+check.item]
		if !ok {
			continue // checkReferences reports items that no pack provides
		}
		var missing []string
		for _, name := range check.required {
			if !have[name] {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			shown := missing
			if len(shown) > 10 {
				shown = shown[:10]
			}
			problems = append(problems, fmt.Sprintf("%s %q lacks %d of the %d names the engine declares: %s", check.typ, check.item, len(missing), len(check.required), strings.Join(shown, ", ")))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}
