package utils

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var releaseNoise = regexp.MustCompile(`(?i)\b(?:s\d{1,2}(?:e\d{1,3})*|e\d{1,3}|\d+a|\d{3,4}p|\d+(?:\.\d+)?[\s.-]*[gm]b|\d+|4k|uhd|fullhd|hd|mkv|mp4|avi|web|dl|webrip|bluray|brrip|hdtv|x26[45]|h|hevc|ddp|dd|aac|ac3|dublado|dual|audio|áudio|legendado|nacional|episodios?|temporada|completa|ao|e|ep)\b`)
var audioSuffix = regexp.MustCompile(`\s*\((?:[a-z]+(?:,\s*)?)+\)\s*$`)
var pageSeason = regexp.MustCompile(`(?i)[\s:–-]*(\d{1,2})\s*[ªºa°]?\s*temporada\b.*$`)
var seasonTag = regexp.MustCompile(`(?i)\bS\d{1,2}`)
var yearTag = regexp.MustCompile(`\b(19|20)\d{2}\b`)
var videoExt = regexp.MustCompile(`(?i)\.?\b(?:mkv|mp4|avi)\b\.?`)
var separatorRun = regexp.MustCompile(`[ ._-]{2,}`)

// LacksName reports whether a release title carries only technical tags
// (episode, resolution, container, audio), as in "S02E07-1080P-..MKV.-DUBLADO-DUAL-AUDIO".
func LacksName(title string) bool {
	letters := 0
	for _, r := range releaseNoise.ReplaceAllString(title, "") {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters < 3
}

// FillMissingName puts the page title in front of a release title that has no
// name of its own, turning "Nª Temporada" into a season tag and adding the year
// for movies, so the release can still be matched by name.
func FillMissingName(title, pageTitle, year string) string {
	if title == "" || pageTitle == "" || !LacksName(title) {
		return title
	}
	name := strings.TrimSpace(audioSuffix.ReplaceAllString(pageTitle, ""))
	season := 0
	if m := pageSeason.FindStringSubmatch(name); m != nil {
		season, _ = strconv.Atoi(m[1])
		name = strings.TrimSpace(pageSeason.ReplaceAllString(name, ""))
	}
	if name == "" {
		return title
	}
	parts := []string{name}
	if season > 0 && !seasonTag.MatchString(title) {
		parts = append(parts, fmt.Sprintf("S%02d", season))
	}
	if season == 0 && year != "" && !yearTag.MatchString(title) && !yearTag.MatchString(name) {
		parts = append(parts, year)
	}
	rest := separatorRun.ReplaceAllString(videoExt.ReplaceAllString(title, " "), " ")
	rest = strings.Trim(rest, " .-_")
	if rest != "" {
		parts = append(parts, rest)
	}
	return strings.Join(parts, " ")
}
