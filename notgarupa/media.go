package notgarupa

import "net/http"

// AudioExtension is the file extension of an audio file, from what the
// content sniffer finds (MPEG audio frames without an ID3 header are mp3), or
// "" for a file that is not audio.
func AudioExtension(data []byte) string {
	switch http.DetectContentType(data) {
	case "audio/mpeg":
		return "mp3"
	case "application/ogg":
		return "ogg"
	case "audio/wave":
		return "wav"
	case "audio/aiff":
		return "aiff"
	case "audio/basic":
		return "au"
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0 {
		return "mp3"
	}
	return ""
}

var audioMIMETypes = map[string]string{
	"mp3":  "audio/mpeg",
	"ogg":  "audio/ogg",
	"wav":  "audio/wave",
	"aiff": "audio/aiff",
	"au":   "audio/basic",
}

// AudioMIMEByExt returns the MIME Content-Type for an audio file extension
// (without leading dot).
func AudioMIMEByExt(ext string) (string, bool) {
	typ, ok := audioMIMETypes[ext]
	return typ, ok
}

// MediaContentType returns the Content-Type of media bytes, fixing MPEG audio
// frames without an ID3 header (which http.DetectContentType reports as
// application/octet-stream).
func MediaContentType(data []byte) string {
	if typ, ok := audioMIMETypes[AudioExtension(data)]; ok {
		return typ
	}
	return http.DetectContentType(data)
}
