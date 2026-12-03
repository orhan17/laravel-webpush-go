package webpush_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/notification"

	webpush "github.com/orhan17/laravel-webpush-go"
)

// Laravel's package stores the user's class, App\Models\User, in
// subscribable_type. With SubscribableTypes mapping the Go morph name to it,
// the subscriptions a PHP application stored get the pushes, and the ones Go
// stores are the PHP application's too.
func TestSubscriptionsSharedWithAPHPApplication(t *testing.T) {
	const class = `App\Models\User`
	client := newApp(t, func(cfg *webpush.Config) { cfg.SubscribableTypes = map[string]string{"user": class} })
	pushes := httpclienttest.New(client).Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})

	php := newBrowser(t, "https://fcm.googleapis.com/fcm/send/php").subscription
	create(t, client, webpush.PushSubscription{
		SubscribableType: class,
		SubscribableID:   user.ID,
		Endpoint:         php.Endpoint,
		PublicKey:        &php.Keys.P256DH,
		AuthToken:        &php.Keys.Auth,
	})
	if got := endpoints(t, client, &user); len(got) != 1 {
		t.Fatalf("the user has %v, want the PHP subscription", got)
	}

	stored := subscribe(t, client, &user, newBrowser(t, "https://web.push.apple.com/go"))
	if stored.SubscribableType != class {
		t.Fatalf("Subscribe stored %q, want %q", stored.SubscribableType, class)
	}

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}
	if sent := len(pushes.Sent()); sent != 2 {
		t.Fatalf("%d pushes were sent, want 2", sent)
	}

	if err := webpush.Unsubscribe(client.Context(), &user, php.Endpoint); err != nil {
		t.Fatal(err)
	}
	if got := endpoints(t, client, &user); len(got) != 1 {
		t.Fatalf("after unsubscribing, the user has %v", got)
	}
}

// The application sends a request to every stored endpoint, so by default
// only the push services of browsers are accepted, and an address or
// localhost never is.
func TestEndpointsAreLimitedToPushServices(t *testing.T) {
	user := User{Name: "Taylor"}
	unsafe := []string{
		"https://127.0.0.1:6379/x",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/x",
		"https://localhost/admin",
		"https://admin.localhost/x",
		"https://user@fcm.googleapis.com/fcm/send/x",
	}

	client := newApp(t)
	user = create(t, client, user)
	for _, endpoint := range append(unsafe, "https://push.example.com/x") {
		if _, err := webpush.Subscribe(client.Context(), &user, newBrowser(t, endpoint).subscription); err == nil {
			t.Errorf("by default, %s is accepted", endpoint)
		}
	}
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/x"))

	client = newApp(t, func(cfg *webpush.Config) { cfg.AllowEndpoint = webpush.AnyHost })
	user = create(t, client, User{Name: "Taylor"})
	for _, endpoint := range unsafe {
		if _, err := webpush.Subscribe(client.Context(), &user, newBrowser(t, endpoint).subscription); err == nil {
			t.Errorf("with AnyHost, %s is accepted", endpoint)
		}
	}
	subscribe(t, client, &user, newBrowser(t, "https://push.example.com/x"))
}

// A push service never redirects, so a redirect isn't followed to wherever
// it points, such as an address inside the network.
func TestAPushDoesNotFollowRedirects(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client).
		Respond("fcm.googleapis.com/*", httpclienttest.Status(307).WithHeader("Location", "http://10.0.0.1/admin")).
		Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))

	err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user)
	if _, ok := errors.AsType[*webpush.SendError](err); !ok {
		t.Fatalf("the error is %v, want a SendError", err)
	}
	if sent := pushes.Sent(); len(sent) != 1 {
		t.Fatalf("%d requests were sent, want only the push", len(sent))
	}
}

// An application whose HTTP client ensures success gets a 410 as a
// StatusError. The subscription is still deleted.
func TestAGoneSubscriptionIsDeletedWhenTheClientEnsuresSuccess(t *testing.T) {
	client := newAppWith(t, laravel.Options{
		Packages: []laravel.Package{webpush.New()},
		HTTP:     func(c *httpclient.Client) *httpclient.Client { return c.EnsureSuccessful() },
	})
	httpclienttest.New(client).Respond("*", httpclienttest.Status(410))
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}
	if got := endpoints(t, client, &user); len(got) != 0 {
		t.Fatalf("the gone subscription is still there: %v", got)
	}
}

// The push reaches the endpoint's own path, while the HTTP client, whose URL
// goes to logs, traces and errors, only sees a placeholder.
func TestThePushReachesTheRealEndpoint(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
	)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	pkg := webpush.New()
	pkg.SendThrough(server.Client().Transport)
	var urls []string
	client := newAppWith(t, laravel.Options{
		Packages: []laravel.Package{pkg},
		HTTP: func(c *httpclient.Client) *httpclient.Client {
			return c.AfterResponse(func(res *httpclient.Response) {
				urls = append(urls, res.URL.String())
			})
		},
	})
	user := create(t, client, User{Name: "Taylor"})
	b := newBrowser(t, server.URL+"/push/SECRET")
	create(t, client, webpush.PushSubscription{
		SubscribableType: "user",
		SubscribableID:   user.ID,
		Endpoint:         b.subscription.Endpoint,
		PublicKey:        &b.subscription.Keys.P256DH,
		AuthToken:        &b.subscription.Keys.Auth,
	})

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths[0] != "/push/SECRET" {
		t.Fatalf("the push service got %v", paths)
	}
	if len(urls) != 1 || strings.Contains(urls[0], "SECRET") {
		t.Fatalf("the HTTP client saw %v", urls)
	}

	server.Close()
	err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("the error is %v", err)
	}
}

// A browser's endpoint is stored in one form, however the client spelled
// it, so error messages and lookups see the same one.
func TestSubscribeStoresTheCanonicalEndpoint(t *testing.T) {
	client := newApp(t)
	user := create(t, client, User{Name: "Taylor"})

	stored := subscribe(t, client, &user, newBrowser(t, "HTTPS://FCM.googleapis.com/fcm/send/Abc#x"))
	if stored.Endpoint != "https://fcm.googleapis.com/fcm/send/Abc" {
		t.Fatalf("stored %q", stored.Endpoint)
	}
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/Abc"))
	if got := endpoints(t, client, &user); len(got) != 1 {
		t.Fatalf("the user has %v", got)
	}

	if err := webpush.Unsubscribe(client.Context(), &user, "HTTPS://FCM.googleapis.com/fcm/send/Abc"); err != nil {
		t.Fatal(err)
	}
	if got := endpoints(t, client, &user); len(got) != 0 {
		t.Fatalf("after unsubscribing, the user has %v", got)
	}
}

// When deleting a gone subscription fails, the other browsers still get the
// push, and the failure is reported.
func TestAFailedDeleteDoesNotStopTheOtherPushes(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client).
		Respond("fcm.googleapis.com/*", httpclienttest.Status(410)).
		Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	subscribe(t, client, &user, newBrowser(t, "https://web.push.apple.com/phone"))
	if _, err := db.Unprepared(client.Context(), "create trigger keep before delete on push_subscriptions begin select raise(abort, 'locked'); end"); err != nil {
		t.Fatal(err)
	}

	err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user)
	failed, ok := errors.AsType[*webpush.SendError](err)
	if !ok || len(failed.Failures) != 1 || failed.Failures[0].Host != "fcm.googleapis.com" {
		t.Fatalf("the error is %v", err)
	}
	if sent := len(pushes.Sent()); sent != 2 {
		t.Fatalf("%d pushes were sent, want 2", sent)
	}
}
