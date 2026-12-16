package noindex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// serve runs one request for host and path through the middleware, and
// whether it reached the app, which answers with its own X-Robots-Tag.
func serve(t *testing.T, h http.Handler, host, path string) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	reached := false
	h.(*Noindex).next = http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		reached = true
		rw.Header().Add("X-Robots-Tag", "noarchive")
		_, _ = rw.Write([]byte("app"))
	})
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}

func TestNoindex(t *testing.T) {
	h, err := New(context.Background(), nil, &Config{Domain: "VM1.example.com."}, "test")
	if err != nil {
		t.Fatal(err)
	}

	// A wildcard URL's robots.txt is answered here, whatever its case or
	// port, and never reaches the app.
	for _, host := range []string{"shop-prod.vm1.example.com", "Shop-Prod.VM1.example.com:18443", "a.b.vm1.example.com."} {
		rec, reached := serve(t, h, host, "/robots.txt")
		if reached || rec.Code != 200 || rec.Body.String() != Robots || rec.Header().Get("X-Robots-Tag") != Tag {
			t.Errorf("%s robots.txt: reached %v, %d %q %v", host, reached, rec.Code, rec.Body.String(), rec.Header())
		}
	}

	// Any other path reaches the app, with the tag beside the app's own.
	rec, reached := serve(t, h, "shop-prod.vm1.example.com", "/robots.txt/x")
	if !reached || rec.Body.String() != "app" {
		t.Errorf("other path: reached %v, %q", reached, rec.Body.String())
	}
	if tags := rec.Header().Values("X-Robots-Tag"); len(tags) != 2 || tags[0] != Tag || tags[1] != "noarchive" {
		t.Errorf("other path's tags: %q", tags)
	}

	// The domain itself and other names pass through untouched.
	for _, host := range []string{"vm1.example.com", "shop.example.com", "xvm1.example.com", "shop-prod.vm1.example.com.evil.example"} {
		rec, reached := serve(t, h, host, "/robots.txt")
		if !reached || rec.Body.String() != "app" {
			t.Errorf("%s: reached %v, %q", host, reached, rec.Body.String())
		}
		if tags := rec.Header().Values("X-Robots-Tag"); len(tags) != 1 || tags[0] != "noarchive" {
			t.Errorf("%s's tags: %q", host, tags)
		}
	}

	if _, err := New(context.Background(), nil, &Config{Domain: " . "}, "test"); err == nil {
		t.Error("no domain: taken")
	}
}
