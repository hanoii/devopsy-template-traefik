// Package noindex is a Traefik middleware plugin (run by Traefik's Yaegi
// interpreter: standard library only) that keeps a server's wildcard URLs,
// the names under its base domain, out of search engines.
//
// For a request to a name under the domain, /robots.txt is answered here,
// disallowing every path, and every other response gets X-Robots-Tag, for
// a crawler that ignores robots.txt. Any other name passes through
// untouched.
package noindex

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
)

// Robots is the answer to /robots.txt.
const Robots = "User-agent: *\nDisallow: /\n"

// Tag is X-Robots-Tag's value.
const Tag = "noindex, nofollow"

// Config is the middleware configuration.
type Config struct {
	// Domain is the base domain: the names under it are kept out, not
	// the domain itself.
	Domain string `json:"domain,omitempty"`
}

// CreateConfig returns the default configuration.
func CreateConfig() *Config {
	return &Config{}
}

// Noindex is the middleware.
type Noindex struct {
	next   http.Handler
	suffix string
}

// New builds the middleware.
func New(_ context.Context, next http.Handler, config *Config, name string) (http.Handler, error) {
	domain := strings.Trim(strings.ToLower(strings.TrimSpace(config.Domain)), ".")
	if domain == "" {
		return nil, fmt.Errorf("%s: no domain", name)
	}
	return &Noindex{next: next, suffix: "." + domain}, nil
}

// under: host, a request's Host with or without its port, is a name under
// the domain.
func (n *Noindex) under(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return len(host) > len(n.suffix) && strings.HasSuffix(host, n.suffix)
}

func (n *Noindex) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	if !n.under(req.Host) {
		n.next.ServeHTTP(rw, req)
		return
	}
	// Set before the app answers, never by wrapping the ResponseWriter
	// (Yaegi's wrappers lose Flusher): Traefik adds the app's own
	// X-Robots-Tag beside it, and a crawler takes the stricter of both.
	rw.Header().Set("X-Robots-Tag", Tag)
	if req.URL.Path == "/robots.txt" {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.WriteHeader(http.StatusOK)
		_, _ = rw.Write([]byte(Robots))
		return
	}
	n.next.ServeHTTP(rw, req)
}
