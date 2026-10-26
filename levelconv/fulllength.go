package levelconv

// FullLengthMusic reports whether the official song musicID is a full-length
// song (musicDataType "full"); the engine then halves life damage.
func FullLengthMusic(musicID int) bool { return fullLengthMusic[musicID] }

// SetFullLength sets the Initialization entity's fullLength flag.
func (ld *LevelData) SetFullLength(full bool) {
	for i := range ld.Entities {
		e := &ld.Entities[i]
		if e.Archetype != "Initialization" {
			continue
		}
		data := e.Data[:0]
		for _, d := range e.Data {
			if d.Name != "fullLength" {
				data = append(data, d)
			}
		}
		if full {
			data = append(data, boolValue("fullLength", true))
		}
		e.Data = data
	}
}
