package webpush

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/console"
)

// VAPIDCommand is the webpush:vapid command. It generates a VAPID key pair
// and writes it to .env, or prints it with --show.
type VAPIDCommand struct {
	show, force bool
	configured  bool
	// root is where .env is; empty means the application's root.
	root string
}

func (*VAPIDCommand) Name() string { return "webpush:vapid" }

func (*VAPIDCommand) Description() string {
	return "Generate the VAPID keys that sign Web Push messages"
}

func (v *VAPIDCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&v.show, "show", false, "Print the keys without changing .env")
	flags.BoolVar(&v.force, "force", false, "Replace existing keys, which stops every stored subscription from receiving pushes")
}

func (v *VAPIDCommand) Run(_ context.Context, c *console.Console) error {
	public, private, err := GenerateKeys()
	if err != nil {
		return err
	}

	if v.show {
		c.Line("VAPID_PUBLIC_KEY=" + public)
		c.Line("VAPID_PRIVATE_KEY=" + private)

		return nil
	}

	// Browsers subscribe with the public key, so new keys orphan every
	// subscription stored so far.
	if v.configured && !v.force {
		return errors.New("VAPID keys are already set; pass `--force` to replace them, which stops every stored subscription from receiving pushes until its browser subscribes again")
	}

	root := v.root
	if root == "" {
		root = config.Root()
	}
	if err := writeKeys(root, public, private); err != nil {
		return err
	}

	c.Success("VAPID keys set. Subscribe in the browser with VAPID_PUBLIC_KEY as the applicationServerKey.")

	return nil
}

// writeKeys sets VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY in root's .env,
// starting from .env.example when there is no .env yet.
func writeKeys(root, public, private string) error {
	path := filepath.Join(root, ".env")
	contents, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		contents, err = os.ReadFile(filepath.Join(root, ".env.example"))
		if errors.Is(err, fs.ErrNotExist) {
			contents, err = nil, nil
		}
	}
	if err != nil {
		return err
	}

	updated := setEnv(string(contents), "VAPID_PUBLIC_KEY", public)
	updated = setEnv(updated, "VAPID_PRIVATE_KEY", private)

	return os.WriteFile(path, []byte(updated), 0o600)
}

// setEnv replaces name's line in contents, or appends one.
func setEnv(contents, name, value string) string {
	line := name + "=" + value
	pattern := regexp.MustCompile(`(?m)^` + name + `=.*$`)
	if pattern.MatchString(contents) {
		return pattern.ReplaceAllLiteralString(contents, line)
	}

	if contents != "" && !strings.HasSuffix(contents, "\n") {
		contents += "\n"
	}

	return contents + line + "\n"
}
