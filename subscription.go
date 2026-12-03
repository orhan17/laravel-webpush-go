package webpush

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// maxEndpointLength is the length of the endpoint column.
const maxEndpointLength = 1024

// PushSubscription is a browser subscribed to push messages for one owner,
// usually a user. An owner has a subscription for every browser and device.
type PushSubscription struct {
	ID               int64     `json:"id"`
	SubscribableType string    `json:"-"`
	SubscribableID   int64     `json:"-"`
	Endpoint         string    `json:"endpoint"`
	PublicKey        *string   `json:"-"`
	AuthToken        *string   `json:"-"`
	ContentEncoding  *string   `json:"-"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Subscription is the JSON that the browser's PushSubscription.toJSON()
// returns, so a handler can decode the request body into it:
//
//	{"endpoint": "https://...", "expirationTime": null, "keys": {"p256dh": "...", "auth": "..."}}
type Subscription struct {
	Endpoint string           `json:"endpoint"`
	Keys     SubscriptionKeys `json:"keys"`
	// ContentEncoding is the encoding from PushManager.supportedContentEncodings.
	// The package sends aes128gcm, which every current browser supports.
	ContentEncoding string `json:"contentEncoding,omitzero"`
}

// SubscriptionKeys are the browser's public key and authentication secret,
// base64url-encoded.
type SubscriptionKeys struct {
	P256DH string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// Subscribe stores the browser's subscription for owner and returns it. If
// the endpoint is already stored for owner, Subscribe updates its keys; if it
// belongs to someone else, such as the previous user of a shared computer,
// Subscribe moves it to owner.
func Subscribe[U any](ctx context.Context, owner *U, subscription Subscription) (PushSubscription, error) {
	route, err := routeOf(owner)
	if err != nil {
		return PushSubscription{}, err
	}
	w := from(ctx)
	endpoint, err := w.checkEndpoint(subscription.Endpoint)
	if err != nil {
		return PushSubscription{}, err
	}
	if _, err := decodeKeys(subscription.Keys.P256DH, subscription.Keys.Auth); err != nil {
		return PushSubscription{}, err
	}

	encoding := subscription.ContentEncoding
	if encoding == "" {
		encoding = "aes128gcm"
	}

	stored, err := w.subscribe(ctx, w.stored(route), endpoint, subscription.Keys, encoding)
	// The page and its service worker may subscribe at the same time, and
	// the other request stored the endpoint first. Now it is there to
	// update.
	if db.IsUniqueViolation(err) {
		stored, err = w.subscribe(ctx, w.stored(route), endpoint, subscription.Keys, encoding)
	}

	return stored, err
}

// subscribe stores endpoint for route, or updates or moves the row that
// already has it.
func (w *WebPush) subscribe(ctx context.Context, route Route, endpoint string, keys SubscriptionKeys, encoding string) (PushSubscription, error) {
	existing, err := model.Query[PushSubscription]().WhereEq("endpoint", endpoint).First(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return PushSubscription{}, err
	case existing.SubscribableType == route.Type && existing.SubscribableID == route.ID:
		err := model.Update(ctx, &existing, db.Values{
			"public_key":       keys.P256DH,
			"auth_token":       keys.Auth,
			"content_encoding": encoding,
		})

		return existing, err
	default:
		if err := model.Delete(ctx, &existing); err != nil {
			return PushSubscription{}, err
		}
	}

	created := PushSubscription{
		SubscribableType: route.Type,
		SubscribableID:   route.ID,
		Endpoint:         endpoint,
		PublicKey:        &keys.P256DH,
		AuthToken:        &keys.Auth,
		ContentEncoding:  &encoding,
	}
	err = model.Create(ctx, &created)

	return created, err
}

// Unsubscribe deletes owner's subscription for endpoint, for example when the
// browser calls PushSubscription.unsubscribe().
func Unsubscribe[U any](ctx context.Context, owner *U, endpoint string) error {
	route, err := routeOf(owner)
	if err != nil {
		return err
	}
	if u, err := canonical(endpoint); err == nil {
		endpoint = u.String()
	}

	_, err = from(ctx).stored(route).query().WhereEq("endpoint", endpoint).Delete(ctx)

	return err
}

// Subscriptions returns owner's subscriptions, newest first.
func Subscriptions[U any](ctx context.Context, owner *U) ([]PushSubscription, error) {
	route, err := routeOf(owner)
	if err != nil {
		return nil, err
	}

	return from(ctx).stored(route).query().OrderByDesc("id").Get(ctx)
}

// stored returns route with the type that the subscribable_type column holds
// for it.
func (w *WebPush) stored(route Route) Route {
	route.Type = cmp.Or(w.cfg.SubscribableTypes[route.Type], route.Type)

	return route
}

// canonical parses an endpoint and lowercases its host, so the same endpoint
// is stored once however a client spelled it.
func canonical(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""

	return u, nil
}

// checkEndpoint returns the canonical form of an HTTPS endpoint that fits the
// endpoint column and that the application's AllowEndpoint accepts. An
// address or localhost is never a push service, and accepting one would let
// a client make the application send requests into its own network.
func (w *WebPush) checkEndpoint(endpoint string) (string, error) {
	u, err := canonical(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("webpush: the endpoint must be an https URL")
	}

	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", fmt.Errorf("webpush: the endpoint's host %s is not a push service", host)
	}
	if !w.cfg.AllowEndpoint(u) {
		return "", fmt.Errorf("webpush: the endpoint's host %s is not an allowed push service", host)
	}

	if s := u.String(); len(s) > maxEndpointLength {
		return "", fmt.Errorf("webpush: the endpoint is %d characters, but it holds at most %d", len(s), maxEndpointLength)
	}

	return u.String(), nil
}

// Route names the owner whose subscriptions a message goes to. Notifiables
// return one from their WebPushRoute method, built with [To].
type Route struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

// To returns the route of owner, a model with an integer primary key:
//
//	func (u User) WebPushRoute() webpush.Route {
//		return webpush.To(&u)
//	}
//
// To panics if the model's primary key isn't an integer.
func To[U any](owner *U) Route {
	route, err := routeOf(owner)
	if err != nil {
		panic(err)
	}

	return route
}

func routeOf[U any](owner *U) (Route, error) {
	if owner == nil {
		return Route{}, fmt.Errorf("webpush: the %s is nil", reflect.TypeFor[U]())
	}

	field, err := model.KeyField(reflect.TypeFor[U]())
	if err != nil {
		return Route{}, fmt.Errorf("webpush: %w", err)
	}

	key := reflect.ValueOf(owner).Elem().FieldByIndex(field.Index)
	if !key.CanInt() {
		return Route{}, fmt.Errorf("webpush: the %s key is a %s, but subscriptions refer to their owner by an integer key", reflect.TypeFor[U](), key.Type())
	}

	return Route{Type: model.MorphName[U](), ID: key.Int()}, nil
}

func (r Route) query() *model.Builder[PushSubscription] {
	return model.Query[PushSubscription]().
		WhereEq("subscribable_type", r.Type).
		WhereEq("subscribable_id", r.ID)
}
