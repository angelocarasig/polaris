package delivery

import (
	"fmt"
	"regexp"
)

// uploadedURL matches the URLs GitHub gives files uploaded with --attach.
var uploadedURL = regexp.MustCompile(`https://(?:github\.com/user-attachments/(?:assets|files)/|(?:private-)?user-images\.githubusercontent\.com/)[^\s()<>"'\]]+`)

// UploadedLinks finds the uploaded attachment URLs in a published PR body,
// in the order they appear, and names each with the matching entry of
// titles: the titles of the attachments, in the order the rendered body
// referenced them. When the counts differ the pairing is unknown, so the
// links get numbered names instead of possibly wrong ones.
func UploadedLinks(body string, titles []string) []ProofLink {
	var urls []string
	seen := map[string]bool{}
	for _, u := range uploadedURL.FindAllString(body, -1) {
		if !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	links := make([]ProofLink, 0, len(urls))
	for i, u := range urls {
		title := fmt.Sprintf("Attachment %d", i+1)
		if len(urls) == len(titles) && inline(titles[i]) != "" {
			title = inline(titles[i])
		}
		links = append(links, ProofLink{Title: title, URL: u})
	}
	return links
}
