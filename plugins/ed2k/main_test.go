package main

import "testing"

func TestSupportsED2KProvider(t *testing.T) {
	for _, provider := range []string{"p115", "guangya"} {
		if !supportsED2KProvider(provider) {
			t.Errorf("provider %q should support ED2K", provider)
		}
	}
	for _, provider := range []string{"p139", "local", "unknown"} {
		if supportsED2KProvider(provider) {
			t.Errorf("provider %q should not support ED2K", provider)
		}
	}
}
