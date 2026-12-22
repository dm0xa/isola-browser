package config

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// NamedSecret is a password an agent may use by name, on its sites only. The
// agent never sees the value.
type NamedSecret struct {
	Name  string   `yaml:"name" json:"name"`
	Value string   `yaml:"value" json:"value"`
	Sites []string `yaml:"sites" json:"sites"`
}

// minSecretLen keeps the value distinctive enough to be masked in tool answers
// without masking ordinary text.
const minSecretLen = 8

var secretNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// loadNamedSecrets takes the list from the environment (a JSON array) when set,
// otherwise from the file. Errors name the entry, never its value.
func loadNamedSecrets(fromFile []NamedSecret) ([]NamedSecret, error) {
	secrets := fromFile
	if raw := getenv("MCP_SECRETS"); raw != "" {
		secrets = nil
		if json.Unmarshal([]byte(raw), &secrets) != nil {
			return nil, fmt.Errorf(`config: ISOLA_MCP_SECRETS must be a JSON array of {"name","value","sites"}`)
		}
	}
	seen := make(map[string]bool, len(secrets))
	out := make([]NamedSecret, 0, len(secrets))
	for i, s := range secrets {
		switch {
		case !secretNamePattern.MatchString(s.Name):
			return nil, fmt.Errorf("config: secret %d needs a name of letters, digits, - and _ (max 64)", i+1)
		case seen[s.Name]:
			return nil, fmt.Errorf("config: secret %q is defined twice", s.Name)
		case len(s.Value) < minSecretLen:
			return nil, fmt.Errorf("config: secret %q must be at least %d characters", s.Name, minSecretLen)
		case len(s.Sites) == 0:
			return nil, fmt.Errorf("config: secret %q needs the sites it may be used on", s.Name)
		}
		sites, err := NormalizeSites(s.Sites)
		if err != nil {
			return nil, fmt.Errorf("config: secret %q: %w", s.Name, err)
		}
		seen[s.Name] = true
		s.Sites = sites
		out = append(out, s)
	}
	return out, nil
}
