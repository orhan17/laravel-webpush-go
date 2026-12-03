package webpush_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	webpush "github.com/orhan17/laravel-webpush-go"
)

func TestVAPIDShowPrintsANewKeyPair(t *testing.T) {
	client := newApp(t)

	client.Command("webpush:vapid --show").
		AssertSuccessful().
		AssertOutputContains("VAPID_PUBLIC_KEY=").
		AssertOutputContains("VAPID_PRIVATE_KEY=").
		AssertOutputMissing(vapidPrivate)
}

func TestVAPIDDoesNotReplaceKeysWithoutForce(t *testing.T) {
	client := newApp(t)

	client.Command("webpush:vapid").AssertFailed().AssertErrorOutputContains("--force")
}

func TestWriteKeysStartsFromTheExampleFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("APP_NAME=Laravel\nVAPID_PUBLIC_KEY=\nVAPID_PRIVATE_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := webpush.WriteKeys(root, "public", "private"); err != nil {
		t.Fatal(err)
	}

	env, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(env); got != "APP_NAME=Laravel\nVAPID_PUBLIC_KEY=public\nVAPID_PRIVATE_KEY=private\n" {
		t.Errorf(".env is %q", got)
	}

	if err := webpush.WriteKeys(root, "public2", "private2"); err != nil {
		t.Fatal(err)
	}
	env, _ = os.ReadFile(filepath.Join(root, ".env"))
	if !strings.Contains(string(env), "VAPID_PUBLIC_KEY=public2\n") || strings.Count(string(env), "VAPID_PUBLIC_KEY") != 1 {
		t.Errorf(".env is %q", env)
	}
}
