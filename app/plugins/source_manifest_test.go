package plugins

import (
	"strings"
	"testing"
)

func TestNormalizeSourceGitHubForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		input          SourceInput
		wantURL        string
		wantIndexURL   string
		wantNormalized string
	}{
		{
			name:           "repository root uses default plugins index",
			input:          SourceInput{URL: "https://github.com/Acme/Market.git"},
			wantURL:        "https://github.com/Acme/Market",
			wantIndexURL:   "https://raw.githubusercontent.com/Acme/Market/main/plugins/index.json",
			wantNormalized: "github://acme/market?branch=main&index=plugins/index.json",
		},
		{
			name:           "tree address pins branch and directory",
			input:          SourceInput{URL: "https://github.com/Acme/Market/tree/release/plugins"},
			wantURL:        "https://github.com/Acme/Market",
			wantIndexURL:   "https://raw.githubusercontent.com/Acme/Market/release/plugins/index.json",
			wantNormalized: "github://acme/market?branch=release&index=plugins/index.json",
		},
		{
			name:           "raw index retains canonical identity",
			input:          SourceInput{URL: "https://raw.githubusercontent.com/Acme/Market/v1/catalog/index.json"},
			wantURL:        "https://raw.githubusercontent.com/Acme/Market/v1/catalog/index.json",
			wantIndexURL:   "https://raw.githubusercontent.com/Acme/Market/v1/catalog/index.json",
			wantNormalized: "github://acme/market?branch=v1&index=catalog/index.json",
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			spec, err := NormalizeSource(test.input)
			if err != nil {
				t.Fatalf("NormalizeSource() error = %v", err)
			}
			if spec.URL != test.wantURL || spec.IndexURL != test.wantIndexURL || spec.NormalizedURL != test.wantNormalized {
				t.Fatalf("NormalizeSource() = %#v", spec)
			}
		})
	}
}

func TestNormalizeSourceRejectsUntrustedLocation(t *testing.T) {
	t.Parallel()
	for _, input := range []SourceInput{
		{URL: "http://github.com/acme/market"},
		{URL: "https://example.test/acme/market"},
		{URL: "https://github.com/acme/market?ref=main"},
		{URL: "https://github.com/acme/market/tree/../main"},
	} {
		if _, err := NormalizeSource(input); err == nil {
			t.Fatalf("NormalizeSource(%q) succeeded", input.URL)
		}
	}
}

func TestNormalizeManifestWASMContract(t *testing.T) {
	t.Parallel()
	manifest := testRemoteManifest(strings.Repeat("a", 64))
	normalized, err := NormalizeManifest(manifest)
	if err != nil {
		t.Fatalf("NormalizeManifest() error = %v", err)
	}
	if normalized.Runtime.Kind != RuntimeKindWASM || normalized.Package.SHA256 != strings.Repeat("a", 64) {
		t.Fatalf("NormalizeManifest() = %#v", normalized)
	}

	manifest.Runtime.Module = "../plugin.wasm"
	if _, err := NormalizeManifest(manifest); err == nil {
		t.Fatal("NormalizeManifest() accepted traversal module path")
	}

	builtin := PluginManifest{
		SchemaVersion: ManifestSchemaVersion,
		ID:            "test.builtin",
		Version:       "1.0.0",
		Name:          "Test Builtin",
		Runtime:       PluginRuntime{Kind: RuntimeKindBuiltin},
		Package:       PluginPackage{URL: "https://github.com/acme/market/releases/download/v1/plugin.zip"},
	}
	if _, err := NormalizeManifest(builtin); err == nil {
		t.Fatal("NormalizeManifest() accepted a package for a built-in plugin")
	}
}

func testRemoteManifest(packageSHA string) PluginManifest {
	if packageSHA == "" {
		packageSHA = strings.Repeat("0", 64)
	}
	return PluginManifest{
		SchemaVersion:       ManifestSchemaVersion,
		ID:                  "acme.example",
		Version:             "1.2.3",
		Name:                "Acme Example",
		Description:         "Test plugin",
		Category:            "test",
		ConfigSchemaVersion: 1,
		DataSchemaVersion:   1,
		Runtime: PluginRuntime{
			Kind:   RuntimeKindWASM,
			Module: "bin/plugin.wasm",
		},
		Package: PluginPackage{
			URL:       "https://github.com/acme/market/releases/download/v1.2.3/acme.example.zip",
			SHA256:    packageSHA,
			CommitSHA: strings.Repeat("b", 40),
		},
		Permissions: []string{"strm.inspect"},
		Config: []PluginConfigField{
			{Key: "mode", Type: "text", Label: "Mode"},
		},
		Actions: []PluginAction{
			{ID: "inspect", Label: "Inspect", Kind: "probe"},
		},
	}
}
