package registry

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// A config printed or logged does not show its secret.
func TestRegistryConfigMasksSecret(t *testing.T) {
	const secret = "s3cr3t-registry-token-7f3a"
	c := RegistryConfig{Kind: KindOCI, Host: "ghcr.io", Username: "u", Secret: secret}
	var text, json bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("config", "cfg", c, "ptr", &c)
	slog.New(slog.NewJSONHandler(&json, nil)).Info("config", "cfg", c)
	for what, out := range map[string]string{
		"%v":          fmt.Sprintf("%v", c),
		"%+v":         fmt.Sprintf("%+v", c),
		"%#v":         fmt.Sprintf("%#v", c),
		"Sprint":      fmt.Sprint(c),
		"pointer %+v": fmt.Sprintf("%+v", &c),
		"slice %v":    fmt.Sprintf("%v", []RegistryConfig{c}),
		"slog text":   text.String(),
		"slog json":   json.String(),
	} {
		if strings.Contains(out, secret) {
			t.Errorf("%s shows the secret: %s", what, out)
		}
		if !strings.Contains(out, "ghcr.io") || !strings.Contains(out, "***") {
			t.Errorf("%s = %s, want the host and a masked secret", what, out)
		}
	}
	if c.Secret != secret {
		t.Error("String changed the config")
	}
	if got := fmt.Sprintf("%+v", RegistryConfig{Host: "h"}); strings.Contains(got, "***") {
		t.Errorf("an empty secret is shown as masked: %s", got)
	}
}
