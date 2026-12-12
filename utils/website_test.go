package utils

import "testing"

func TestRemoveKnownWebsites(t *testing.T) {
	cases := []struct{ in, want string }{
		{
			"HIDRATORRENTS.ORG.-S01E03-1080P-.MKV.Matéria Escura S01E03 WEB-DL 1080p x264 DUAL 5.1",
			"Matéria Escura S01E03 WEB-DL 1080p x264 DUAL 5.1",
		},
		{
			"HIDRATORRENTS.ORG.EPISODIOS-01-E-02-1080P-FULLHD.MKV.Matéria Escura S01E01-02 WEB-DL 1080p",
			"Matéria Escura S01E01-02 WEB-DL 1080p",
		},
		{
			"BAIXARAPIDO.COM-.EPISODIO-08.WEB-DL.1080P.MKV.5.1.-DUBLADO-DUAL-AUDIO-.Dark.Matter.2024.S02E08.1080p.WEB-DL.DUAL.5.1",
			"Dark.Matter.2024.S02E08.1080p.WEB-DL.DUAL.5.1",
		},
		{
			"COMOEUBAIXO.COM.DARK-MATTER-1A-TEMPORADA.BLURAY.1080P.MKV.-DUBLADO-DUAL-AUDIO-",
			"DARK-MATTER-1A-TEMPORADA.BLURAY.1080P.MKV.-DUBLADO-DUAL-AUDIO",
		},
		{
			"Dark.Matter.2024.S01E03.1080p.WEB-DL.DUAL [ACESSE bludv.com]",
			"Dark.Matter.2024.S01E03.1080p.WEB-DL.DUAL",
		},
		{"Moana 2 (2024) 1080p BluRay DUAL", "Moana 2 (2024) 1080p BluRay DUAL"},
		{"Filme.2020.1080p.mkv", "Filme.2020.1080p.mkv"},
	}
	for _, c := range cases {
		if got := RemoveKnownWebsites(c.in); got != c.want {
			t.Errorf("RemoveKnownWebsites(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}
