package web

import (
	"encoding/json"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// mountBase is the only place the console is served from (see CONTRACT §1.1):
// the panel proxy at :80 exposes it as /iot/ and gates everything under /iot/
// behind the panel session cookie.
const testMountBase = "http://board.local/iot/"

var (
	reLinkTag  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	reAttr     = regexp.MustCompile(`(?i)\b([a-z][a-z0-9-]*)\s*=\s*"([^"]*)"`)
	reResource = regexp.MustCompile(`(?i)\b(href|src)\s*=\s*"([^"]+)"`)
)

func parseAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
		out[strings.ToLower(m[1])] = m[2]
	}
	return out
}

// TestIndexManifestLinkUsesCredentials guards against the regression seen on the
// board: behind the panel proxy, /iot/* requires the panel session cookie. Per
// the HTML/Web App Manifest spec Chromium fetches <link rel="manifest"> with
// credentials mode "omit" unless the link carries crossorigin="use-credentials",
// so the request was 302'd to the panel login HTML and Chrome reported
// "Manifest: Line: 1, column: 1, Syntax error".
func TestIndexManifestLinkUsesCredentials(t *testing.T) {
	st := Static()
	raw, err := fs.ReadFile(st, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(raw)

	var manifestTag string
	for _, tag := range reLinkTag.FindAllString(html, -1) {
		if strings.EqualFold(parseAttrs(tag)["rel"], "manifest") {
			manifestTag = tag
			break
		}
	}
	if manifestTag == "" {
		t.Fatalf("index.html has no <link rel=\"manifest\">: %s", html)
	}
	attrs := parseAttrs(manifestTag)
	if attrs["crossorigin"] != "use-credentials" {
		t.Errorf("manifest link must carry crossorigin=\"use-credentials\" (got %q): %s", attrs["crossorigin"], manifestTag)
	}
	for k := range attrs {
		if k == "crossorigin" {
			continue
		}
		if strings.HasPrefix(k, "on") {
			t.Errorf("unexpected event handler attribute %q on manifest link", k)
		}
	}
	href := attrs["href"]
	if href != "./manifest.webmanifest" {
		t.Errorf("manifest href = %q, want ./manifest.webmanifest", href)
	}

	// The relative href must still resolve to /iot/manifest.webmanifest under the mount.
	for _, doc := range []string{testMountBase, testMountBase + "index.html", testMountBase + "devices"} {
		u, _ := url.Parse(doc)
		ref, err := url.Parse(href)
		if err != nil {
			t.Fatalf("parse href %q: %v", href, err)
		}
		if got := u.ResolveReference(ref).Path; got != "/iot/manifest.webmanifest" {
			t.Errorf("manifest href resolves to %q from %q, want /iot/manifest.webmanifest", got, doc)
		}
	}
}

// TestManifestIsValidJSONWithEmbeddedIcons ensures the file the credentialed
// fetch now returns is actually parseable JSON and every referenced icon is
// embedded (relative URLs resolved against /iot/manifest.webmanifest).
func TestManifestIsValidJSONWithEmbeddedIcons(t *testing.T) {
	st := Static()
	raw, err := fs.ReadFile(st, "manifest.webmanifest")
	if err != nil {
		t.Fatalf("read embedded manifest.webmanifest: %v", err)
	}
	var mf struct {
		Name        string `json:"name"`
		ShortName   string `json:"short_name"`
		Description string `json:"description"`
		StartURL    string `json:"start_url"`
		Display     string `json:"display"`
		Icons       []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(raw, &mf); err != nil {
		t.Fatalf("manifest.webmanifest is not valid JSON: %v\n%s", err, raw)
	}
	if mf.Name == "" || mf.ShortName == "" || mf.StartURL == "" {
		t.Errorf("manifest missing required fields: name=%q short_name=%q start_url=%q", mf.Name, mf.ShortName, mf.StartURL)
	}
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "<") {
		t.Fatalf("manifest.webmanifest looks like HTML, not JSON: %q", string(raw[:min(len(raw), 40)]))
	}

	manifestURL, _ := url.Parse(testMountBase + "manifest.webmanifest")
	check := func(kind, ref string) {
		if ref == "" {
			t.Errorf("%s is empty", kind)
			return
		}
		if strings.HasPrefix(ref, "/") || strings.Contains(ref, "://") {
			t.Errorf("%s %q must stay relative so it works under /iot/", kind, ref)
			return
		}
		r, err := url.Parse(ref)
		if err != nil {
			t.Errorf("%s %q unparsable: %v", kind, ref, err)
			return
		}
		abs := manifestURL.ResolveReference(r).Path
		if !strings.HasPrefix(abs, "/iot/") {
			t.Errorf("%s %q resolves outside /iot/: %q", kind, ref, abs)
			return
		}
		name := strings.TrimPrefix(abs, "/iot/")
		if _, err := fs.Stat(st, name); err != nil {
			t.Errorf("%s %q resolves to %q which is not embedded: %v", kind, ref, name, err)
		}
	}
	check("start_url", mf.StartURL)
	if len(mf.Icons) == 0 {
		t.Errorf("manifest has no icons")
	}
	for i, ic := range mf.Icons {
		if ic.Type == "" || ic.Sizes == "" {
			t.Errorf("manifest icon[%d] missing sizes/type: %+v", i, ic)
		}
		check("icon.src", ic.Src)
	}
}

// TestIndexSubresourcesRelativeAndEmbedded asserts every href/src in index.html
// is relative (works under any mount prefix, incl. /iot/) and exists in the
// embedded FS. Same-origin subresources (styles, module scripts, favicon) are
// fetched with credentials by browsers by default, so only the manifest link
// needs the explicit crossorigin opt-in checked above.
func TestIndexSubresourcesRelativeAndEmbedded(t *testing.T) {
	st := Static()
	raw, err := fs.ReadFile(st, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(raw)
	base, _ := url.Parse(testMountBase)
	n := 0
	for _, m := range reResource.FindAllStringSubmatch(html, -1) {
		ref := m[2]
		if strings.HasPrefix(ref, "/") || strings.Contains(ref, "://") || strings.HasPrefix(ref, "data:") {
			t.Errorf("index.html %s=%q is not relative", m[1], ref)
			continue
		}
		n++
		r, err := url.Parse(ref)
		if err != nil {
			t.Errorf("index.html %s=%q unparsable: %v", m[1], ref, err)
			continue
		}
		abs := base.ResolveReference(r).Path
		if !strings.HasPrefix(abs, "/iot/") {
			t.Errorf("index.html %s=%q resolves outside /iot/: %q", m[1], ref, abs)
			continue
		}
		name := strings.TrimPrefix(abs, "/iot/")
		if _, err := fs.Stat(st, name); err != nil {
			t.Errorf("index.html %s=%q -> %q not embedded: %v", m[1], ref, name, err)
		}
	}
	if n < 4 {
		t.Errorf("expected at least 4 subresource references in index.html, found %d", n)
	}
}

// TestConsoleHasNoServiceWorker documents/guards the audit for this fix: the
// console registers no service worker (no navigator.serviceWorker / sw.js), so
// there is no SW script fetch that would need a credentials opt-in behind the
// /iot/ session gate. If an SW is ever added, its registration/script fetch must
// be revisited here.
func TestConsoleHasNoServiceWorker(t *testing.T) {
	st := Static()
	err := fs.WalkDir(st, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		base := strings.ToLower(d.Name())
		if base == "sw.js" || base == "service-worker.js" {
			t.Errorf("found service worker file %q: its script fetch needs a credentials review (crossorigin/use-credentials) behind /iot/", p)
		}
		if !strings.HasSuffix(base, ".js") {
			return nil
		}
		b, rerr := fs.ReadFile(st, p)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(b), "serviceWorker") {
			t.Errorf("%s references serviceWorker: manifest is not the only credentialed static fetch anymore; revisit", p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded static FS: %v", err)
	}
}

// TestBrandIsFirerouterIoT guards the rebrand: the user-visible console brand
// must be the exact string "firerouterIoT" (lowercase f, capital I, capital T,
// no spaces) and no legacy "CC-A80 IoT..." wording may remain in any embedded
// static asset (HTML title, manifest, JS fallbacks, comments, CSS).
func TestBrandIsFirerouterIoT(t *testing.T) {
	st := Static()
	raw, err := fs.ReadFile(st, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(raw)
	if !strings.Contains(html, "<title>firerouterIoT</title>") {
		t.Errorf("index.html <title> must be <title>firerouterIoT</title>")
	}
	mraw, err := fs.ReadFile(st, "manifest.webmanifest")
	if err != nil {
		t.Fatalf("read embedded manifest.webmanifest: %v", err)
	}
	var mf struct {
		Name        string `json:"name"`
		ShortName   string `json:"short_name"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(mraw, &mf); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}
	if mf.Name != "firerouterIoT" || mf.ShortName != "firerouterIoT" {
		t.Errorf("manifest name/short_name = %q/%q, want firerouterIoT/firerouterIoT", mf.Name, mf.ShortName)
	}
	if mf.Description == "" {
		t.Errorf("manifest description is empty")
	}

	legacy := []string{"CC-A80 IoT", "CC-A80 IoT Gateway", "CC-A80 IoT 网关", "IoT Gateway"}
	_ = fs.WalkDir(st, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := fs.ReadFile(st, p)
		if rerr != nil {
			return rerr
		}
		s := string(b)
		for _, l := range legacy {
			if strings.Contains(s, l) {
				t.Errorf("embedded asset %s still contains legacy brand %q", p, l)
			}
		}
		if strings.Contains(s, "CC-A80") {
			t.Errorf("embedded asset %s still mentions CC-A80 (brand must be firerouterIoT)", p)
		}
		return nil
	})
	// Frontend fallbacks / auth heading must carry the exact brand.
	appJS, _ := fs.ReadFile(st, "js/app.js")
	for _, want := range []string{": 'firerouterIoT' }));", "titles[route] || 'firerouterIoT';"} {
		if !strings.Contains(string(appJS), want) {
			t.Errorf("app.js missing brand fallback %q", want)
		}
	}
	authJS, _ := fs.ReadFile(st, "js/views/auth.js")
	if !strings.Contains(string(authJS), "el('h1', { text: 'firerouterIoT' })") {
		t.Errorf("auth.js login heading is not firerouterIoT")
	}
}
