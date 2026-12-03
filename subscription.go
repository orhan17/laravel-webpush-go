package webpush

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"reflect"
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
	if err := from(ctx).checkEndpoint(subscription.Endpoint); err != nil {
		return PushSubscription{}, err
	}
	if _, err := decodeKeys(subscription.Keys.P256DH, subscription.Keys.Auth); err != nil {
		return PushSubscription{}, err
	}

	encoding := subscription.ContentEncoding
	if encoding == "" {
		encoding = "aes128gcm"
	}

	existing, err := model.Query[PushSubscription]().WhereEq("endpoint", subscription.Endpoint).First(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return PushSubscription{}, err
	case existing.SubscribableType == route.Type && existing.SubscribableID == route.ID:
		err := model.Update(ctx, &existing, db.Values{
			"public_key":       subscription.Keys.P256DH,
			"auth_token":       subscription.Keys.Auth,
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
		Endpoint:         subscription.Endpoint,
		PublicKey:        &subscription.Keys.P256DH,
		AuthToken:        &subscription.Keys.Auth,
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

	_, err = route.query().WhereEq("endpoint", endpoint).Delete(ctx)

	return err
}

// Subscriptions returns owner's subscriptions, newest first.
func Subscriptions[U any](ctx context.Context, owner *U) ([]PushSubscription, error) {
	route, err := routeOf(owner)
	if err != nil {
		return nil, err
	}

	return route.query().OrderByDesc("id").Get(ctx)
}

// checkEndpoint accepts an HTTPS URL that fits the endpoint column and that
// the application's AllowEndpoint, if any, accepts.
func (w *WebPush) checkEndpoint(endpoint string) error {
	if len(endpoint) > maxEndpointLength {
		return fmt.Errorf("webpush: the endpoint is %d characters, but it holds at most %d", len(endpoint), maxEndpointLength)
	}

	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("webpush: the endpoint must be an https URL")
	}

	if w.cfg.AllowEndpoint != nil && !w.cfg.AllowEndpoint(u) {
		return fmt.Errorf("webpush: the endpoint's host %s is not an allowed push service", u.Hostname())
	}

	return nil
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
