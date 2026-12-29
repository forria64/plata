// Secrets loading: platform credentials live in their own file, never
// in the layered config tree. The file is user-managed, must never be
// committed anywhere, and must be readable by the owner only. Credential
// values are never echoed into error messages or logs.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// ownerOnlyMask is the permission bit set that must be clear on the
// secrets file: no group or world bits.
const ownerOnlyMask = 0o077

// H1Secret is the HackerOne credential pair.
type H1Secret struct {
	Identifier string `toml:"identifier"`
	Token      string `toml:"token"`
}

// Complete reports whether the credential pair is non-blank.
func (h H1Secret) Complete() bool {
	return strings.TrimSpace(h.Identifier) != "" && strings.TrimSpace(h.Token) != ""
}

// Secrets is the parsed credentials file. Sections are per platform and
// referenced by name only; the layered config tree never carries these
// values.
type Secrets struct {
	H1 H1Secret `toml:"h1"`
}

// LoadSecrets reads and validates the secrets file. The chmod 600 check
// runs before parsing: group or world readability aborts startup naming
// the file and the mode, never the values.
func LoadSecrets(path string) (*Secrets, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	mode := info.Mode().Perm()
	if mode&ownerOnlyMask != 0 {
		return nil, fmt.Errorf(
			"%s: permissions are %o, must have no group or world permissions (owner-only, for example 600)", path, mode)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	secrets := &Secrets{}
	metadata, err := toml.Decode(string(raw), secrets)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if keys := undecodedKeys(metadata); len(keys) > 0 {
		return nil, fmt.Errorf("%s: unknown keys: %s", path, strings.Join(keys, ", "))
	}
	return secrets, nil
}
