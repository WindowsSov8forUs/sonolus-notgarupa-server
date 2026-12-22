package levelconv

import "testing"

func TestGzipJSONAndHabahiroData(t *testing.T) {
	normal := LevelData{
		Entities: []Entity{
			{Archetype: "Initialization", Data: []DataEntry{{Name: "habahiro", Value: 0}}},
		},
	}
	gzNormal, err := GzipJSON(normal)
	if err != nil {
		t.Fatal(err)
	}
	if HabahiroData(gzNormal) {
		t.Error("expected non-HABAHIRO level data")
	}

	haba := LevelData{
		Entities: []Entity{
			{Archetype: "Initialization", Data: []DataEntry{{Name: "habahiro", Value: 1}}},
		},
	}
	gzHaba, err := GzipJSON(haba)
	if err != nil {
		t.Fatal(err)
	}
	if !HabahiroData(gzHaba) {
		t.Error("expected HABAHIRO level data")
	}

	if HabahiroData([]byte("not gzip")) {
		t.Error("invalid gzip must return false")
	}
}
