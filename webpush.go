// Package webpush sends Laravel Go notifications to browsers as Web Push
// messages. It is a port of laravel-notification-channels/webpush: it stores
// each user's push subscriptions, signs requests with VAPID (RFC 8292), and
// encrypts payloads with aes128gcm (RFC 8291) using only the standard
// library.
package webpush

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"go.laravel.com"

	"github.com/orhan17/laravel-webpush-go/migrations"
)

// Config is the package's configuration. Register fills it from the
// environment, then applies the functions passed to [New].
type Config struct {
	// PublicKey and PrivateKey are the VAPID key pair, base64url-encoded.
	// VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY set them, and the
	// webpush:vapid command generates them.
	PublicKey, PrivateKey string
	// Subject is a mailto: or https: URL that push services can contact you
	// at if your pushes cause trouble. VAPID_SUBJECT sets it.
	Subject string
	// Padding is the size, in bytes, that shorter payloads are padded to.
	// It is DefaultPadding, or 0 when WEBPUSH_AUTOMATIC_PADDING is false.
	Padding int
	// AllowEndpoint decides which push services Subscribe accepts
	// endpoints from. It defaults to [KnownPushServices], the services of
	// current browsers, because the application sends a request to every
	// stored endpoint. [AnyHost] accepts other services too. Subscribe
	// always rejects IP addresses and localhost.
	AllowEndpoint func(endpoint *url.URL) bool
	// SubscribableTypes maps a model's morph name, such as "user", to what
	// the subscribable_type column holds for it. A database shared with a
	// PHP application that has no morph map needs the PHP class here:
	//
	//	cfg.SubscribableTypes = map[string]string{"user": `App\Models\User`}
	SubscribableTypes map[string]string
}

// WebPush is the package. Install it with laravel.Options.Packages.
type WebPush struct {
	configure []func(cfg *Config)
	cfg       Config
	vapid     *vapid
	// transport sends the pushes: it puts the secret endpoint into a copy
	// of each request, so the URL the HTTP client logs leaves it out.
	transport endpointTransport
}

// New returns the package. Each configure function changes the settings that
// Register read from the environment.
func New(configure ...func(cfg *Config)) *WebPush {
	return &WebPush{configure: configure, transport: endpointTransport{next: defaultTransport()}}
}

// Register reads the configuration and registers the package's migration,
// notification channel and webpush:vapid command.
func (w *WebPush) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		PublicKey:  env.String("VAPID_PUBLIC_KEY", ""),
		PrivateKey: env.String("VAPID_PRIVATE_KEY", ""),
		Subject:    env.String("VAPID_SUBJECT", ""),
		Padding:    DefaultPadding,
	}
	if !env.Bool("WEBPUSH_AUTOMATIC_PADDING", true) {
		cfg.Padding = 0
	}
	for _, configure := range w.configure {
		configure(&cfg)
	}
	if cfg.AllowEndpoint == nil {
		cfg.AllowEndpoint = KnownPushServices
	}

	if cfg.Padding < 0 || cfg.Padding > MaxPayload {
		return fmt.Errorf("webpush: Padding is %d, but it must be between 0 and %d", cfg.Padding, MaxPayload)
	}

	// Without keys the application still starts, so webpush:vapid can
	// generate them. Pushes fail until they are set.
	if cfg.PublicKey != "" || cfg.PrivateKey != "" {
		keys, err := parseVAPID(cfg.PublicKey, cfg.PrivateKey, cfg.Subject)
		if err != nil {
			return err
		}
		w.vapid = keys
	}
	w.cfg = cfg

	app.Services(w)
	app.Migrations(migrations.All...)
	app.NotificationChannels(Channel)
	app.Commands(&VAPIDCommand{configured: w.vapid != nil})

	return nil
}

// Config returns the configuration the package registered with.
func (w *WebPush) Config() Config {
	return w.cfg
}

// errNoKeys is returned for a push without VAPID keys.
var errNoKeys = permanent(errors.New("webpush: VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY are not set; run `laravel webpush:vapid` to generate them"))

func from(ctx context.Context) *WebPush {
	return laravel.ServicesOf[*WebPush](ctx)
}

var _ laravel.Package = (*WebPush)(nil)
