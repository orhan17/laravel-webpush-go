# Web Push notifications for Laravel Go

A port of [laravel-notification-channels/webpush](https://github.com/laravel-notification-channels/webpush) to [Laravel Go](https://laravel.com/go): send your notifications to your users' browsers and phones as Web Push messages.

- Stores every browser a user subscribes from, in the same `push_subscriptions` table as the Laravel package
- Signs requests with VAPID ([RFC 8292](https://www.rfc-editor.org/rfc/rfc8292)) and encrypts payloads with `aes128gcm` ([RFC 8291](https://www.rfc-editor.org/rfc/rfc8291)), using only Go's standard library
- Deletes subscriptions the browser dropped, and keeps push endpoints out of your logs

> **Status:** early release (`v0.x`). The API may change before `v1.0.0`; breaking changes will be listed in the release notes.

## Installation

```shell
go get github.com/orhan17/laravel-webpush-go
```

List the package in `bootstrap/app.go`:

```go
import webpush "github.com/orhan17/laravel-webpush-go"

Packages: []laravel.Package{webpush.New()},
```

Run `laravel migrate` to create the `push_subscriptions` table, then generate a VAPID key pair, which identifies your application to push services:

```shell
laravel webpush:vapid
```

The command writes `VAPID_PUBLIC_KEY` and `VAPID_PRIVATE_KEY` to `.env` (`--show` prints them instead). Also set a contact address that push services can reach you at:

```env
VAPID_SUBJECT=mailto:admin@example.com
```

Keep the keys once you have users: browsers subscribe with the public key, so new keys stop every stored subscription from receiving pushes.

## Subscribing browsers

In the browser, register a service worker and subscribe with your public key, then send the subscription to your application:

```js
const registration = await navigator.serviceWorker.register('/sw.js')
const subscription = await registration.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: 'YOUR_VAPID_PUBLIC_KEY',
})

await fetch('/push-subscriptions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-XSRF-TOKEN': csrfToken },
    body: JSON.stringify(subscription),
})
```

`webpush.Subscription` matches that JSON, so a handler can decode it and store it for the logged-in user:

```go
func StorePushSubscription(r *web.Request) *web.Response {
	subscription, err := r.JSON[webpush.Subscription]()
	if err != nil {
		return web.Fail(err)
	}

	stored, err := webpush.Subscribe(r, r.User[models.User](), subscription)
	if err != nil {
		return web.Fail(err)
	}

	return web.Created(stored)
}
```

A user has one subscription for each browser and device. If another user subscribes with an endpoint that's already stored, as on a shared computer, the subscription moves to them. `webpush.Unsubscribe(ctx, &user, endpoint)` deletes one, and `webpush.Subscriptions(ctx, &user)` lists them.

### Which push services to accept

Your application sends a request to every endpoint it stores, so `Subscribe` accepts only the push services of current browsers (`webpush.KnownPushServices`: Chrome, Edge, Firefox, Safari and the browsers built on them). It never accepts an IP address or `localhost`, and pushes don't follow redirects. To accept other push services, pass your own check or `webpush.AnyHost`:

```go
webpush.New(func(cfg *webpush.Config) {
	cfg.AllowEndpoint = webpush.AnyHost
})
```

With `AnyHost`, a client can still pick a host name that resolves into your network, so prefer a list of the services you need.

`Subscribe` stores an endpoint in one form, with its host in lowercase, so the same browser isn't stored twice.

## Sending notifications

Give your notifiable a `WebPushRoute` method:

```go
// models/user.go
func (u User) WebPushRoute() webpush.Route {
	return webpush.To(&u)
}
```

Then add a `webpush.Message` to your notification's channels:

```go
func (n InvoicePaid) Messages(ctx context.Context, user *models.User) (notification.Messages, error) {
	return notification.Messages{
		Mail: mails.InvoicePaidEmail{Name: user.Name, InvoiceID: n.Invoice.ID},
		Channels: []any{
			webpush.Message{
				Title:   "Invoice paid",
				Body:    fmt.Sprintf("Invoice #%d is paid. Thanks!", n.Invoice.ID),
				Icon:    "/icon.png",
				Actions: []webpush.Action{{Title: "View invoice", Action: "view"}},
				Data:    map[string]string{"url": n.InvoiceURL},
			},
		},
	}, nil
}
```

Send or queue it as usual: `notification.Queue(r, notifications.InvoicePaid{...}, &user)`. The message goes to every browser the user subscribed. The fields up to `Data` are the JSON your service worker receives:

```js
// sw.js
self.addEventListener('push', (event) => {
    const message = event.data.json()
    event.waitUntil(self.registration.showNotification(message.title, message))
})

self.addEventListener('notificationclick', (event) => {
    event.notification.close()
    event.waitUntil(clients.openWindow(event.notification.data.url))
})
```

### Delivery options

| Field | Use |
| --- | --- |
| `TTL` | How long the push service keeps the message for an offline device. Zero means four weeks; `webpush.DeliverNow` drops it unless the device is online |
| `Urgency` | `webpush.UrgencyVeryLow` to `UrgencyHigh`, so a phone on low battery can hold back what can wait |
| `Topic` | A message with the same topic replaces the one the push service still holds, such as an older unread count |

A message is checked when the notification is built: a payload over `webpush.MaxPayload` bytes (3993), or an invalid urgency or topic, fails in the code that sends it, not on the queue worker.

### Failures

- When a push service answers `404` or `410`, the browser dropped the subscription, and the package deletes it. That works with an application HTTP client that ensures success too.
- When other pushes fail, the send returns a `*webpush.SendError` listing them. A queued notification retries, unless every failure is permanent (like a `403` for a VAPID key the push service rejects). A retry pushes again to the user's other browsers, so they may get the message twice.
- An endpoint is a secret that lets anyone push to that browser, so it stays out of logs, traces and errors: the HTTP client sends to the push service's origin with a placeholder path, and the package puts the endpoint in only on the way out. Errors name the push service's host.

## Testing

Fake the notifications to check that your code sent one:

```go
sent := notificationtest.New(client)

// ...

sent.AssertSentTo(&user, func(paid notificationtest.Sent[notifications.InvoicePaid]) bool {
	message, ok := paid.Message[webpush.Message]()

	return ok && message.Title == "Invoice paid"
})
```

To test the push requests themselves, fake them with `httpclienttest.New(client).Respond("*", httpclienttest.Status(201))`.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `VAPID_PUBLIC_KEY`, `VAPID_PRIVATE_KEY` | | The key pair from `webpush:vapid` |
| `VAPID_SUBJECT` | | A `mailto:` or `https:` URL for push services to contact you |
| `WEBPUSH_AUTOMATIC_PADDING` | `true` | Pads short payloads to 3052 bytes so their length doesn't reveal what they say |

`webpush.New` takes functions that change the `webpush.Config` read from these variables.

## Compatible with the Laravel package

The `push_subscriptions` table has the Laravel package's schema, and the migration leaves an existing table alone. Both use the same VAPID keys format.

A subscription also names its owner's model in `subscribable_type`. Laravel Go names a `User` model `user`, while a PHP application without a morph map stores its class, `App\Models\User`. To share the table with a PHP application, map one to the other:

```go
webpush.New(func(cfg *webpush.Config) {
	cfg.SubscribableTypes = map[string]string{"user": `App\Models\User`}
})
```

A `MorphName` method on the model, or `Relation::enforceMorphMap(['user' => User::class])` on the PHP side, works too. The Go application then sends to the subscriptions the PHP application stored, and the other way round.

## Differences from the Laravel package

- **Owner keys:** subscriptions refer to models with an integer primary key. UUID and ULID keys are not supported yet.
- **Failed pushes:** the Laravel package never fails a send: it fires `NotificationFailed` and moves on. Here a failed push fails the send, so a queued notification retries, and the retry pushes again to the browsers that already got the message. See [Failures](#failures).
- **Push services:** only the services of current browsers are accepted by default, see [Which push services to accept](#which-push-services-to-accept). The Laravel package accepts any endpoint.
- **Encoding:** messages are always sent as `aes128gcm`, which every current browser supports. The legacy `aesgcm` encoding is not.
- **Not ported yet:** Declarative Web Push messages, `NotificationSent` / `NotificationFailed` events, and `VAPID_PEM_FILE`.

## Contributing

Contributions are welcome, from bug reports to the features of the Laravel package that aren't ported yet. If you use the package and miss something, open an issue or send a pull request. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the checks.

## License

MIT. See [LICENSE.md](LICENSE.md).
