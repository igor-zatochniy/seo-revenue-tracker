// Package pages gives every address one key, so that Search Console, GA4,
// SEO Auditor, and the CRM talk about the same page.
package pages

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Address is one page as all sources agree on it.
type Address struct {
	Key     string // example.com/shoes/red?size=40: without scheme, www, and trailing slash
	Host    string // example.com
	Path    string // /shoes/red/?size=40: decoded, as a person reads it
	Section string // /shoes/
	URL     string // the address to open, without tracking parameters
}

var language = regexp.MustCompile(`^[a-z]{2}(-[a-z]{2})?$`)

// These parameters say where a visitor came from, and not what the page shows.
// Google adds srsltid to the results of shops with a Merchant Center account.
var tracking = []string{
	"srsltid", "gclid", "gbraid", "wbraid", "gclsrc", "gad_source", "gad_campaignid", "dclid", "_gl", "_ga",
	"fbclid", "msclkid", "yclid", "ttclid", "twclid", "igshid", "li_fat_id", "epik", "mc_cid", "mc_eid",
}

// Parse reads a full address. The second result is false for anything that is
// not a page on the web.
func Parse(raw string) (Address, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return Address{}, false
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		host += ":" + port
	}
	path := readable(u.EscapedPath(), url.PathUnescape)
	if path == "" {
		path = "/"
	}
	u.RawQuery = withoutTracking(u.RawQuery)
	u.Fragment, u.RawFragment, u.User = "", "", nil

	a := Address{Host: Host(host), URL: u.String()}
	a.Section = section(path)
	a.Key = a.Host + strings.TrimRight(path, "/")
	a.Path = path
	if u.RawQuery != "" {
		query := readable(u.RawQuery, url.QueryUnescape)
		a.Key += "?" + query
		a.Path += "?" + query
	}
	return a, true
}

// Join reads what a source gives instead of a full address: GA4 knows only the
// path, and a CRM may keep either. The origin fills in the rest.
func Join(origin, path string) (Address, bool) {
	path = strings.TrimSpace(path)
	switch {
	case path == "":
		return Address{}, false
	case strings.HasPrefix(path, "http://"), strings.HasPrefix(path, "https://"):
		return Parse(path)
	case strings.HasPrefix(path, "/"):
		return Parse(strings.TrimRight(origin, "/") + path)
	}
	return Address{}, false
}

// Host leaves out www: both names lead to the same site.
func Host(host string) string { return strings.TrimPrefix(strings.ToLower(host), "www.") }

// SameSite says whether the host is the site itself or its subdomain.
func SameSite(host, site string) bool {
	host, site = Host(host), Host(site)
	return host == site || strings.HasSuffix(host, "."+site)
}

// section is the first folder of the path, or the first two if the path starts
// with a language. SEO Auditor groups pages by the same rule.
func section(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	folder := strings.HasSuffix(path, "/")
	switch {
	case parts[0] == "":
		return "/"
	case language.MatchString(strings.ToLower(parts[0])):
		if len(parts) > 2 || len(parts) == 2 && folder {
			return "/" + parts[0] + "/" + parts[1] + "/"
		}
		return "/" + parts[0] + "/"
	case len(parts) > 1 || folder:
		return "/" + parts[0] + "/"
	}
	return "/"
}

// Parent is the section one level up, and "/" at the top.
func Parent(section string) string {
	trimmed := strings.TrimSuffix(section, "/")
	return trimmed[:strings.LastIndexByte(trimmed, '/')+1]
}

func withoutTracking(query string) string {
	if query == "" {
		return ""
	}
	kept := strings.Split(query, "&")
	kept = slices.DeleteFunc(kept, func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		name = strings.ToLower(name)
		return pair == "" || strings.HasPrefix(name, "utm_") || slices.Contains(tracking, name)
	})
	return strings.Join(kept, "&")
}

// readable decodes %D0%B2 into letters. What does not turn into plain text
// stays as it was, because the database keeps only valid UTF-8.
func readable(raw string, decode func(string) (string, error)) string {
	text, err := decode(raw)
	if err != nil || !utf8.ValidString(text) || strings.ContainsFunc(text, unicode.IsControl) {
		return strings.ToValidUTF8(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, raw), "�")
	}
	return text
}
