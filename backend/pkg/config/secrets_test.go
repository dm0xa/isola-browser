package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadNamedSecrets(t *testing.T) {
	file := []NamedSecret{{Name: "shop", Value: "from-the-file", Sites: []string{"Shop.Example"}}}
	got, err := loadNamedSecrets(file)
	if err != nil || len(got) != 1 || got[0].Sites[0] != "shop.example" {
		t.Fatalf("file: %+v, %v", got, err)
	}
	t.Setenv("ISOLA_MCP_SECRETS", `[{"name":"bank","value":"from-the-env","sites":["bank.example"]}]`)
	if got, err = loadNamedSecrets(file); err != nil || len(got) != 1 || got[0].Name != "bank" {
		t.Fatalf("env: %+v, %v", got, err)
	}
}

func TestLoadNamedSecretsRejects(t *testing.T) {
	sites := []string{"shop.example"}
	for name, list := range map[string][]NamedSecret{
		"bad name":  {{Name: "a b", Value: "hunter2hunter2", Sites: sites}},
		"short":     {{Name: "a", Value: "hunter2", Sites: sites}},
		"no sites":  {{Name: "a", Value: "hunter2hunter2"}},
		"bad site":  {{Name: "a", Value: "hunter2hunter2", Sites: []string{"https://shop.example"}}},
		"duplicate": {{Name: "a", Value: "hunter2hunter2", Sites: sites}, {Name: "a", Value: "hunter2hunter2", Sites: sites}},
	} {
		if _, err := loadNamedSecrets(list); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: the error holds the value: %v", name, err)
		}
	}
	t.Setenv("ISOLA_MCP_SECRETS", `{"hunter2"`)
	if _, err := loadNamedSecrets(nil); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("bad JSON: %v", err)
	}
}

// The documented file layout must load.
func TestSecretsFromYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("mcp:\n  secrets:\n    - name: shop_password\n      value: hunter2hunter2\n      sites: [shop.example]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFrom(path)
	if err != nil || len(cfg.Secrets) != 1 || cfg.Secrets[0].Name != "shop_password" {
		t.Fatalf("%+v, %v", cfg, err)
	}
}
