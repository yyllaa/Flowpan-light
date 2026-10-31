package audiobook

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Imported data is separate from user edits (metadata.json). No sidecar is ever
// written to the cloud. Arbitrary JSON/TXT files are not treated as book metadata.
func ImportCloudSidecars(bookPath string, files map[string]string) error {
	var metadata bookMetadataFile
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		filename := files[name]
		switch {
		case name == "desc.txt" || name == "reader.txt":
			raw, err := os.ReadFile(filename)
			if err != nil {
				return err
			}
			v := strings.TrimSpace(string(raw))
			if name == "desc.txt" {
				metadata.Description = &v
			} else {
				metadata.Narrator = &v
			}
		case strings.HasSuffix(name, ".opf") || strings.HasSuffix(name, ".nfo"):
			raw, err := os.ReadFile(filename)
			if err != nil {
				return err
			}
			var doc struct {
				XMLName     xml.Name
				Title       string `xml:"title"`
				Author      string `xml:"author"`
				Narrator    string `xml:"narrator"`
				Description string `xml:"plot"`
				Metadata    struct {
					Title       string   `xml:"title"`
					Creators    []string `xml:"creator"`
					Description string   `xml:"description"`
					Publisher   string   `xml:"publisher"`
					Language    string   `xml:"language"`
				} `xml:"metadata"`
			}
			if err = xml.Unmarshal(raw, &doc); err != nil {
				return fmt.Errorf("parse audiobook sidecar %s: %w", name, err)
			}
			set := func(p **string, v string) {
				if strings.TrimSpace(v) != "" {
					copy := strings.TrimSpace(v)
					*p = &copy
				}
			}
			set(&metadata.Title, firstNonEmpty(doc.Metadata.Title, doc.Title))
			set(&metadata.Author, firstNonEmpty(strings.Join(doc.Metadata.Creators, ", "), doc.Author))
			set(&metadata.Description, firstNonEmpty(doc.Metadata.Description, doc.Description))
			set(&metadata.Narrator, doc.Narrator)
			set(&metadata.Language, doc.Metadata.Language)
			set(&metadata.Publisher, doc.Metadata.Publisher)
		}
	}
	// JSON has priority over XML and text. Accept both ABS and Flowpan spellings.
	if filename := files["metadata.json"]; filename != "" {
		raw, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		if _, ok := fields["author"]; !ok {
			if authors, ok := fields["authors"]; ok {
				value := audiobookMetadataSeriesText(authors)
				fields["author"], _ = json.Marshal(value)
			}
		}
		if _, ok := fields["narrator"]; !ok {
			if narrators, ok := fields["narrators"]; ok {
				value := audiobookMetadataSeriesText(narrators)
				fields["narrator"], _ = json.Marshal(value)
			}
		}
		if value, ok := fields["publishedYear"]; ok {
			var text string
			var year int
			if json.Unmarshal(value, &year) != nil {
				_ = json.Unmarshal(value, &text)
				year, _ = strconv.Atoi(text)
			}
			fields["published_year"], _ = json.Marshal(year)
		}
		// Cloud cover paths and chapter edit IDs are not local filesystem capabilities.
		delete(fields, "cover_path")
		delete(fields, "chapters")
		normalized, _ := json.Marshal(fields)
		var imported bookMetadataFile
		if err = json.Unmarshal(normalized, &imported); err != nil {
			return err
		}
		var dst, src map[string]json.RawMessage
		base, _ := json.Marshal(metadata)
		_ = json.Unmarshal(base, &dst)
		_ = json.Unmarshal(normalized, &src)
		for k, v := range src {
			dst[k] = v
		}
		merged, _ := json.Marshal(dst)
		if err = json.Unmarshal(merged, &metadata); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	filename := filepath.Join(bookPath, "cloud-metadata.json")
	if old, err := os.ReadFile(filename); err == nil && string(old) == string(raw) {
		return nil
	}
	temp, err := os.CreateTemp(bookPath, ".cloud-metadata-*")
	if err != nil {
		return err
	}
	tmp := temp.Name()
	defer os.Remove(tmp)
	if _, err = temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filename)
}
