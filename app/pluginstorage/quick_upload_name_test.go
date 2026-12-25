package pluginstorage

import "testing"

func TestQuickV1UploadName(t *testing.T) {
	d := &driver{}
	d.installation.PluginID = quickPluginV1
	d.definition.ID = "wopan"
	f := &files{driver: d}
	for _, version := range []string{"0.2.10", "0.2.11", "0.2.12", "0.2.13"} {
		d.installation.Version = version
		for input, want := range map[string]string{
			"유다연 - 도키도키♥\uFE0E (扑通扑通)(ドキドキ).flac": "유다연 - 도키도키 (扑通扑通)(ドキドキ).flac",
			"乐♥曲♥\uFE0F.FLAC":           "乐曲.FLAC",
			"♥\uFE0E Artist  Name.flac": "Artist  Name.flac",
			"Artist.flac ♥":             "Artist.flac",
			"♥\nArtist.flac":            "",
			"♥\uFE0F  .flac":            "",
			"中文★❤\uFE0F.flac":           "中文★❤\uFE0F.flac",
			"♥.flac":                    "", "♥": "", "♥\uFE0E..": "", "♥/bad.flac": "",
		} {
			got, err := f.UploadName(input)
			if got != want || (want == "") != (err != nil) {
				t.Errorf("%s: %q gave %q, %v", version, input, got, err)
			}
		}
	}
	const original = "track♥.flac"
	for _, field := range []string{"plugin", "provider"} {
		next := *d
		switch field {
		case "plugin":
			next.installation.PluginID = "another"
		case "provider":
			next.definition.ID = "other"
		}
		if got, err := (&files{driver: &next}).UploadName(original); err != nil || got != original {
			t.Errorf("unexpected change for unrelated %s: %q, %v", field, got, err)
		}
	}
	for _, version := range []string{"0.2.13", "0.3.0", "1.0.0"} {
		d.installation.Version = version
		if got, err := f.UploadName(original); err != nil || got != "track.flac" {
			t.Errorf("version %s lost provider compatibility: %q, %v", version, got, err)
		}
	}
}
