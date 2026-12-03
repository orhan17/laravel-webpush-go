package migrations

import (
	"context"

	"go.laravel.com/schema"
)

// createPushSubscriptionsTable creates the table with the schema of the
// Laravel package's migration. A database that a PHP application already
// migrated keeps its table, so both applications can share it.
func createPushSubscriptionsTable(ctx context.Context) error {
	exists, err := schema.HasTable(ctx, "push_subscriptions")
	if err != nil || exists {
		return err
	}

	return schema.Create(ctx, "push_subscriptions", func(table *schema.Blueprint) {
		table.ID()
		table.Morphs("subscribable")
		table.String("endpoint").Length(1024).Charset("ascii").Unique()
		table.String("public_key").Nullable()
		table.String("auth_token").Nullable()
		table.String("content_encoding").Nullable()
		table.Timestamps()
	})
}
