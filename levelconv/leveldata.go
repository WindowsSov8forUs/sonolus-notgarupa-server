// Package levelconv converts Garupa charts into Sonolus LevelData for the
// Ex-Garupa engine.
package levelconv

import (
	"encoding/json"
	"fmt"
)

// LevelData is the Sonolus level data document.
type LevelData struct {
	BgmOffset float64  `json:"bgmOffset"`
	Entities  []Entity `json:"entities"`
}

// Entity is one level entity. Name is set only when another entity refers to it.
type Entity struct {
	Name      string      `json:"name,omitempty"`
	Archetype string      `json:"archetype"`
	Data      []DataEntry `json:"data"`
}

// DataEntry is either a value or a reference to a named entity.
type DataEntry struct {
	Name  string
	Value float64
	Ref   string
}

func (d DataEntry) MarshalJSON() ([]byte, error) {
	if d.Ref != "" {
		return json.Marshal(struct {
			Name string `json:"name"`
			Ref  string `json:"ref"`
		}{d.Name, d.Ref})
	}
	return json.Marshal(struct {
		Name  string  `json:"name"`
		Value float64 `json:"value"`
	}{d.Name, d.Value})
}

func (d *DataEntry) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name  string   `json:"name"`
		Value *float64 `json:"value"`
		Ref   *string  `json:"ref"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Name = raw.Name
	switch {
	case raw.Ref != nil:
		d.Ref = *raw.Ref
	case raw.Value != nil:
		d.Value = *raw.Value
	default:
		return fmt.Errorf("level data entry %q has neither value nor ref", raw.Name)
	}
	return nil
}

func value(name string, v float64) DataEntry { return DataEntry{Name: name, Value: v} }
func ref(name, target string) DataEntry      { return DataEntry{Name: name, Ref: target} }

func boolValue(name string, v bool) DataEntry {
	if v {
		return value(name, 1)
	}
	return value(name, 0)
}
