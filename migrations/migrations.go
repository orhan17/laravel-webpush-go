// Package migrations holds the package's database migrations, which the
// package registers in its Register method.
package migrations

import "go.laravel.com/db"

// All is every migration of the package, in order.
var All = []db.Migration{
	{Name: "2026_12_03_000001_create_push_subscriptions_table", Run: createPushSubscriptionsTable},
}
