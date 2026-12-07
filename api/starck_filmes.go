package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/felipemarinho97/torrent-indexer/logging"
	"github.com/felipemarinho97/torrent-indexer/magnet"
	"github.com/felipemarinho97/torrent-indexer/schema"
	goscrape "github.com/felipemarinho97/torrent-indexer/scrape"
	"github.com/felipemarinho97/torrent-indexer/utils"
)

var starck_filmes = IndexerMeta{
	Label:       "starck_filmes",
	URL:         utils.GetIndexerURLFromEnv("INDEXER_STARCK_FILMES_URL", "https://starckfilmesbr4.com/"),
	SearchURL:   "?s=",
	PagePattern: "page/%s",
}

func (i *Indexer) HandlerStarckFilmesIndexer(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	metadata := starck_filmes

	defer func() {
		i.metrics.IndexerDuration.WithLabelValues(metadata.Label).Observe(time.Since(start).Seconds())
		i.metrics.IndexerRequests.WithLabelValues(metadata.Label).Inc()
	}()

	ctx := r.Context()
	// supported query params: q, page, filter_results
	q := r.URL.Query().Get("q")
	page := r.URL.Query().Get("page")

	// URL encode query param
	q = url.QueryEscape(q)
	url := metadata.URL
	if q != "" {
		url = fmt.Sprintf("%s%s%s", url, metadata.SearchURL, q)
	} else if page != "" {
		url = fmt.Sprintf(fmt.Sprintf("%s%s", url, metadata.PagePattern), page)
	}

	// if search is empty, redirect to page 1
	if q == "" {
		url = fmt.Sprintf(fmt.Sprintf("%s%s", url, metadata.PagePattern), "1")
	}

	logging.InfoWithRequest(r).Str("target_url", url).Msg("Processing indexer request")
	resp, err := i.requester.GetDocument(ctx, url)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		err = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		if err != nil {
			logging.ErrorWithRequest(r).Err(err).Msg("Failed to encode error response")
		}
		i.metrics.IndexerErrors.WithLabelValues(metadata.Label).Inc()
		return
	}
	defer resp.Close()

	doc, err := goquery.NewDocumentFromReader(resp)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		err = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		if err != nil {
			logging.ErrorWithRequest(r).Err(err).Msg("Failed to encode error response")
		}

		i.metrics.IndexerErrors.WithLabelValues(metadata.Label).Inc()
		return
	}

	var links []string
	// current layout
	doc.Find("a.o-card").Each(func(i int, s *goquery.Selection) {
		link, _ := s.Attr("href")
		links = append(links, link)
	})
	// previous layout
	doc.Find(".item").Each(func(i int, s *goquery.Selection) {
		link, _ := s.Find("div.sub-item > a").Attr("href")
		links = append(links, link)
	})

	// if no links were indexed, expire the document in cache
	if len(links) == 0 {
		_ = i.requester.ExpireDocument(ctx, url)
		logging.DebugWithRequest(r).Str("url", url).Msg("No links found, expiring cache")
	}

	// extract each torrent link
	indexedTorrents := utils.ParallelFlatMap(links, func(link string) ([]schema.IndexedTorrent, error) {
		return getTorrentStarckFilmes(ctx, i, link, url)
	})

	// Apply post-processors
	postProcessedTorrents := indexedTorrents
	for _, processor := range i.postProcessors {
		postProcessedTorrents = processor(i, r, postProcessedTorrents)
	}

	w.Header().Set("Content-Type", "application/json")
	err = json.NewEncoder(w).Encode(Response{
		Results:      postProcessedTorrents,
		Count:        len(postProcessedTorrents),
		IndexedCount: len(indexedTorrents),
	})
	if err != nil {
		logging.Error().Err(err).Msg("Failed to encode response")
	}
}

func getTorrentStarckFilmes(ctx context.Context, i *Indexer, link, referer string) ([]schema.IndexedTorrent, error) {
	doc, err := getDocument(ctx, i, link, referer)
	if err != nil {
		return nil, err
	}

	if doc.Find("section.o-dl").Length() > 0 {
		return getTorrentStarckFilmesOrion(ctx, i, doc, link)
	}
	return getTorrentStarckFilmesLegacy(ctx, i, doc, link)
}

// starckMagnet is a magnet link plus the audio implied by the download group it was listed under.
type starckMagnet struct {
	link  string
	audio []schema.Audio
	size  string
	// fallbackTitle is used when the magnet has no display name (common on older posts)
	fallbackTitle string
}

var (
	starckSeasonRE  = regexp.MustCompile(`(?i)\s*(\d{1,2})\s*[ªa]?\s*temporada`)
	starckEpisodeRE = regexp.MustCompile(`(?i)epis[oó]dio\s*(\d{1,4})`)
	starckYearRE    = regexp.MustCompile(`\s*\((\d{4})\)\s*$`)
)

// starckFallbackTitle builds a release-like title from the page data, e.g.
// "Ranma1/2 3ª Temporada (2026)" + "Episódio 01" -> "Ranma1/2 S03E01 1080P WEB-DL DUAL ÁUDIO".
func starckFallbackTitle(pageTitle, label, quality, info, group string) string {
	name := pageTitle
	year := ""
	if m := starckYearRE.FindStringSubmatch(name); m != nil {
		year = m[1]
		name = starckYearRE.ReplaceAllString(name, "")
	}
	parts := []string{}
	if m := starckSeasonRE.FindStringSubmatch(name); m != nil {
		season, _ := strconv.Atoi(m[1])
		name = strings.TrimSpace(starckSeasonRE.ReplaceAllString(name, ""))
		tag := fmt.Sprintf("S%02d", season)
		if e := starckEpisodeRE.FindStringSubmatch(label); e != nil {
			episode, _ := strconv.Atoi(e[1])
			tag += fmt.Sprintf("E%02d", episode)
		}
		parts = append(parts, name, tag)
	} else {
		parts = append(parts, name)
		if year != "" {
			parts = append(parts, year)
		}
	}
	for _, p := range []string{quality, info, group} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " ")
}

// getTorrentStarckFilmesOrion parses the current layout, where every download button
// only carries a post/group/index reference and the magnet is returned by admin-ajax.
func getTorrentStarckFilmesOrion(ctx context.Context, i *Indexer, doc *goquery.Document, link string) ([]schema.IndexedTorrent, error) {
	title := strings.TrimSpace(doc.Find("h1.o-titulo").Text())
	year := findYearFromText("", title)
	date := getPublishedDateFromMeta(doc)

	panel := doc.Find("section.o-dl")
	postID, _ := panel.Attr("data-o-post")

	var magnets []starckMagnet
	panel.Find("section.o-lista").Each(func(_ int, group *goquery.Selection) {
		groupName := strings.TrimSpace(group.Find(".o-grupo-nome").Text())
		groupAudio := starckGroupAudio(groupName)
		group.Find("button.o-link-abrir[data-o-magnet]").Each(func(_ int, b *goquery.Selection) {
			item := b.Closest(".o-link-item")
			label := strings.TrimSpace(item.Find(".o-arquivo-info b").Text())
			size := ""
			if sizes := findSizesFromText(label); len(sizes) > 0 {
				size = sizes[0]
			}
			fallback := starckFallbackTitle(title, label, strings.TrimSpace(item.Find(".o-q").Text()),
				strings.TrimSpace(item.Find(".o-arquivo-info small").Text()), groupName)
			groupKey, _ := b.Attr("data-o-group")
			index, _ := b.Attr("data-o-index")
			kind, _ := b.Attr("data-o-kind")
			magnetLink, err := revealStarckDownload(ctx, i, link, postID, groupKey, index, kind)
			if err != nil {
				logging.Warn().Err(err).Str("post", postID).Str("group", groupKey).Str("index", index).
					Msg("Failed to reveal starck download, skipping")
				return
			}
			if s := magnetSize(magnetLink); s != "" {
				size = s
			}
			magnets = append(magnets, starckMagnet{link: magnetLink, audio: groupAudio, size: size, fallbackTitle: fallback})
		})
	})

	return starckIndexedTorrents(ctx, i, magnets, title, year, link, date), nil
}

// starckGroupAudio maps the download group heading ("DUAL ÁUDIO", "DUBLADO", "NACIONAL",
// "LEGENDADO") to the audio tracks it implies.
func starckGroupAudio(name string) []schema.Audio {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "dual"), strings.Contains(n, "dublado"), strings.Contains(n, "nacional"):
		return []schema.Audio{schema.AudioPortuguese}
	default:
		return nil
	}
}

// magnetSize returns the human readable size from the magnet "xl" parameter, if present.
func magnetSize(magnetLink string) string {
	u, err := url.Parse(magnetLink)
	if err != nil {
		return ""
	}
	xl, err := strconv.ParseInt(u.Query().Get("xl"), 10, 64)
	if err != nil || xl <= 0 {
		return ""
	}
	return utils.FormatBytes(xl)
}

type starckRevealResponse struct {
	Success bool `json:"success"`
	Data    struct {
		URL     string `json:"url"`
		Message string `json:"message"`
	} `json:"data"`
}

func revealStarckDownload(ctx context.Context, i *Indexer, referer, postID, group, index, kind string) (string, error) {
	cacheKey := fmt.Sprintf("starck_filmes:reveal:%s:%s:%s:%s", postID, group, index, kind)
	if cached, err := i.redis.Get(ctx, cacheKey); err == nil && len(cached) > 0 {
		return string(cached), nil
	}

	form := url.Values{
		"action":  {"orion_revelar_download"},
		"post_id": {postID},
		"group":   {group},
		"index":   {index},
		"kind":    {kind},
	}
	ajaxURL := strings.TrimSuffix(starck_filmes.URL, "/") + "/wp-admin/admin-ajax.php"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ajaxURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:144.0) Gecko/20100101 Firefox/144.0")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", referer)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var reveal starckRevealResponse
	if err := json.Unmarshal(body, &reveal); err != nil {
		return "", fmt.Errorf("failed to parse reveal response (HTTP %d): %w", resp.StatusCode, err)
	}
	if !reveal.Success || !strings.HasPrefix(reveal.Data.URL, "magnet:") {
		return "", fmt.Errorf("reveal returned no magnet: %s", reveal.Data.Message)
	}

	if err := i.redis.Set(ctx, cacheKey, []byte(reveal.Data.URL)); err != nil {
		logging.Error().Err(err).Str("key", cacheKey).Msg("Failed to cache starck magnet")
	}
	return reveal.Data.URL, nil
}

// getTorrentStarckFilmesLegacy parses the previous layout, with magnets (or data-u
// encoded magnets) directly in the post buttons.
func getTorrentStarckFilmesLegacy(ctx context.Context, i *Indexer, doc *goquery.Document, link string) ([]schema.IndexedTorrent, error) {
	date := getPublishedDateFromRawString(link)

	post := doc.Find(".post")
	capa := post.Find(".capa")
	title := capa.Find(".post-description > h2").Text()
	post_buttons := post.Find(".post-buttons")
	var magnetLinks []string
	post_buttons.Find("a[href^=\"magnet\"]").Each(func(i int, s *goquery.Selection) {
		magnetLink, _ := s.Attr("href")
		magnetLinks = append(magnetLinks, magnetLink)
	})
	post_buttons.Find("a[data-u]").Each(func(i int, s *goquery.Selection) {
		dataU, _ := s.Attr("data-u")
		magnetLink, err := utils.DecodeStarckDataU(dataU)
		if err != nil {
			logging.Warn().Err(err).Str("data_u", dataU).Msg("Failed to decode data-u attribute, skipping")
			return
		}
		magnetLinks = append(magnetLinks, magnetLink)
	})

	var audio []schema.Audio
	var year string
	var size []string
	capa.Find(".post-description p").Each(func(i int, s *goquery.Selection) {
		// pattern:
		// Nome Original: 28 Weeks Later
		// Lançamento: 2007
		// Duração: 1h 40 min
		// Gênero: Terror, Suspense, Ficção
		// Formato: MKV
		// Tamanho: 2.45 GB
		// Qualidade de Video: 10
		// Qualidade do Audio: 10
		// Idioma: Português | Inglês
		// Legenda: Português, Inglês, Espanhol
		var text strings.Builder
		s.Find("span").Each(func(i int, span *goquery.Selection) {
			text.WriteString(span.Text())
			text.WriteString(" ")
		})
		audio = append(audio, findAudioFromText(text.String())...)
		y := findYearFromText(text.String(), title)
		if y != "" {
			year = y
		}
		size = append(size, findSizesFromText(text.String())...)
	})

	size = utils.StableUniq(size)

	magnets := make([]starckMagnet, len(magnetLinks))
	for it, magnetLink := range magnetLinks {
		magnets[it] = starckMagnet{link: magnetLink, audio: audio}
		// if the number of sizes is equal to the number of magnets, then assign the size to each indexed torrent in order
		if len(size) == len(magnetLinks) {
			magnets[it].size = size[it]
		}
	}

	return starckIndexedTorrents(ctx, i, magnets, title, year, link, date), nil
}

func starckIndexedTorrents(ctx context.Context, i *Indexer, magnets []starckMagnet, title, year, link string, date time.Time) []schema.IndexedTorrent {
	var chanIndexedTorrent = make(chan schema.IndexedTorrent)

	// for each magnet link, create a new indexed torrent
	for _, m := range magnets {
		go func(m starckMagnet) {
			magnet, err := magnet.ParseMagnetUri(m.link)
			if err != nil {
				logging.Error().Err(err).Str("magnet_link", m.link).Msg("Failed to parse magnet URI")
			}
			releaseTitle := strings.TrimSpace(magnet.DisplayName)
			// url decode the title
			releaseTitle, err = url.QueryUnescape(releaseTitle)
			if err != nil {
				logging.Error().Err(err).Str("title", releaseTitle).Msg("Failed to URL decode title")
				releaseTitle = strings.TrimSpace(magnet.DisplayName)
			}
			// some posts have no display name, others one without any separator
			// ("Ranma1-2S02E08WEB-DL1080px264DUAL2.0"), which the *arr parsers can't read
			words := strings.FieldsFunc(releaseTitle, func(r rune) bool { return r == ' ' || r == '.' || r == '_' })
			if m.fallbackTitle != "" && len(words) < 3 {
				releaseTitle = m.fallbackTitle
			}
			infoHash := magnet.InfoHash.String()
			trackers := magnet.Trackers
			for i, tracker := range trackers {
				unescapedTracker, err := url.QueryUnescape(tracker)
				if err != nil {
					logging.Error().Err(err).Str("tracker", tracker).Msg("Failed to URL decode tracker")
				}
				trackers[i] = strings.TrimSpace(unescapedTracker)
			}
			magnetAudio := getAudioFromTitle(releaseTitle, m.audio)

			peer, seed, err := goscrape.GetLeechsAndSeeds(ctx, i.redis, i.metrics, infoHash, trackers)
			if err != nil {
				logging.Error().Err(err).Str("info_hash", infoHash).Msg("Failed to get leechers and seeders")
			}

			if m.size == "" {
				go func() {
					_, _ = i.magnetMetadataAPI.FetchMetadata(ctx, m.link)
				}()
			}

			chanIndexedTorrent <- schema.IndexedTorrent{
				Title:         releaseTitle,
				OriginalTitle: processTitle(title, magnetAudio),
				Details:       link,
				Year:          year,
				Audio:         magnetAudio,
				MagnetLink:    m.link,
				Date:          date,
				InfoHash:      infoHash,
				Trackers:      trackers,
				LeechCount:    peer,
				SeedCount:     seed,
				Size:          m.size,
			}
		}(m)
	}

	indexedTorrents := make([]schema.IndexedTorrent, 0, len(magnets))
	for range magnets {
		indexedTorrents = append(indexedTorrents, <-chanIndexedTorrent)
	}
	return indexedTorrents
}
