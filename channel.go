package webpush

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/httpclient"
	"go.laravel.com/model"
	"go.laravel.com/notification"
)

// Notifiable receives Web Push messages on every browser it subscribed.
type Notifiable interface {
	WebPushRoute() Route
}

// Channel sends Web Push messages to every subscription of a notifiable. Its
// name, "webpush", is stored in queued jobs, so it never changes.
var Channel = notification.NewChannel("webpush", Notifiable.WebPushRoute, send)

// send pushes message to each of the route's subscriptions. A subscription
// the push service reports as gone (404 or 410) is deleted. When other pushes
// fail, send returns a *SendError, and a queued notification retries, which
// pushes again to the subscriptions that succeeded.
func send(ctx context.Context, route Route, message Message) error {
	w := from(ctx)
	if w.vapid == nil {
		return errNoKeys
	}

	subscriptions, err := w.stored(route).query().OrderBy("id").Get(ctx)
	if err != nil {
		return err
	}

	payload, err := message.payload()
	if err != nil {
		return err
	}

	var failed SendError
	for _, subscription := range subscriptions {
		gone, err := w.push(ctx, subscription, payload, message)
		switch {
		case gone:
			// A failed delete must not keep the push from the other
			// browsers. The next push deletes the subscription again.
			if err := model.Delete(ctx, &subscription); err != nil {
				failed.Failures = append(failed.Failures, Failure{Host: host(subscription.Endpoint), Err: fmt.Errorf("deleting the subscription the push service reported as gone: %w", err)})
			}
		case err != nil:
			failed.Failures = append(failed.Failures, Failure{Host: host(subscription.Endpoint), Err: redact(err, subscription.Endpoint)})
		}
	}

	if len(failed.Failures) > 0 {
		return &failed
	}

	return nil
}

// push sends one message to one subscription. It reports whether the
// subscription has expired or was unsubscribed.
func (w *WebPush) push(ctx context.Context, subscription PushSubscription, payload []byte, message Message) (gone bool, err error) {
	authorization, err := w.vapid.authorization(subscription.Endpoint, date.Now(ctx))
	if err != nil {
		return false, permanent(err)
	}

	request := httpclient.Transport(w.transport).
		CheckRedirect(noRedirects).
		Headers(message.headers()).
		Header("Authorization", authorization)

	// A subscription stored without keys can still be woken up, with an
	// empty body, as in Laravel's package.
	if subscription.PublicKey != nil && subscription.AuthToken != nil {
		keys, err := decodeKeys(*subscription.PublicKey, *subscription.AuthToken)
		if err != nil {
			return false, permanent(err)
		}

		body, err := encrypt(payload, keys, w.cfg.Padding)
		if err != nil {
			return false, permanent(err)
		}

		request = request.Header("Content-Encoding", "aes128gcm").Body(body, "application/octet-stream")
	}

	ctx, target := withEndpoint(ctx, subscription.Endpoint)
	res, err := request.Post(ctx, target)
	// An application whose HTTP client ensures success gets the push
	// service's answer as a StatusError. Read it the same way, so a gone
	// subscription is still deleted.
	if status, ok := errors.AsType[*httpclient.StatusError](err); ok && status.Response != nil {
		res, err = status.Response, nil
	}
	if err != nil {
		return false, err
	}

	switch res.Status {
	case http.StatusNotFound, http.StatusGone:
		return true, nil
	}

	return false, res.EnsureSuccessful()
}

// SendError is the error of a send in which some pushes failed. Pushes to
// the other subscriptions were delivered.
type SendError struct {
	Failures []Failure
}

// Failure is a push that failed. Host is the push service's host: the full
// endpoint is a secret that lets anyone push to the browser, so it stays out
// of logs.
type Failure struct {
	Host string
	Err  error
}

func (e *SendError) Error() string {
	messages := make([]string, len(e.Failures))
	for i, failure := range e.Failures {
		messages[i] = fmt.Sprintf("%s: %v", failure.Host, failure.Err)
	}

	return fmt.Sprintf("webpush: %d of the pushes failed: %s", len(e.Failures), strings.Join(messages, "; "))
}

func (e *SendError) Unwrap() []error {
	errs := make([]error, len(e.Failures))
	for i, failure := range e.Failures {
		errs[i] = failure.Err
	}

	return errs
}

// Permanent reports whether retrying can't help because every failure was
// permanent, such as a 403 for a VAPID key the push service rejects. Queued
// notifications then stop retrying.
func (e *SendError) Permanent() bool {
	for _, failure := range e.Failures {
		var p interface{ Permanent() bool }
		if !errors.As(failure.Err, &p) || !p.Permanent() {
			return false
		}
	}

	return true
}

// redacted is an error whose message hides an endpoint, because errors such
// as the HTTP client's name the URL they failed on.
type redacted struct {
	err      error
	endpoint string
}

func redact(err error, endpoint string) error {
	return redacted{err: err, endpoint: endpoint}
}

func (r redacted) Error() string {
	return strings.ReplaceAll(r.err.Error(), r.endpoint, "https://"+host(r.endpoint)+"/…")
}

func (r redacted) Unwrap() error { return r.err }

type permanentError struct{ error }

func (e permanentError) Unwrap() error   { return e.error }
func (e permanentError) Permanent() bool { return true }

func permanent(err error) error {
	return permanentError{err}
}

func host(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "an invalid endpoint"
	}

	return u.Host
}

// KnownPushServices accepts the push services of Chrome, Edge, Firefox,
// Safari and the browsers built on them. Pass it as Config.AllowEndpoint.
func KnownPushServices(endpoint *url.URL) bool {
	host := endpoint.Hostname()
	for _, service := range []string{"fcm.googleapis.com", "push.services.mozilla.com", "push.apple.com", "notify.windows.com"} {
		if host == service || strings.HasSuffix(host, "."+service) {
			return true
		}
	}

	return false
}

// AnyHost accepts the endpoints of any push service, for an application
// whose users run browsers with services that [KnownPushServices] doesn't
// list. Pass it as Config.AllowEndpoint. Subscribe still rejects IP
// addresses and localhost, but a host name of the client's choice may lead
// into the application's own network.
func AnyHost(*url.URL) bool {
	return true
}
