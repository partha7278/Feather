package web

import (
	"context"
	"net/http"
	"strings"
)

const (
	serverErrorText = "Something went wrong. Check the Feather log for details."
	notFoundText    = "Not found."
)

// wantsHTML reports whether the client is a browser opening a page. Scripts,
// probes and curl send no such header and keep getting one line of text.
func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "path", r.URL.Path, "error", err)
	if !wantsHTML(r) {
		http.Error(w, serverErrorText, http.StatusInternalServerError)
		return
	}
	s.render(w, r, "error", pageData{
		Title:  "Something went wrong",
		Status: http.StatusInternalServerError,
		Data: map[string]any{
			"Heading": "Something went wrong",
			"Message": "Feather could not finish this request. The Feather log on the server says why.",
			"Back":    backLink(r),
		},
	})
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if !wantsHTML(r) {
		http.Error(w, notFoundText, http.StatusNotFound)
		return
	}
	s.render(w, r, "error", pageData{
		Title:  "Page not found",
		Status: http.StatusNotFound,
		Data: map[string]any{
			"Heading": "Page not found",
			"Message": "The address may be wrong, or what it pointed to has been deleted.",
			"Back":    backLink(r),
		},
	})
}

// unmatchedPages gives a browser the panel's own page for an address no route
// matches, in place of the mux's bare "404 page not found".
//
// It asks the mux rather than registering a catch-all route: a catch-all would
// also match a GET on a POST-only path, turning that 405 into a 404.
func (s *Server) unmatchedPages(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handler, pattern := mux.Handler(r); pattern == "" && wantsHTML(r) {
			probe := &statusProbe{header: http.Header{}}
			handler.ServeHTTP(probe, r)
			if probe.status == http.StatusNotFound {
				s.notFound(w, s.withSession(r))
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// withSession attaches the visitor's session when they have a valid one, for a
// page that is public but shows the sidebar to someone signed in.
func (s *Server) withSession(r *http.Request) *http.Request {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return r
	}
	session, user, err := s.app.Store.SessionByToken(r.Context(), cookie.Value)
	if err != nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), sessionContextKey, sessionContext{session: session, user: user}))
}

// statusProbe records the status a handler would answer with and drops the
// rest.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header { return p.header }

func (p *statusProbe) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

func (p *statusProbe) Write(body []byte) (int, error) {
	p.WriteHeader(http.StatusOK)
	return len(body), nil
}
