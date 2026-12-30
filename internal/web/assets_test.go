package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/klauspost/compress/gzip"
)

func getAsset(t *testing.T, handler http.Handler, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// Every stylesheet and script a page links to must be addressed by its
// content, or an upgrade would leave browsers on the old one for a year.
func TestPagesLinkToVersionedAssets(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	handler := server.Handler()

	page := getAsset(t, handler, "/login", nil).Body.String()
	links := regexp.MustCompile(`(?:href|src)="(/static/[^"]+)"`).FindAllStringSubmatch(page, -1)
	if len(links) == 0 {
		t.Fatal("the page links to no static files")
	}
	for _, link := range links {
		if !regexp.MustCompile(`\?v=[0-9a-f]{12}$`).MatchString(link[1]) {
			t.Errorf("%s carries no version", link[1])
			continue
		}
		response := getAsset(t, handler, link[1], nil)
		if response.Code != http.StatusOK {
			t.Errorf("%s: status %d", link[1], response.Code)
		}
		if cc := response.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("%s: Cache-Control %q", link[1], cc)
		}
	}
}

func TestAnOutdatedAssetVersionIsNotCachedForGood(t *testing.T) {
	response := getAsset(t, testServer(t).Handler(), "/static/app.css?v=000000000000", nil)
	if cc := response.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("Cache-Control %q", cc)
	}
}

func TestAssetsAreCompressedOnlyForClientsThatAskForIt(t *testing.T) {
	handler := testServer(t).Handler()
	plain := getAsset(t, handler, "/static/app.css", nil)
	if got := plain.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("an unasked-for Content-Encoding %q", got)
	}

	packed := getAsset(t, handler, "/static/app.css", map[string]string{"Accept-Encoding": "br, gzip"})
	if got := packed.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding %q, want gzip", got)
	}
	if packed.Header().Get("Vary") != "Accept-Encoding" || plain.Header().Get("Vary") != "Accept-Encoding" {
		t.Error("a shared cache could hand the compressed copy to a client that cannot read it")
	}
	if packed.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Error("the two encodings share an ETag")
	}
	reader, err := gzip.NewReader(packed.Body)
	if err != nil {
		t.Fatal(err)
	}
	unpacked, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(unpacked, plain.Body.Bytes()) {
		t.Error("the compressed file does not unpack to the plain one")
	}
}

func TestAssetsAnswerARevalidationWithNotModified(t *testing.T) {
	handler := testServer(t).Handler()
	etag := getAsset(t, handler, "/static/app.js", nil).Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	response := getAsset(t, handler, "/static/app.js", map[string]string{"If-None-Match": etag})
	if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
		t.Errorf("status %d with %d bytes, want an empty 304", response.Code, response.Body.Len())
	}
}

func TestStaticFilesAreNotListed(t *testing.T) {
	for _, target := range []string{"/static/", "/static/pages/"} {
		if code := getAsset(t, testServer(t).Handler(), target, nil).Code; code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, code)
		}
	}
}

// Compressing a page that holds a CSRF token beside reflected input is the
// BREACH attack's precondition.
func TestPagesAreNeverCompressed(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	response := getAsset(t, server.Handler(), "/login", map[string]string{"Accept-Encoding": "gzip"})
	if got := response.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("a page was served with Content-Encoding %q", got)
	}
}

func TestAcceptsGzip(t *testing.T) {
	cases := map[string]bool{
		"": false, "gzip": true, "GZIP": true, "br, gzip;q=0.5": true, "gzip; q=1.0": true,
		"gzip;q=0": false, "gzip; q=0.000": false, "br": false, "xgzip": false,
	}
	for header, want := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("Accept-Encoding", header)
		if got := acceptsGzip(request); got != want {
			t.Errorf("%q: got %v, want %v", header, got, want)
		}
	}
}

const browserAccept = "text/html,application/xhtml+xml,*/*;q=0.8"

func TestABrowserGetsAPageForAnUnknownAddress(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	handler := server.Handler()
	session := "feather_session=" + signIn(t, server)

	for _, target := range []string{"/no-such-page", "/configs/no-such-id"} {
		response := getAsset(t, handler, target, map[string]string{"Accept": browserAccept, "Cookie": session})
		body := response.Body.String()
		if response.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, response.Code)
		}
		if !strings.Contains(body, "Page not found") || !strings.Contains(body, `class="sidebar"`) {
			t.Errorf("%s: not the panel's own error page", target)
		}
		if cc := response.Header().Get("Cache-Control"); cc != "no-store, private" {
			t.Errorf("%s: Cache-Control %q", target, cc)
		}
	}

	// Signed out, it must not show the panel's navigation.
	signedOut := getAsset(t, handler, "/no-such-page", map[string]string{"Accept": browserAccept})
	if signedOut.Code != http.StatusNotFound || strings.Contains(signedOut.Body.String(), `class="sidebar"`) {
		t.Errorf("signed out: status %d, or the sidebar was shown", signedOut.Code)
	}
}

func TestErrorsStayPlainTextForEverythingElse(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	response := getAsset(t, server.Handler(), "/no-such-page", map[string]string{"Accept": "*/*"})
	if got := response.Header().Get("Content-Type"); response.Code != http.StatusNotFound || !strings.HasPrefix(got, "text/plain") {
		t.Errorf("status %d, Content-Type %q", response.Code, got)
	}
}

// A page for unknown addresses must not swallow the mux's 405.
func TestAGetOnAPostOnlyRouteIsStillMethodNotAllowed(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	response := getAsset(t, server.Handler(), "/logout", map[string]string{"Accept": browserAccept})
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") == "" {
		t.Errorf("status %d, Allow %q", response.Code, response.Header().Get("Allow"))
	}
}
