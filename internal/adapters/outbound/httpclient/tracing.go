package httpclient

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type queryKey struct{}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// traced returns a copy of c whose calls get an otelhttp client span and carry
// the W3C trace context. The query string is set aside while otelhttp records
// url.full, so it never reaches a span, and restored on the wire.
func traced(c *http.Client) *http.Client {
	next := c.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	spanned := otelhttp.NewTransport(roundTripper(func(r *http.Request) (*http.Response, error) {
		if q, ok := r.Context().Value(queryKey{}).(string); ok {
			r = r.Clone(r.Context())
			r.URL.RawQuery = q
		}
		return next.RoundTrip(r)
	}))
	out := *c
	out.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.RawQuery != "" {
			r = r.Clone(context.WithValue(r.Context(), queryKey{}, r.URL.RawQuery))
			r.URL.RawQuery = ""
		}
		return spanned.RoundTrip(r)
	})
	return &out
}

// dropQuery removes the query string from the URL a *url.Error quotes.
func dropQuery(err error) {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return
	}
	if u, perr := url.Parse(ue.URL); perr == nil {
		u.RawQuery = ""
		ue.URL = u.String()
	}
}
