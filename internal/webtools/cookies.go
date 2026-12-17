package webtools

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/hive-deck/internal/chrome"
)

// Bringing the person's sign-ins into the office's browser. Chrome 136 and later won't be driven on
// the everyday profile, so the office's browser has its own; this copies the cookies of a browser the
// person uses into it, all of them or only some sites'. yt-dlp already knows how to read every
// browser's cookie store (Chrome's encryption and Keychain entry, Firefox, Safari), so it reads them
// and writes them out as a cookies.txt; they go into the office's browser over DevTools.

// Cookie is one cookie from a cookies.txt.
type Cookie struct {
	Domain   string
	Sub      bool // the domain's subdomains get it too
	Path     string
	Secure   bool
	HTTPOnly bool
	Expires  float64 // Unix seconds; 0 is until the browser closes
	Name     string
	Value    string
}

// ExportCookies reads the cookies of a browser the person uses (chrome, brave, firefox, safari…,
// or "chrome:Profile 1" for a profile of it) with yt-dlp. macOS asks for the Keychain once.
func (t *Tools) ExportCookies(ctx context.Context, from string) ([]Cookie, error) {
	name, _, _ := strings.Cut(from, ":")
	if !slices.Contains(Browsers, name) {
		return nil, fmt.Errorf("no browser called %q: %s", name, strings.Join(Browsers, ", "))
	}
	bin, err := t.look("yt-dlp")
	if err != nil {
		return nil, fmt.Errorf("reading a browser's cookies needs yt-dlp: install it in Settings › Setup")
	}
	dir, err := os.MkdirTemp("", "office-cookies-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "cookies.txt")
	// With no address yt-dlp stops with a usage error, after it has written the cookies out.
	cmd := exec.CommandContext(ctx, bin, "--ignore-config", "--cookies-from-browser", from, "--cookies", out)
	msg, _ := cmd.CombinedOutput()
	f, err := os.Open(out)
	if err != nil {
		why := lastLine(string(msg), errors.New("yt-dlp wrote none out"))
		for _, l := range strings.Split(string(msg), "\n") {
			if e, ok := strings.CutPrefix(l, "ERROR:"); ok {
				why = strings.TrimSpace(e)
			}
		}
		return nil, fmt.Errorf("couldn't read %s's cookies: %s", name, why)
	}
	defer f.Close()
	return ParseCookies(f)
}

// ParseCookies reads a Netscape cookies.txt.
func ParseCookies(r io.Reader) ([]Cookie, error) {
	var out []Cookie
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		httpOnly := false
		if rest, ok := strings.CutPrefix(line, "#HttpOnly_"); ok {
			line, httpOnly = rest, true
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			continue
		}
		exp, _ := strconv.ParseFloat(f[4], 64)
		out = append(out, Cookie{
			Domain: f[0], Sub: strings.EqualFold(f[1], "TRUE"), Path: f[2], Secure: strings.EqualFold(f[3], "TRUE"),
			HTTPOnly: httpOnly, Expires: unixSeconds(exp), Name: f[5], Value: strings.Join(f[6:], "\t"),
		})
	}
	return out, sc.Err()
}

// unixSeconds reads an expiry that may be Chrome's own (microseconds since 1601), milliseconds, or seconds.
func unixSeconds(e float64) float64 {
	switch {
	case e > 1e14:
		return e/1e6 - 11644473600
	case e > 1e11:
		return e / 1e3
	}
	return e
}

// SplitSites turns "instagram.com, x.com" or a list of addresses into bare host names.
func SplitSites(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		if u, err := url.Parse(f); err == nil && u.Host != "" {
			f = u.Host
		}
		f = strings.TrimPrefix(strings.ToLower(strings.TrimPrefix(f, ".")), "www.")
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// forSites says whether a cookie belongs to one of the sites (a site covers its subdomains), or to
// any site when none are named.
func (c Cookie) forSites(sites []string) bool {
	if len(sites) == 0 {
		return true
	}
	d := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
	for _, s := range sites {
		if d == s || strings.HasSuffix(d, "."+s) {
			return true
		}
	}
	return false
}

// cookieParam is a cookie as DevTools' Storage.setCookies takes it.
type cookieParam struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	URL      string  `json:"url,omitempty"`
	Domain   string  `json:"domain,omitempty"`
	Path     string  `json:"path,omitempty"`
	Secure   bool    `json:"secure,omitempty"`
	HTTPOnly bool    `json:"httpOnly,omitempty"`
	Expires  float64 `json:"expires,omitempty"`
}

func (c Cookie) param() cookieParam {
	p := cookieParam{Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly, Expires: c.Expires}
	host := strings.TrimPrefix(c.Domain, ".")
	if c.Sub || strings.HasPrefix(c.Domain, ".") {
		p.Domain = "." + host
	} else {
		// A cookie for one host only (__Host- ones must be) is set by its address.
		scheme := "http"
		if c.Secure {
			scheme = "https"
		}
		p.URL = scheme + "://" + host + c.Path
	}
	if p.Path == "" {
		p.Path = "/"
	}
	return p
}

// ImportCookies copies a browser's cookies (only the sites', when any are named) into the office's
// browser, starting it if it isn't running. It says how many went in.
func (t *Tools) ImportCookies(ctx context.Context, dataDir, from string, sites []string) (int, error) {
	all, err := t.ExportCookies(ctx, from)
	if err != nil {
		return 0, err
	}
	now := float64(time.Now().Unix())
	var params []cookieParam
	for _, c := range all {
		if c.forSites(sites) && (c.Expires == 0 || c.Expires > now) && c.Name != "" {
			params = append(params, c.param())
		}
	}
	if len(params) == 0 {
		if len(sites) > 0 {
			return 0, fmt.Errorf("%s has no cookies for %s: sign in there first", from, strings.Join(sites, ", "))
		}
		return 0, fmt.Errorf("%s has no cookies", from)
	}
	ws, err := chrome.Ensure(ctx, dataDir, chrome.Load(dataDir))
	if err != nil {
		return 0, err
	}
	c, err := chrome.Dial(ctx, ws)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	n := 0
	for start := 0; start < len(params); start += 200 {
		batch := params[start:min(start+200, len(params))]
		if err := c.Call(ctx, "", "Storage.setCookies", map[string]any{"cookies": batch}, nil); err != nil {
			// One bad cookie fails the whole batch; put them in one by one so the rest still go.
			for _, p := range batch {
				if c.Call(ctx, "", "Storage.setCookies", map[string]any{"cookies": []cookieParam{p}}, nil) == nil {
					n++
				}
			}
			continue
		}
		n += len(batch)
	}
	if n == 0 {
		return 0, errors.New("the office's browser took none of the cookies")
	}
	return n, nil
}
