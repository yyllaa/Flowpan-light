package plugins

import "testing"

func TestBuiltinDefinitionsProjectIntoLegacyCatalog(t *testing.T) {
	index := BuiltinIndex()
	for _, definition := range BuiltinDefinitions() {
		if err := definition.Validate(); err != nil {
			t.Fatalf("%s: %v", definition.ID, err)
		}
		found := false
		for _, manifest := range index.Plugins {
			if manifest.ID != definition.ID {
				continue
			}
			found = true
			if manifest.SchemaVersion != 1 || manifest.Name != definition.Name || len(manifest.Actions) != len(definition.Actions) {
				t.Fatalf("v1 projection mismatch: %+v", manifest)
			}
		}
		if !found {
			t.Fatalf("missing legacy definition %s", definition.ID)
		}
	}
}
