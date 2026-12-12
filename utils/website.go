package utils

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

var commonTLDs = []string{
	".com",
	".net",
	".org",
	".info",
	".biz",
	".co",
	".io",
	".xyz",
	".me",
	".tv",
	".cc",
	".us",
	".online",
	".site",
	".la",
	".se",
	".to",
}

var commonSubdomains = []string{
	"", // no prefix
	"www.",
}

var commonWebsiteSLDs = []string{
	"bludv",
	"torrentdosfilmes",
	"comando",
	"comandotorrents",
	"comandohds",
	"redetorrent",
	"torrenting",
	"baixarfilmesdubladosviatorrent",
	"hidratorrents",
	"wolverdonfilmes",
	"starckfilmes",
	"rapidotorrents",
	"sitedetorrents",
	"vamostorrent",
	"AZTORRENTS",
	"comoeubaixo",
	"baixarapido",
}

var websitePatterns = []string{
	`\[\s*ACESSE\s+%s\s*\]`,
	`\[?\s*%s(\s*\])?`,
}

var regexesOnce sync.Once
var regexes []*regexp.Regexp

func getRegexes() []*regexp.Regexp {
	regexesOnce.Do(func() {
		var websites strings.Builder
		websites.WriteString("(?i)(")
		for _, prefix := range commonSubdomains {
			for _, name := range commonWebsiteSLDs {
				for _, tld := range commonTLDs {
					websites.WriteString(fmt.Sprintf("%s%s%s|", prefix, name, tld))
				}
			}
		}
		// remove the last pipe character
		websites.WriteString(")")

		websitesStr := websites.String()
		websitesStr = strings.Replace(websitesStr, "|)", ")", 1)

		for _, pattern := range websitePatterns {
			regexes = append(regexes, regexp.MustCompile(fmt.Sprintf(pattern, websitesStr)))
		}
	})
	return regexes
}

// RemoveKnownWebsites removes known website patterns from the title.
// It uses a set of common prefixes, names, and TLDs to identify and remove
// website references from the title.
// It also removes any common patterns like "[ ACESSE bludv.com ]" or
// "[ bludv.se ]" or "bludv.xyz".
func RemoveKnownWebsites(title string) string {
	regexes := getRegexes()
	for _, re := range regexes {
		title = re.ReplaceAllString(title, "")
	}
	title = stripFileNamePrefix(title)
	title = strings.Trim(title, " .-_")
	return stripLeadingAudioTags(title)
}

var leadingAudioWord = regexp.MustCompile(`(?i)dublado|legendado|nacional|audio`)

// stripLeadingAudioTags drops "DUBLADO-DUAL-AUDIO-." left in front of the name,
// but keeps names that merely start with a tag word, as "Dual Survival".
func stripLeadingAudioTags(title string) string {
	lead := leadingReleaseTags.FindString(title)
	if lead == "" || !leadingAudioWord.MatchString(lead) {
		return title
	}
	rest := strings.Trim(title[len(lead):], " .-_")
	if rest == "" || LacksName(rest) {
		return title
	}
	return rest
}

var videoExtSeparator = regexp.MustCompile(`(?i)\.(mkv|mp4|avi)\.`)
var episodeOrYear = regexp.MustCompile(`(?i)S\d{1,2}E\d{1,3}|\b(19|20)\d{2}\b`)
var leadingReleaseTags = regexp.MustCompile(`(?i)^(?:(?:\d\.\d|dublado|dual|audio|legendado|nacional)[ ._-]*)+`)

// stripFileNamePrefix drops a file name glued in front of the release name,
// as in "HIDRATORRENTS.ORG.-S01E03-1080P-.MKV.Show S01E03 WEB-DL 1080p".
// The part after the last ".mkv." is kept only when it carries an episode
// or a year, so names where the extension is just a separator stay intact.
func stripFileNamePrefix(title string) string {
	locs := videoExtSeparator.FindAllStringIndex(title, -1)
	if len(locs) == 0 {
		return title
	}
	rest := strings.TrimLeft(title[locs[len(locs)-1][1]:], " .-_")
	if !episodeOrYear.MatchString(rest) {
		return title
	}
	return leadingReleaseTags.ReplaceAllString(rest, "")
}
