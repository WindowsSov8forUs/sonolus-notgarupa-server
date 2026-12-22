package notgarupa

import "testing"

func TestAudioExtension(t *testing.T) {
	for _, c := range []struct {
		data []byte
		want string
	}{
		{[]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), "mp3"},
		{[]byte{0xFF, 0xFB, 0x90, 0x64, 0, 0, 0, 0}, "mp3"},
		{[]byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00"), "ogg"},
		{[]byte("RIFF\x24\x00\x00\x00WAVEfmt "), "wav"},
		{[]byte("\x89PNG\r\n\x1a\n"), ""},
		{[]byte("<html>"), ""},
	} {
		if got := AudioExtension(c.data); got != c.want {
			t.Errorf("%q: %q, want %q", c.data, got, c.want)
		}
	}
}

func TestMediaContentType(t *testing.T) {
	bareMP3 := append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 256)...)
	if got := MediaContentType(bareMP3); got != "audio/mpeg" {
		t.Fatalf("MediaContentType(bareMP3) = %q, want audio/mpeg", got)
	}
	if got := MediaContentType([]byte("OggS\x00\x02")); got != "audio/ogg" {
		t.Errorf("MediaContentType(ogg) = %q, want audio/ogg", got)
	}
	if got, ok := AudioMIMEByExt("mp3"); !ok || got != "audio/mpeg" {
		t.Errorf("AudioMIMEByExt(mp3) = %q, %v; want audio/mpeg, true", got, ok)
	}
	if _, ok := AudioMIMEByExt("png"); ok {
		t.Errorf("AudioMIMEByExt(png) should be false")
	}
}

func TestSources(t *testing.T) {
	if len(Sources) != 4 {
		t.Fatalf("len(Sources) = %d, want 4", len(Sources))
	}
	want := []struct{ key, path string }{
		{"notgarupa", ""},
		{"official", "/official"},
		{"bestdori", "/bestdori"},
		{"test", "/test"},
	}
	for i, w := range want {
		if Sources[i].Key != w.key || Sources[i].Path != w.path {
			t.Errorf("Sources[%d] = {%q, %q}, want {%q, %q}", i, Sources[i].Key, Sources[i].Path, w.key, w.path)
		}
	}
	if got := Sources[3].TitleFor("ja"); got != "テストサーバー" {
		t.Errorf("TitleFor(ja) = %q", got)
	}
	if got := Sources[3].TitleFor("fr"); got != "Test server" {
		t.Errorf("TitleFor(fr) fallback = %q", got)
	}
}
