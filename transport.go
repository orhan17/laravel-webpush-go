package webpush

import (
	"context"
	"net/http"
	"net/url"
)

// endpointKey carries the endpoint of one push to endpointTransport.
type endpointKey struct{}

// placeholderPath is the path the HTTP client sends a push to, in place of
// the endpoint's own path.
const placeholderPath = "/webpush-endpoint"

// withEndpoint returns the context and the URL to send a push to endpoint
// with. An endpoint is a secret that lets anyone push to the browser, and
// the HTTP client writes the URL it sends to into debug logs, traces and
// errors. So the URL is the push service's origin with a placeholder path,
// and endpointTransport puts the endpoint into a copy of the request on its
// way out.
func withEndpoint(ctx context.Context, endpoint string) (context.Context, string) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ctx, endpoint
	}

	return context.WithValue(ctx, endpointKey{}, endpoint), u.Scheme + "://" + u.Host + placeholderPath
}

// endpointTransport sends a push to its real endpoint. The response points
// back at the placeholder request, since the HTTP client reports its URL in
// errors and hands it to AfterResponse hooks.
type endpointTransport struct {
	next http.RoundTripper
}

func (t endpointTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	endpoint, _ := req.Context().Value(endpointKey{}).(string)
	if endpoint == "" || req.URL.Path != placeholderPath {
		return t.next.RoundTrip(req)
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return t.next.RoundTrip(req)
	}

	out := req.Clone(req.Context())
	out.URL = u
	res, err := t.next.RoundTrip(out)
	if res != nil {
		res.Request = req
	}

	return res, err
}

// noRedirects stops the HTTP client from following a redirect. A push
// service answers with 201 and never redirects, so a redirect could only
// send the push, and its VAPID token, somewhere else.
func noRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// defaultTransport returns a copy of http.DefaultTransport, which a program
// may have replaced with a RoundTripper of its own.
func defaultTransport() http.RoundTripper {
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		return transport.Clone()
	}

	return http.DefaultTransport
}
