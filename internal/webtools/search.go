package webtools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// defaultSearchURL is DuckDuckGo's results page without JavaScript: no key, no account, and the
// results are in the HTML (the idea comes from Aetox, which searches the same way).
const defaultSearchURL = "https://html.duckduckgo.com/html/"

// Result is one search result.
type Result struct {
	Title, URL, Snippet string
}

// errLimited is DuckDuckGo turning the tools away for a while.
var errLimited = errors.New("DuckDuckGo is limiting searches from this computer for now: wait a minute and try again, or use your own web search tool if you have one")

// Search asks DuckDuckGo and returns up to max results. region is DuckDuckGo's kl, such as th-th
// or us-en; "" is everywhere.
func (t *Tools) Search(ctx context.Context, query, region string, max int) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("needs a query")
	}
	if max <= 0 {
		max = 8
	}
	max = min(max, 20)
	endpoint := t.SearchURL
	if endpoint == "" {
		endpoint = defaultSearchURL
	}
	form := url.Values{"q": {query}}
	if region != "" {
		form.Set("kl", region)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,th;q=0.8")
	res, err := t.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusAccepted || res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusForbidden {
		return nil, errLimited
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DuckDuckGo answered %s", res.Status)
	}
	doc, err := html.Parse(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	results, limited := parseResults(doc)
	if len(results) == 0 && limited {
		return nil, errLimited
	}
	if len(results) > max {
		results = results[:max]
	}
	return results, nil
}

// parseResults reads the results off DuckDuckGo's page, leaving out its ads. limited is whether the
// page is its "are you a robot" check rather than results.
func parseResults(doc *html.Node) (results []Result, limited bool) {
	seen := map[string]bool{}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			cls := attr(n, "class")
			if strings.Contains(cls, "anomaly") || (n.Data == "form" && strings.Contains(attr(n, "action"), "anomaly")) {
				limited = true
			}
			if hasClass(cls, "result") && !strings.Contains(cls, "result--ad") {
				if r, ok := readResult(n); ok && !seen[r.URL] {
					seen[r.URL] = true
					results = append(results, r)
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return results, limited
}

func readResult(n *html.Node) (Result, bool) {
	var r Result
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			cls := attr(n, "class")
			switch {
			case hasClass(cls, "result__a") && r.URL == "":
				r.URL, r.Title = resultURL(attr(n, "href")), squash(text(n))
				return
			case hasClass(cls, "result__snippet") && r.Snippet == "":
				r.Snippet = squash(text(n))
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return r, r.URL != "" && r.Title != ""
}

// resultURL is where a result's link goes: DuckDuckGo sends it through //duckduckgo.com/l/?uddg=….
func resultURL(href string) string {
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if target := u.Query().Get("uddg"); target != "" && strings.HasSuffix(u.Hostname(), "duckduckgo.com") {
		return target
	}
	if u.Scheme == "" && strings.HasPrefix(href, "//") {
		u.Scheme = "https"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

// formatResults is the search tool's answer.
func formatResults(query string, results []Result) string {
	if len(results) == 0 {
		return "No results for " + query + "."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Results for %q (DuckDuckGo). Read one with fetch.\n", query)
	for i, r := range results {
		fmt.Fprintf(&b, "\n%d. %s\n   %s\n", i+1, r.Title, r.URL)
		if r.Snippet != "" {
			fmt.Fprintf(&b, "   %s\n", r.Snippet)
		}
	}
	return b.String()
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(cls, name string) bool {
	for _, c := range strings.Fields(cls) {
		if c == name {
			return true
		}
	}
	return false
}

// text is all the text under n.
func text(n *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// squash turns every run of whitespace into one space.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }
