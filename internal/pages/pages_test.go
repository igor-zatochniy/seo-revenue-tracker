package pages

import "testing"

func TestSourcesAgreeOnOnePage(t *testing.T) {
	const want = "example.com/взуття/червоні"
	for _, raw := range []string{
		"https://example.com/взуття/червоні/",
		"https://www.example.com/%D0%B2%D0%B7%D1%83%D1%82%D1%82%D1%8F/%D1%87%D0%B5%D1%80%D0%B2%D0%BE%D0%BD%D1%96",
		"http://EXAMPLE.com:80/%d0%b2%d0%b7%d1%83%d1%82%d1%82%d1%8f/%d1%87%d0%b5%d1%80%d0%b2%d0%be%d0%bd%d1%96/#reviews",
		"https://example.com/взуття/червоні/?srsltid=AfmBOo&utm_source=google&GCLID=1",
	} {
		a, ok := Parse(raw)
		if !ok || a.Key != want {
			t.Errorf("%s: %q, want %q", raw, a.Key, want)
		}
		if a.Section != "/взуття/" {
			t.Errorf("%s: section %q", raw, a.Section)
		}
	}
	a, ok := Join("https://www.example.com", "/взуття/червоні")
	if !ok || a.Key != want {
		t.Errorf("GA4 path: %q, want %q", a.Key, want)
	}
}

func TestDifferentPagesStayApart(t *testing.T) {
	keys := map[string]string{}
	for _, raw := range []string{
		"https://example.com/", "https://example.com/a", "https://example.com/A", "https://example.com/a?page=2",
		"https://example.com/a?page=3", "https://blog.example.com/a", "https://example.com:8080/a",
	} {
		a, ok := Parse(raw)
		if !ok {
			t.Fatalf("%s is not a page", raw)
		}
		if other, taken := keys[a.Key]; taken {
			t.Errorf("%s and %s share the key %q", raw, other, a.Key)
		}
		keys[a.Key] = raw
	}
}

func TestQuery(t *testing.T) {
	a, _ := Parse("https://example.com/list/?filter%5Bcolor%5D=red&utm_medium=cpc&page=2&srsltid=x")
	if a.Key != "example.com/list?filter[color]=red&page=2" {
		t.Errorf("key %q", a.Key)
	}
	if a.Path != "/list/?filter[color]=red&page=2" {
		t.Errorf("path %q", a.Path)
	}
	if a.URL != "https://example.com/list/?filter%5Bcolor%5D=red&page=2" {
		t.Errorf("address %q", a.URL)
	}
}

func TestNotAPage(t *testing.T) {
	for _, raw := range []string{"", "(not set)", "android-app://com.example/", "mailto:a@example.com", "/only/path", "https://", "https://exa mple.com/"} {
		if a, ok := Parse(raw); ok {
			t.Errorf("%q became %q", raw, a.Key)
		}
	}
	for _, path := range []string{"", "(not set)", "  "} {
		if a, ok := Join("https://example.com", path); ok {
			t.Errorf("%q became %q", path, a.Key)
		}
	}
}

// An address in an old encoding or with a zero byte would stop the whole load.
func TestDatabaseAcceptsEveryKey(t *testing.T) {
	for _, raw := range []string{"https://example.com/%E2%E7%F3%F2/", "https://example.com/a%00b", "https://example.com/a?q=%FF%0A", "https://example.com/100%"} {
		a, ok := Parse(raw)
		if !ok {
			continue
		}
		for _, r := range a.Key {
			if r == '�' || r < ' ' {
				t.Errorf("%s: key %q", raw, a.Key)
			}
		}
	}
}

func TestSection(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.com/":                     "/",
		"https://example.com/about":                "/",
		"https://example.com/shoes/":               "/shoes/",
		"https://example.com/shoes/red":            "/shoes/",
		"https://example.com/shoes/red/42/":        "/shoes/",
		"https://example.com/uk/":                  "/uk/",
		"https://example.com/uk/shoes":             "/uk/",
		"https://example.com/uk/shoes/":            "/uk/shoes/",
		"https://example.com/pt-br/shoes/red":      "/pt-br/shoes/",
		"https://example.com/shoes/?utm_source=ad": "/shoes/",
	} {
		if a, _ := Parse(raw); a.Section != want {
			t.Errorf("%s: section %q, want %q", raw, a.Section, want)
		}
	}
	for section, want := range map[string]string{"/uk/shoes/": "/uk/", "/shoes/": "/", "/": ""} {
		if got := Parent(section); got != want {
			t.Errorf("parent of %q: %q, want %q", section, got, want)
		}
	}
}

func TestSameSite(t *testing.T) {
	for host, want := range map[string]bool{"example.com": true, "www.example.com": true, "shop.example.com": true, "myexample.com": false, "example.com.ua": false} {
		if SameSite(host, "www.example.com") != want {
			t.Errorf("%s: want %v", host, want)
		}
	}
}
