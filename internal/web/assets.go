package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"
)

// asset is one embedded static file, ready to serve.
type asset struct {
	body        []byte
	gzipped     []byte // nil when compressing did not make it smaller
	contentType string
	version     string // from the content, so it changes exactly when the file does
}

// staticAssets reads, hashes and compresses the embedded files once. They
// cannot change while the process runs. It is lazy because most feather
// commands never serve a page.
var staticAssets = sync.OnceValue(func() map[string]asset {
	assets := map[string]asset{}
	err := fs.WalkDir(staticFS, "static", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := staticFS.ReadFile(name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		contentType := mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = http.DetectContentType(body)
		}
		assets["/"+name] = asset{
			body:        body,
			gzipped:     gzipIfSmaller(body),
			contentType: contentType,
			version:     hex.EncodeToString(sum[:6]),
		}
		return nil
	})
	if err != nil {
		// The files are compiled in, so this is a broken build and not
		// something that can happen to an operator.
		panic("reading embedded static files: " + err.Error())
	}
	return assets
})

func gzipIfSmaller(body []byte) []byte {
	var out bytes.Buffer
	writer, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := writer.Write(body); err != nil {
		return nil
	}
	if err := writer.Close(); err != nil || out.Len() >= len(body) {
		return nil
	}
	return out.Bytes()
}

// assetURL is the address templates use for a static file. The version makes
// it a new URL after an upgrade, which is what lets handleStatic tell browsers
// to keep the file for good.
func assetURL(name string) string {
	if found, ok := staticAssets()[name]; ok {
		return name + "?v=" + found.version
	}
	return name
}

// handleStatic serves the embedded stylesheets, script and logo.
//
// Only these files are compressed, never a rendered page: pages carry a CSRF
// token beside text taken from the query string, and compressing the two
// together lets the response length give the token away (the BREACH attack).
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	found, ok := staticAssets()[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}

	header := w.Header()
	// An unversioned or outdated URL gets an hour, so an upgrade still settles
	// quickly for anything that linked to the bare path.
	header.Set("Cache-Control", "public, max-age=3600")
	if r.URL.Query().Get("v") == found.version {
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	header.Set("Content-Type", found.contentType)
	header.Set("Vary", "Accept-Encoding")

	body, etag := found.body, found.version
	if found.gzipped != nil && acceptsGzip(r) {
		header.Set("Content-Encoding", "gzip")
		body, etag = found.gzipped, found.version+"-gz"
	}
	header.Set("ETag", `"`+etag+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// acceptsGzip reports whether the client listed gzip without refusing it.
func acceptsGzip(r *http.Request) bool {
	for _, entry := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(entry, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		return strings.Trim(strings.TrimPrefix(q, "q="), "0.") != "" || !strings.HasPrefix(q, "q=")
	}
	return false
}
