package pluginapi

import (
	"net/url"
	"testing"
)

func TestStorageAccountEndpointBoundary(t *testing.T) {
	d := StorageDefinition{EndpointField: "endpoint"}
	settings := map[string]any{"endpoint": "http://127.0.0.1:5244/openlist"}
	for _, test := range []struct {
		target string
		want   bool
	}{
		{"http://127.0.0.1:5244/openlist/api/fs/list", true},
		{"http://127.0.0.1:5244/openlist/p/电影%20%231%20%2B%20100%25.mp4?sign=fixture", true},
		{"http://127.0.0.1:5244/openlist2/api/fs/list", false},
		{"http://127.0.0.1:5244/api/fs/list", false},
		{"http://127.0.0.1:5245/openlist/api/fs/list", false},
		{"https://127.0.0.1:5244/openlist/api/fs/list", false},
		{"http://127.0.0.1:5244/openlist/../private", false},
		{"http://127.0.0.1:5244/openlist/%252e%252e/private", false},
		{"http://user@127.0.0.1:5244/openlist/api", false},
		{"http://127.0.0.1:5244/openlist/api#fragment", false},
	} {
		t.Run(test.target, func(t *testing.T) {
			u, err := url.Parse(test.target)
			if err != nil {
				t.Fatal(err)
			}
			if got := d.AllowsEndpointURL(settings, u); got != test.want {
				t.Fatalf("allowed=%v want=%v", got, test.want)
			}
		})
	}
	for _, raw := range []string{"file:///tmp/x", "http://user:pass@host", "http://host/?token=x", "http://host/#x", "http://host/a/../b"} {
		if _, err := StorageEndpoint(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	if (StorageDefinition{}).AllowsEndpointURL(settings, &url.URL{Scheme: "http", Host: "127.0.0.1:5244"}) {
		t.Fatal("legacy plugin inherited endpoint access")
	}
}
