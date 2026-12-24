package webpush_test

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/notification"
	"go.laravel.com/schema"

	webpush "github.com/orhan17/laravel-webpush-go"
)

// User is the notifiable the tests push to.
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (u User) WebPushRoute() webpush.Route {
	return webpush.To(&u)
}

// Team is a second kind of owner, to check that owners of different types
// with the same ID don't share subscriptions.
type Team struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func createTables(ctx context.Context) error {
	if err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.Timestamps()
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "teams", func(table *schema.Blueprint) {
		table.ID()
		table.Timestamps()
	})
}

// InvoicePaid is a notification with a Web Push message.
type InvoicePaid struct {
	ID int64
}

func (n InvoicePaid) Messages(context.Context, *User) (notification.Messages, error) {
	return notification.Messages{Channels: []any{webpush.Message{
		Title:   fmt.Sprintf("Invoice #%d is paid", n.ID),
		Data:    map[string]string{"url": fmt.Sprintf("/invoices/%d", n.ID)},
		TTL:     time.Hour,
		Urgency: webpush.UrgencyHigh,
	}}}, nil
}

// vapidKeys is a key pair shared by the tests.
var vapidPublic, vapidPrivate = func() (string, string) {
	public, private, err := webpush.GenerateKeys()
	if err != nil {
		panic(err)
	}

	return public, private
}()

// newApp builds an application with the package and VAPID keys.
func newApp(t testing.TB, configure ...func(cfg *webpush.Config)) *laraveltest.Client {
	t.Helper()

	return newAppWith(t, laravel.Options{Packages: []laravel.Package{webpush.New(configure...)}})
}

// newAppWith builds an application from options, which list the package,
// with the tables and VAPID keys.
func newAppWith(t testing.TB, options laravel.Options) *laraveltest.Client {
	t.Helper()

	options.Drivers = []db.Driver{sqlite.Driver}
	options.Migrations = []db.Migration{{Name: "0001_01_01_000000_create_tables", Run: createTables}}

	return laraveltest.New(t, options,
		laraveltest.Env(map[string]string{
			"DATABASE_URL":      "sqlite::memory:",
			"QUEUE_CONNECTION":  "sync",
			"VAPID_PUBLIC_KEY":  vapidPublic,
			"VAPID_PRIVATE_KEY": vapidPrivate,
			"VAPID_SUBJECT":     "mailto:admin@example.com",
		}),
		laraveltest.RefreshDatabase,
	)
}

func create[T any](t testing.TB, client *laraveltest.Client, m T) T {
	t.Helper()

	if err := model.Create(client.Context(), &m); err != nil {
		t.Fatal(err)
	}

	return m
}

// browser is a browser's push subscription with its private key, so a test
// can decrypt what it receives.
type browser struct {
	key          *ecdh.PrivateKey
	auth         []byte
	subscription webpush.Subscription
}

func newBrowser(t testing.TB, endpoint string) browser {
	t.Helper()

	key, err := ecdh.P256().GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := []byte("0123456789abcdef")

	return browser{key: key, auth: auth, subscription: webpush.Subscription{
		Endpoint: endpoint,
		Keys: webpush.SubscriptionKeys{
			P256DH: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
			Auth:   base64.RawURLEncoding.EncodeToString(auth),
		},
	}}
}

func subscribe[U any](t testing.TB, client *laraveltest.Client, owner *U, b browser) webpush.PushSubscription {
	t.Helper()

	subscription, err := webpush.Subscribe(client.Context(), owner, b.subscription)
	if err != nil {
		t.Fatal(err)
	}

	return subscription
}
