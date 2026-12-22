package notgarupa

// LevelPageSize is the fixed page size of GET /api/levels and the root
// Sonolus level list.
const LevelPageSize = 20

// UploadedFile describes one file belonging to an uploaded level.
type UploadedFile struct {
	File string `json:"file"`
	Hash string `json:"hash"`
}

// UploadedLevel is the public representation of a published uploaded level
// returned by the center server's GET /api/levels and GET /api/levels/{id}.
type UploadedLevel struct {
	ID          string                  `json:"id"`
	Title       string                  `json:"title"`
	Artists     string                  `json:"artists"`
	Author      string                  `json:"author"`
	Description string                  `json:"description"`
	Tags        []string                `json:"tags"`
	Rating      int                     `json:"rating"`
	Difficulty  string                  `json:"difficulty"`
	FullLength  bool                    `json:"fullLength"`
	Habahiro    bool                    `json:"habahiro"`
	Files       map[string]UploadedFile `json:"files"`
}

// UploadedLevelList is the response of GET /api/levels.
type UploadedLevelList struct {
	Total  int             `json:"total"`
	Levels []UploadedLevel `json:"levels"`
}

// SonolusStatus is the response of devserver's GET /internal/status.
type SonolusStatus struct {
	ServerVersion  string            `json:"serverVersion"`
	SonolusVersion string            `json:"sonolusVersion"`
	EngineVersion  string            `json:"engineVersion"`
	Packs          map[string]string `json:"packs"`
}
