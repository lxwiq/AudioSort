package config

import "testing"

func TestPreferredLanguageByName(t *testing.T) {
	for in, want := range map[string]string{
		"Français": "fr", "french": "fr", "Portuguese": "pt", " fr ": "fr",
		"en-GB": "en-GB", "pt_BR": "pt_BR", // a region chooses the Audible store
	} {
		cfg := DefaultConfig()
		cfg.PreferredLanguage = in
		cfg.normalize()
		if cfg.PreferredLanguage != want {
			t.Errorf("%q is read as %q, want %q", in, cfg.PreferredLanguage, want)
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}
