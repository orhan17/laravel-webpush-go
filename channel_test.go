package webpush_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.laravel.com/httpclienttest"
	"go.laravel.com/notification"

	webpush "github.com/orhan17/laravel-webpush-go"
)

func TestANotificationIsPushedEncryptedToEveryBrowser(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client).Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	laptop := newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop")
	phone := newBrowser(t, "https://web.push.apple.com/phone")
	subscribe(t, client, &user, laptop)
	subscribe(t, client, &user, phone)

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}

	sent := pushes.Sent()
	if len(sent) != 2 {
		t.Fatalf("%d pushes were sent, want 2", len(sent))
	}
	// The HTTP client, which logs and traces the URL it sends to, sees each
	// push service's origin, but never the secret endpoint.
	for _, req := range sent {
		if strings.Contains(req.URL, "laptop") || strings.Contains(req.URL, "phone") {
			t.Fatalf("the HTTP client saw the endpoint %s", req.URL)
		}
	}
	for _, b := range []browser{laptop, phone} {
		origin, _, _ := strings.Cut(strings.TrimPrefix(b.subscription.Endpoint, "https://"), "/")
		pushes.AssertSent(func(req *httpclienttest.Request) bool {
			if req.Method != "POST" || req.URL != "https://"+origin+"/webpush-endpoint" {
				return false
			}
			payload, err := webpush.Decrypt(req.Body, b.key, b.auth)

			return err == nil &&
				string(payload) == `{"title":"Invoice #7 is paid","data":{"url":"/invoices/7"}}` &&
				req.HasHeader("Content-Encoding", "aes128gcm") &&
				req.HasHeader("Content-Type", "application/octet-stream") &&
				req.HasHeader("TTL", "3600") &&
				req.HasHeader("Urgency", "high") &&
				strings.HasPrefix(req.Header.Get("Authorization"), "vapid t=") &&
				strings.HasSuffix(req.Header.Get("Authorization"), ", k="+vapidPublic)
		})
	}
}

func TestAQueuedNotificationIsPushedToo(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client).Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	laptop := newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop")
	subscribe(t, client, &user, laptop)

	if err := notification.Queue(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}

	pushes.AssertSent(func(req *httpclienttest.Request) bool {
		payload, err := webpush.Decrypt(req.Body, laptop.key, laptop.auth)

		return err == nil && strings.Contains(string(payload), "Invoice #7") && req.HasHeader("TTL", "3600")
	})
}

func TestAUserWithoutSubscriptionsGetsNothing(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client)
	user := create(t, client, User{Name: "Taylor"})

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}
	pushes.AssertNothingSent()
}

// Browsers drop subscriptions when the user revokes permission or clears
// site data, and push services then answer 404 or 410.
func TestAnExpiredSubscriptionIsDeleted(t *testing.T) {
	client := newApp(t)
	httpclienttest.New(client).
		Respond("fcm.googleapis.com/*", httpclienttest.Status(410)).
		Respond("updates.push.services.mozilla.com/*", httpclienttest.Status(404)).
		Respond("web.push.apple.com/*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	subscribe(t, client, &user, newBrowser(t, "https://updates.push.services.mozilla.com/wpush/v2/firefox"))
	subscribe(t, client, &user, newBrowser(t, "https://web.push.apple.com/phone"))

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}

	if got := endpoints(t, client, &user); len(got) != 1 || got[0] != "https://web.push.apple.com/phone" {
		t.Errorf("the subscriptions left are %v", got)
	}
}

func TestAFailedPushIsRetriedUnlessItIsPermanent(t *testing.T) {
	for _, c := range []struct {
		status    int
		permanent bool
	}{{500, false}, {429, false}, {403, true}, {400, true}} {
		client := newApp(t)
		httpclienttest.New(client).
			Respond("fcm.googleapis.com/*", httpclienttest.Status(c.status)).
			Respond("web.push.apple.com/*", httpclienttest.Status(201))
		user := create(t, client, User{Name: "Taylor"})
		subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/secret-token"))
		subscribe(t, client, &user, newBrowser(t, "https://web.push.apple.com/phone"))

		err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user)

		var failed *webpush.SendError
		if !errors.As(err, &failed) || len(failed.Failures) != 1 || failed.Failures[0].Host != "fcm.googleapis.com" {
			t.Fatalf("%d: the error is %v", c.status, err)
		}
		if failed.Permanent() != c.permanent {
			t.Errorf("%d: permanent = %v, want %v", c.status, failed.Permanent(), c.permanent)
		}
		if strings.Contains(err.Error(), "secret-token") {
			t.Errorf("%d: the error shows the endpoint: %v", c.status, err)
		}
		if got := endpoints(t, client, &user); len(got) != 2 {
			t.Errorf("%d: a failed subscription was deleted", c.status)
		}
	}
}

func TestASubscriptionWithoutKeysIsWokenWithAnEmptyBody(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client).Respond("*", httpclienttest.Status(201))
	user := create(t, client, User{Name: "Taylor"})
	route := user.WebPushRoute()
	create(t, client, webpush.PushSubscription{SubscribableType: route.Type, SubscribableID: route.ID, Endpoint: "https://fcm.googleapis.com/fcm/send/old"})

	if err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user); err != nil {
		t.Fatal(err)
	}

	pushes.AssertSent(func(req *httpclienttest.Request) bool {
		return len(req.Body) == 0 && req.Header.Get("Content-Encoding") == "" && req.HasHeader("TTL", "3600")
	})
}

func TestPushingWithoutVAPIDKeysFails(t *testing.T) {
	client := newApp(t, func(cfg *webpush.Config) { cfg.PublicKey, cfg.PrivateKey = "", "" })
	pushes := httpclienttest.New(client)
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))

	err := notification.Send(client.Context(), InvoicePaid{ID: 7}, &user)
	if err == nil || !strings.Contains(err.Error(), "webpush:vapid") {
		t.Errorf("the error is %v", err)
	}
	pushes.AssertNothingSent()
}

type TooLong struct{}

func (TooLong) Messages(context.Context, *User) (notification.Messages, error) {
	return notification.Messages{Channels: []any{webpush.Message{Body: strings.Repeat("a", webpush.MaxPayload)}}}, nil
}

func TestAMessageThatDoesNotFitFailsBeforeAnythingIsSent(t *testing.T) {
	client := newApp(t)
	pushes := httpclienttest.New(client)
	user := create(t, client, User{Name: "Taylor"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))

	if err := notification.Send(client.Context(), TooLong{}, &user); err == nil {
		t.Error("a message over the size limit was sent")
	}
	pushes.AssertNothingSent()

}
