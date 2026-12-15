package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	URL:         utils.GetIndexerURLFromEnv("INDEXER_STARCK_FILMES_URL", "https://starckfilmesbr5.com/"),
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

	wantedSeason := starckWantedSeason(q)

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

	links = filterStarckSeason(links, wantedSeason)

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

	type download struct {
		group, index, kind string
		magnet             starckMagnet
	}
	var downloads []*download
	panel.Find("section.o-lista").Each(func(_ int, group *goquery.Selection) {
		groupName := strings.TrimSpace(group.Find(".o-grupo-nome").Text())
		groupAudio := starckGroupAudio(groupName)
		group.Find("button.o-link-abrir[data-o-magnet='1']").Each(func(_ int, b *goquery.Selection) {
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
			downloads = append(downloads, &download{group: groupKey, index: index, kind: kind,
				magnet: starckMagnet{audio: groupAudio, size: size, fallbackTitle: fallback}})
		})
	})

	revealCtx, cancel := context.WithTimeout(ctx, starckRevealBudget)
	defer cancel()
	var postponed atomic.Int32
	var wg sync.WaitGroup
	for _, d := range downloads {
		wg.Add(1)
		go func(d *download) {
			defer wg.Done()
			magnetLink, err := revealStarckDownload(revealCtx, i, link, postID, d.group, d.index, d.kind, d.magnet.fallbackTitle)
			if errors.Is(err, errStarckPostponed) {
				postponed.Add(1)
				return
			}
			if err != nil {
				logging.Warn().Err(err).Str("post", postID).Str("group", d.group).Str("index", d.index).
					Msg("Failed to reveal starck download, skipping")
				return
			}
			d.magnet.link = magnetLink
			if s := magnetSize(magnetLink); s != "" {
				d.magnet.size = s
			}
		}(d)
	}
	wg.Wait()
	if n := postponed.Load(); n > 0 {
		logging.Info().Str("post", postID).Int32("postponed", n).Int("total", len(downloads)).
			Msg("Starck downloads left for the next search to respect the site rate limit")
	}

	var magnets []starckMagnet
	for _, d := range downloads {
		if d.magnet.link != "" {
			magnets = append(magnets, d.magnet)
		}
	}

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

const (
	starckUserAgent = "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:144.0) Gecko/20100101 Firefox/144.0"
	starckRevealTTL = 7 * 24 * time.Hour
	// starckRevealBudget is how long a search waits for magnets; the ones already revealed stay
	// cached, so the next search continues from where this one stopped
	starckRevealBudget   = 30 * time.Second
	starckRevealInterval = 2500 * time.Millisecond
	starckDefaultBackoff = time.Minute
)

var (
	errStarckPostponed = errors.New("postponed to respect the site rate limit")
	starckPace         = newStarckPacer(starckRevealInterval)
	linkLiberadoSigRE  = regexp.MustCompile(`PAGE_SIG\s*=\s*"([^"]+)"`)
)

// starckPacer spaces the reveals and stops them for a while when the site answers HTTP 429.
type starckPacer struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	blocked  time.Time
	// paused is closed, and replaced, to release everyone waiting when a pause starts
	paused chan struct{}
}

func newStarckPacer(interval time.Duration) *starckPacer {
	return &starckPacer{interval: interval, paused: make(chan struct{})}
}

// wait blocks until the next slot. It returns errStarckPostponed right away when the slot would
// not fit in the context deadline or the site asked for a pause.
func (p *starckPacer) wait(ctx context.Context) error {
	p.mu.Lock()
	now := time.Now()
	slot := p.next
	if slot.Before(now) {
		slot = now
	}
	deadline, hasDeadline := ctx.Deadline()
	if now.Before(p.blocked) || (hasDeadline && slot.After(deadline)) {
		p.mu.Unlock()
		return errStarckPostponed
	}
	p.next = slot.Add(p.interval)
	paused := p.paused
	p.mu.Unlock()

	timer := time.NewTimer(time.Until(slot))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return errStarckPostponed
	case <-paused:
		return errStarckPostponed
	case <-timer.C:
		return nil
	}
}

func (p *starckPacer) pause(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if until := now.Add(d); until.After(p.blocked) {
		p.blocked = until
	}
	// the waiters are gone, so their slots are free again
	p.next = now
	close(p.paused)
	p.paused = make(chan struct{})
}

// pauseOnRateLimit pauses the reveals if the response is HTTP 429, honoring Retry-After.
func (p *starckPacer) pauseOnRateLimit(resp *http.Response) bool {
	if resp.StatusCode != http.StatusTooManyRequests {
		return false
	}
	d := starckDefaultBackoff
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		d = time.Duration(s) * time.Second
	}
	p.pause(d)
	logging.Warn().Str("host", resp.Request.URL.Host).Dur("pause", d).Msg("Starck rate limit reached, pausing reveals")
	return true
}

var (
	starckQuerySeasonRE = regexp.MustCompile(`(?i)\b(?:temporada\s+|s)0*(\d{1,2})(?:e\d+)?\b`)
	starckSlugSeasonRE  = regexp.MustCompile(`-0*(\d{1,2})a?-temporada`)
)

// starckWantedSeason returns the season asked in the query ("... temporada 3", "... S03"), or "".
func starckWantedSeason(q string) string {
	if m := starckQuerySeasonRE.FindStringSubmatch(q); m != nil {
		return m[1]
	}
	return ""
}

// filterStarckSeason drops the posts of other seasons before spending requests on their magnets.
func filterStarckSeason(links []string, season string) []string {
	if season == "" {
		return links
	}
	var kept []string
	for _, link := range links {
		if m := starckSlugSeasonRE.FindStringSubmatch(link); m == nil || m[1] == season {
			kept = append(kept, link)
		}
	}
	return kept
}

type starckRevealResponse struct {
	Success bool `json:"success"`
	Data    struct {
		URL     string `json:"url"`
		Message string `json:"message"`
	} `json:"data"`
}

// postStarckForm posts the form and repeats the POST when redirected. The site changes domain
// often and answers 301 on the old one; net/http would follow it as a GET without the body,
// which admin-ajax rejects with "400 0".
func postStarckForm(ctx context.Context, target, referer string, form url.Values) (*http.Response, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	const maxRedirects = 3
	for redirects := 0; ; redirects++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("User-Agent", starckUserAgent)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Referer", referer)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")

		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 300 || resp.StatusCode > 399 {
			return resp, nil
		}
		location, err := resp.Location()
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("redirect without location (HTTP %d): %w", resp.StatusCode, err)
		}
		if redirects == maxRedirects {
			return nil, fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		target = location.String()
	}
}

func revealStarckDownload(ctx context.Context, i *Indexer, referer, postID, group, index, kind, label string) (string, error) {
	// the label is part of the key because the indexes shift when the post is edited
	cacheKey := fmt.Sprintf("starck_filmes:magnet:%s:%s:%s:%s:%s", postID, group, index, kind, label)
	if cached, err := i.redis.Get(ctx, cacheKey); err == nil && len(cached) > 0 {
		return string(cached), nil
	}

	if err := starckPace.wait(ctx); err != nil {
		return "", err
	}

	form := url.Values{
		"action":  {"orion_revelar_download"},
		"post_id": {postID},
		"group":   {group},
		"index":   {index},
		"kind":    {kind},
	}
	ajaxURL := strings.TrimSuffix(starck_filmes.URL, "/") + "/wp-admin/admin-ajax.php"
	resp, err := postStarckForm(ctx, ajaxURL, referer, form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if starckPace.pauseOnRateLimit(resp) {
		return "", errStarckPostponed
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var reveal starckRevealResponse
	if err := json.Unmarshal(body, &reveal); err != nil {
		return "", fmt.Errorf("failed to parse reveal response (HTTP %d): %w", resp.StatusCode, err)
	}
	if !reveal.Success || reveal.Data.URL == "" {
		return "", fmt.Errorf("reveal returned no link: %s", reveal.Data.Message)
	}

	magnetLink := reveal.Data.URL
	if !strings.HasPrefix(magnetLink, "magnet:") {
		magnetLink, err = resolveLinkLiberado(ctx, magnetLink, referer)
		if err != nil {
			return "", fmt.Errorf("failed to resolve download page: %w", err)
		}
	}

	if err := i.redis.SetWithExpiration(ctx, cacheKey, []byte(magnetLink), starckRevealTTL); err != nil {
		logging.Error().Err(err).Str("key", cacheKey).Msg("Failed to cache starck magnet")
	}
	return magnetLink, nil
}

// resolveLinkLiberado follows the intermediate download page (linkliberado): the page carries
// a signature that must be sent back to the same URL, which then answers {"magnet": "..."}.
func resolveLinkLiberado(ctx context.Context, pageURL, referer string) (string, error) {
	u, err := url.Parse(pageURL)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("unsupported link scheme %q", u.Scheme)
	}

	page, err := getStarckPage(ctx, pageURL, referer, "text/html")
	if err != nil {
		return "", err
	}
	sig := linkLiberadoSigRE.FindSubmatch(page)
	if sig == nil {
		return "", fmt.Errorf("page signature not found on %s", u.Host)
	}

	query := u.Query()
	query.Set("ll_magnet", "1")
	query.Set("ll_s", string(sig[1]))
	u.RawQuery = query.Encode()
	body, err := getStarckPage(ctx, u.String(), pageURL, "application/json")
	if err != nil {
		return "", err
	}
	var data struct {
		Magnet string `json:"magnet"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return "", fmt.Errorf("failed to parse magnet response: %w", err)
	}
	if !strings.HasPrefix(data.Magnet, "magnet:") {
		return "", fmt.Errorf("%s returned no magnet", u.Host)
	}
	return data.Magnet, nil
}

func getStarckPage(ctx context.Context, target, referer, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", starckUserAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Referer", referer)

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if starckPace.pauseOnRateLimit(resp) {
		return nil, errStarckPostponed
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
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
