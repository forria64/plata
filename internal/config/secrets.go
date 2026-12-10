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
// secrets file: readable by the owner alone.
const ownerOnlyMask = 0o077

// H1Secret is the HackerOne credential pair.
type H1Secret struct {
	Identifier string `toml:"identifier"`
	Token      string `toml:"token"`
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
			"%s: permissions are %o, owner-only (600) is required", path, mode)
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
	if undecoded := metadata.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, key := range undecoded {
			keys = append(keys, strings.Join(key, "."))
		}
		return nil, fmt.Errorf("%s: unknown keys: %s", path, strings.Join(keys, ", "))
	}
	return secrets, nil
}

// Complete reports whether the credentials for a platform section are
// present and non-blank. Callers fail startup when a platform is
// enabled in config without complete secrets.
func (s *Secrets) Complete(secret H1Secret) bool {
	return secret.Identifier != "" && secret.Token != ""
}
