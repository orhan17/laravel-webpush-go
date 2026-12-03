package webpush_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	webpush "github.com/orhan17/laravel-webpush-go"
)

func endpoints[U any](t *testing.T, client interface{ Context() context.Context }, owner *U) []string {
	t.Helper()

	subscriptions, err := webpush.Subscriptions(client.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	list := make([]string, len(subscriptions))
	for i, s := range subscriptions {
		list[i] = s.Endpoint
	}

	return list
}

func TestSubscribeStoresEveryBrowserOfAUser(t *testing.T) {
	client := newApp(t)
	user := create(t, client, User{Name: "Taylor"})

	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	subscribe(t, client, &user, newBrowser(t, "https://web.push.apple.com/phone"))

	got := endpoints(t, client, &user)
	if len(got) != 2 || got[0] != "https://web.push.apple.com/phone" {
		t.Errorf("the subscriptions are %v", got)
	}
}

func TestSubscribingAgainUpdatesTheKeys(t *testing.T) {
	client := newApp(t)
	user := create(t, client, User{Name: "Taylor"})

	first := subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	renewed := newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop")
	second := subscribe(t, client, &user, renewed)

	list, err := webpush.Subscriptions(client.Context(), &user)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != first.ID || second.ID != first.ID || *list[0].PublicKey != renewed.subscription.Keys.P256DH {
		t.Errorf("after subscribing twice, the subscriptions are %+v", list)
	}
}

// On a shared computer, the browser keeps its endpoint when another user
// logs in, and the pushes must follow the new user.
func TestAnEndpointMovesToTheUserWhoSubscribesWithIt(t *testing.T) {
	client := newApp(t)
	taylor := create(t, client, User{Name: "Taylor"})
	abigail := create(t, client, User{Name: "Abigail"})
	shared := newBrowser(t, "https://fcm.googleapis.com/fcm/send/shared")

	subscribe(t, client, &taylor, shared)
	subscribe(t, client, &abigail, shared)

	if got := endpoints(t, client, &taylor); len(got) != 0 {
		t.Errorf("Taylor still has %v", got)
	}
	if got := endpoints(t, client, &abigail); len(got) != 1 {
		t.Errorf("Abigail has %v", got)
	}
}

func TestOwnersOfAnotherTypeWithTheSameIDDoNotShareSubscriptions(t *testing.T) {
	client := newApp(t)
	user := create(t, client, User{Name: "Taylor"})
	team := create(t, client, Team{})
	if user.ID != team.ID {
		t.Fatalf("the user is %d and the team %d", user.ID, team.ID)
	}

	subscribe(t, client, &team, newBrowser(t, "https://fcm.googleapis.com/fcm/send/team"))

	if got := endpoints(t, client, &user); len(got) != 0 {
		t.Errorf("the user has the team's subscriptions %v", got)
	}
}

func TestUnsubscribeDeletesOnlyThatOwnersEndpoint(t *testing.T) {
	client := newApp(t)
	user := create(t, client, User{Name: "Taylor"})
	other := create(t, client, User{Name: "Abigail"})
	subscribe(t, client, &user, newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop"))
	subscribe(t, client, &other, newBrowser(t, "https://fcm.googleapis.com/fcm/send/other"))

	if err := webpush.Unsubscribe(client.Context(), &user, "https://fcm.googleapis.com/fcm/send/other"); err != nil {
		t.Fatal(err)
	}
	if got := endpoints(t, client, &other); len(got) != 1 {
		t.Error("a user unsubscribed someone else's browser")
	}

	if err := webpush.Unsubscribe(client.Context(), &user, "https://fcm.googleapis.com/fcm/send/laptop"); err != nil {
		t.Fatal(err)
	}
	if got := endpoints(t, client, &user); len(got) != 0 {
		t.Errorf("after unsubscribing, the user has %v", got)
	}
}

func TestSubscribeRejectsUnsafeOrMalformedSubscriptions(t *testing.T) {
	client := newApp(t, func(cfg *webpush.Config) { cfg.AllowEndpoint = webpush.KnownPushServices })
	user := create(t, client, User{Name: "Taylor"})

	valid := newBrowser(t, "https://fcm.googleapis.com/fcm/send/laptop").subscription
	for name, change := range map[string]func(s *webpush.Subscription){
		"http endpoint":      func(s *webpush.Subscription) { s.Endpoint = "http://fcm.googleapis.com/fcm/send/x" },
		"unknown host":       func(s *webpush.Subscription) { s.Endpoint = "https://169.254.169.254/latest/meta-data" },
		"look-alike host":    func(s *webpush.Subscription) { s.Endpoint = "https://evilfcm.googleapis.com.example.com/x" },
		"too long endpoint":  func(s *webpush.Subscription) { s.Endpoint = "https://fcm.googleapis.com/" + strings.Repeat("a", 1024) },
		"missing public key": func(s *webpush.Subscription) { s.Keys.P256DH = "" },
		"malformed auth":     func(s *webpush.Subscription) { s.Keys.Auth = "abc" },
	} {
		s := valid
		change(&s)
		if _, err := webpush.Subscribe(client.Context(), &user, s); err == nil {
			t.Errorf("%s: subscribed", name)
		}
	}

	if _, err := webpush.Subscribe(client.Context(), &user, valid); err != nil {
		t.Errorf("a valid subscription fails: %v", err)
	}
}

func TestKnownPushServices(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":                true,
		"https://updates.push.services.mozilla.com/wpush/v2/x": true,
		"https://web.push.apple.com/x":                         true,
		"https://wns2-par02p.notify.windows.com/w/?token=x":    true,
		"https://localhost/x":                                  false,
		"https://fcm.googleapis.com.evil.com/x":                false,
		"https://notfcm.googleapis.com/x":                      false,
	} {
		u, _ := url.Parse(endpoint)
		if got := webpush.KnownPushServices(u); got != want {
			t.Errorf("%s: %v, want %v", endpoint, got, want)
		}
	}
}
