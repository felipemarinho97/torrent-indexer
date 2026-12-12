package utils

import "testing"

func TestLacksName(t *testing.T) {
	cases := map[string]bool{
		"S02E07-1080P-..MKV.-DUBLADO-DUAL-AUDIO":                 true,
		"1080P.MKV.-LEGENDADO":                                   true,
		"5A-TEMPORADA-COMPLETA-720P-1.97-GB.MKV":                 true,
		"EPISODIOS-01-E-02-1080P-FULLHD":                         true,
		"Seus.Amigos.e.Vizinhos.S01E01.1080p.WEB-DL.DDP5.1.DUAL": false,
		"Moana 2 (2024) 1080p BluRay DUAL":                       false,
		"Dual Survival S01E01 720p":                              false,
	}
	for in, want := range cases {
		if got := LacksName(in); got != want {
			t.Errorf("LacksName(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestFillMissingName(t *testing.T) {
	cases := []struct{ title, page, year, want string }{
		{
			"S02E07-1080P-..MKV.-DUBLADO-DUAL-AUDIO",
			"Seus Amigos e Vizinhos - 2ª Temporada (brazilian, eng)", "2025",
			"Seus Amigos e Vizinhos S02E07-1080P DUBLADO-DUAL-AUDIO",
		},
		{
			"1080P.MKV.-DUBLADO-DUAL-AUDIO",
			"O Pior Vizinho do Mundo - A Man Called Otto (brazilian, eng)", "2022",
			"O Pior Vizinho do Mundo - A Man Called Otto 2022 1080P DUBLADO-DUAL-AUDIO",
		},
		{
			"5A-TEMPORADA-COMPLETA-720P.MKV",
			"Jurassic World: Acampamento Jurássico - 5ª Temporada", "",
			"Jurassic World: Acampamento Jurássico S05 5A-TEMPORADA-COMPLETA-720P",
		},
		{
			"Seus.Amigos.e.Vizinhos.S01E01.1080p.WEB-DL",
			"Seus Amigos e Vizinhos - 1ª Temporada (brazilian, eng)", "",
			"Seus.Amigos.e.Vizinhos.S01E01.1080p.WEB-DL",
		},
		{"", "Qualquer (brazilian)", "", ""},
	}
	for _, c := range cases {
		if got := FillMissingName(c.title, c.page, c.year); got != c.want {
			t.Errorf("FillMissingName(%q, %q)\n got %q\nwant %q", c.title, c.page, got, c.want)
		}
	}
}

func TestStripLeadingAudioTags(t *testing.T) {
	cases := map[string]string{
		"HIDRATORRENTS.ORG.-DUBLADO-DUAL-AUDIO-.Seus.Amigos.e.Vizinhos.S01E01.1080p.WEB-DL.DUAL-SF": "Seus.Amigos.e.Vizinhos.S01E01.1080p.WEB-DL.DUAL-SF",
		"Dual.Survival.S01E01.720p":                                    "Dual.Survival.S01E01.720p",
		"HIDRATORRENTS.ORG.-S02E07-1080P-..MKV.-DUBLADO-DUAL-AUDIO-..": "S02E07-1080P-..MKV.-DUBLADO-DUAL-AUDIO",
	}
	for in, want := range cases {
		if got := RemoveKnownWebsites(in); got != want {
			t.Errorf("RemoveKnownWebsites(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}
