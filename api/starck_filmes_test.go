package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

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

func TestPostStarckFormKeepsBodyOnRedirect(t *testing.T) {
	current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.FormValue("action") != "orion_revelar_download" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("0"))
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer current.Close()
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, current.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer old.Close()

	resp, err := postStarckForm(context.Background(), old.URL+"/wp-admin/admin-ajax.php", old.URL,
		url.Values{"action": {"orion_revelar_download"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("got HTTP %d %q, want 200 \"ok\"", resp.StatusCode, body)
	}
}

func TestPostStarckFormStopsOnRedirectLoop(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL, http.StatusFound)
	}))
	defer srv.Close()

	resp, err := postStarckForm(context.Background(), srv.URL, srv.URL, url.Values{})
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected an error on a redirect loop")
	}
}

func TestResolveLinkLiberado(t *testing.T) {
	const want = "magnet:?xt=urn:btih:b13481b721debb07be2179802322a1ea90e2f35a&dn=Test"
	page := `<script>var PAGE_SIG = "123.abc";</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("t") != "v1.token_-x":
			w.WriteHeader(http.StatusNotFound)
		case q.Get("ll_magnet") == "":
			_, _ = w.Write([]byte(page))
		case q.Get("ll_s") == "123.abc":
			_, _ = w.Write([]byte(`{"magnet":"` + want + `"}`))
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()

	got, err := resolveLinkLiberado(context.Background(), srv.URL+"/liberar.php?t=v1.token_-x", srv.URL)
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}

	page = "<html></html>"
	if _, err := resolveLinkLiberado(context.Background(), srv.URL+"/liberar.php?t=v1.token_-x", srv.URL); err == nil {
		t.Fatal("expected an error when the page has no signature")
	}
	if _, err := resolveLinkLiberado(context.Background(), "javascript:alert(1)", srv.URL); err == nil {
		t.Fatal("expected an error on a non http link")
	}
}

func TestStarckPacer(t *testing.T) {
	p := newStarckPacer(30 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for n := 0; n < 2; n++ {
		if err := p.wait(ctx); err != nil {
			t.Fatalf("slot %d: %v", n, err)
		}
	}
	if err := p.wait(ctx); !errors.Is(err, errStarckPostponed) {
		t.Fatalf("slot after the deadline: got %v", err)
	}

	p = newStarckPacer(time.Hour)
	if err := p.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() { waiting <- p.wait(context.Background()) }()
	time.Sleep(20 * time.Millisecond)
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"5"}},
		Request: httptest.NewRequest(http.MethodGet, "https://example.com/", nil)}
	if !p.pauseOnRateLimit(resp) {
		t.Fatal("429 not detected")
	}
	select {
	case err := <-waiting:
		if !errors.Is(err, errStarckPostponed) {
			t.Fatalf("waiting when the pause started: got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the pause did not release who was waiting")
	}
	if err := p.wait(context.Background()); !errors.Is(err, errStarckPostponed) {
		t.Fatalf("during the pause: got %v", err)
	}
}

func TestFilterStarckSeason(t *testing.T) {
	links := []string{
		"https://x/the-walking-dead-3a-temporada/",
		"https://x/the-walking-dead-10a-temporada/",
		"https://x/the-walking-dead-o-filme/",
	}
	for q, want := range map[string][]string{
		"walking dead temporada 3":  {links[0], links[2]},
		"walking dead temporada 10": {links[1], links[2]},
		"walking dead s03":          {links[0], links[2]},
		"walking dead":              links,
		"shingeki no kyojin 82":     links,
	} {
		if got := filterStarckSeason(links, starckWantedSeason(q)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, want %v", q, got, want)
		}
	}
}
