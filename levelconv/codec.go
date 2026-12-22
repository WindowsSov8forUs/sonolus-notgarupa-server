package levelconv

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
)

// GzipJSON marshals value as JSON and compresses it with gzip (best compression).
func GzipJSON(value any) ([]byte, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	if _, err := writer.Write(payload); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// HabahiroData reports whether gzipped LevelData belongs to a #HABAHIRO chart.
func HabahiroData(gz []byte) bool {
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return false
	}
	defer r.Close()
	var level LevelData
	if json.NewDecoder(r).Decode(&level) != nil {
		return false
	}
	for _, e := range level.Entities {
		if e.Archetype == "Initialization" {
			for _, d := range e.Data {
				if d.Name == "habahiro" && d.Value != 0 {
					return true
				}
			}
		}
	}
	return false
}
