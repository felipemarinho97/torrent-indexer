package handler

import (
	"reflect"
	"testing"

	"github.com/felipemarinho97/torrent-indexer/schema"
)

func TestStarckGroupAudio(t *testing.T) {
	cases := map[string][]schema.Audio{
		"DUAL ÁUDIO": {schema.AudioPortuguese},
		"DUBLADO":    {schema.AudioPortuguese},
		"NACIONAL":   {schema.AudioPortuguese},
		"LEGENDADO":  nil,
	}
	for name, want := range cases {
		if got := starckGroupAudio(name); !reflect.DeepEqual(got, want) {
			t.Errorf("starckGroupAudio(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestMagnetSize(t *testing.T) {
	cases := map[string]string{
		"magnet:?xt=urn:btih:b13481b721debb07be2179802322a1ea90e2f35a&dn=Ep01&xl=1452135010": "1.35 GB",
		"magnet:?xt=urn:btih:b13481b721debb07be2179802322a1ea90e2f35a&dn=Ep01":               "",
	}
	for link, want := range cases {
		if got := magnetSize(link); got != want {
			t.Errorf("magnetSize(%q) = %q, want %q", link, got, want)
		}
	}
}

func TestStarckFallbackTitle(t *testing.T) {
	cases := []struct {
		page, label, quality, info, group, want string
	}{
		{"Ranma1/2 3ª Temporada (2026)", "Episódio 01", "1080P", "", "DUAL ÁUDIO", "Ranma1/2 S03E01 1080P DUAL ÁUDIO"},
		{"Bluey 2ª Temporada (2019)", "849 MB", "720P", "WEB-DL", "DUBLADO", "Bluey S02 720P WEB-DL DUBLADO"},
		{"Snoopy Apresenta: A Escola da Lucy (2022)", "849 MB", "1080P", "WEB-DL", "DUAL ÁUDIO", "Snoopy Apresenta: A Escola da Lucy 2022 1080P WEB-DL DUAL ÁUDIO"},
	}
	for _, c := range cases {
		if got := starckFallbackTitle(c.page, c.label, c.quality, c.info, c.group); got != c.want {
			t.Errorf("starckFallbackTitle(%q, %q) = %q, want %q", c.page, c.label, got, c.want)
		}
	}
}
