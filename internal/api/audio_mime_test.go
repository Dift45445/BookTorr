package api

import "testing"

func TestAudioContentTypeCoversBookTorrFormats(t *testing.T) {
	cases := map[string]string{
		"mp3":  "audio/mpeg",
		"m4b":  "audio/mp4",
		"m4a":  "audio/mp4",
		"ogg":  "audio/ogg",
		"opus": "audio/ogg",
		"flac": "audio/flac",
	}
	for ext, want := range cases {
		if got := audioContentType(ext); got != want {
			t.Errorf("audioContentType(%q) = %q, want %q", ext, got, want)
		}
		if !isAudioBookExt(ext) {
			t.Errorf("isAudioBookExt(%q) = false, want true", ext)
		}
	}
}
