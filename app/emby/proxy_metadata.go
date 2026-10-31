package emby

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"flowpan/app/service"
)

var (
	detailItemPattern = regexp.MustCompile(`(?i)^/(?:emby/)?(?:Users/[^/]+/)?Items/[^/]+(?:/PlaybackInfo)?$`)
)

const embyMetadataBodyLimit = 8 << 20

func isEmbyItemMetadataRequest(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	requestPath := strings.TrimSpace(r.URL.Path)
	if detailItemPattern.MatchString(requestPath) {
		return true
	}
	return strings.EqualFold(requestPath, "/Items") && strings.TrimSpace(r.URL.Query().Get("Ids")) != ""
}

func (p *Proxy) tryProxyItemMetadata(w http.ResponseWriter, r *http.Request, flowpan *service.Flowpan, target *url.URL, apiKey string) (bool, error) {
	if !isEmbyItemMetadataRequest(r) {
		return false, nil
	}
	var body []byte
	var err error
	if r.Body != nil {
		body, err = io.ReadAll(io.LimitReader(r.Body, embyMetadataBodyLimit+1))
		if err != nil {
			return true, err
		}
		if len(body) > embyMetadataBodyLimit {
			return true, io.ErrUnexpectedEOF
		}
	}

	endpoint := joinTargetURL(target, r.URL.Path, r.URL.RawQuery)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, endpoint, bytes.NewReader(body))
	if err != nil {
		return true, err
	}
	copyForwardHeaders(req.Header, r.Header)
	req.Header.Del("Accept-Encoding")
	req.Header.Set("Accept-Encoding", "identity")
	injectRequestToken(req, r, apiKey)

	resp, err := p.streamHTTP.Do(req)
	if err != nil {
		if isClientDisconnectError(err) {
			return true, nil
		}
		return true, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, embyMetadataBodyLimit+1))
	if err != nil {
		if isClientDisconnectError(err) {
			return true, nil
		}
		return true, err
	}
	if len(data) > embyMetadataBodyLimit {
		return true, io.ErrUnexpectedEOF
	}

	updated := data
	modified := false
	if len(data) > 0 && flowpan != nil {
		var payload any
		if json.Unmarshal(data, &payload) == nil {
			playbackModified := normalizeEmbyProgressiveMediaSources(payload)
			if playbackModified {
				p.log("[emby][metadata] playback source normalized mode=progressive hls=false")
			}
			if playbackModified {
				if encoded, marshalErr := json.Marshal(payload); marshalErr == nil {
					updated = encoded
					modified = true
				}
			}
		}
	}

	copyResponseHeaders(w.Header(), resp.Header)
	if modified {
		w.Header().Del("Content-Length")
		w.Header().Del("Content-Encoding")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return true, nil
	}
	_, err = w.Write(updated)
	if isClientDisconnectError(err) {
		return true, nil
	}
	return true, err
}

func normalizeEmbyProgressiveMediaSources(payload any) bool {
	return normalizeEmbyProgressiveValue(payload)
}

func normalizeEmbyProgressiveValue(payload any) bool {
	switch value := payload.(type) {
	case map[string]any:
		modified := false
		if sources, ok := value["MediaSources"].([]any); ok {
			for _, source := range sources {
				if normalizeEmbyProgressiveMediaSource(source) {
					modified = true
				}
			}
		}
		for _, key := range []string{"Items", "MediaSources"} {
			if children, ok := value[key].([]any); ok && key == "Items" {
				for _, child := range children {
					if normalizeEmbyProgressiveValue(child) {
						modified = true
					}
				}
			}
		}
		return modified
	case []any:
		modified := false
		for _, item := range value {
			if normalizeEmbyProgressiveValue(item) {
				modified = true
			}
		}
		return modified
	default:
		return false
	}
}

func normalizeEmbyProgressiveMediaSource(value any) bool {
	source, ok := value.(map[string]any)
	if !ok || !isProgressiveVideoContainer(embyMetadataString(source["Container"])) {
		return false
	}
	modified := false
	if strings.EqualFold(strings.TrimSpace(embyMetadataString(source["Protocol"])), "hls") {
		source["Protocol"] = "http"
		modified = true
	}
	if strings.EqualFold(strings.TrimSpace(embyMetadataString(source["TranscodingProtocol"])), "hls") {
		source["TranscodingProtocol"] = "http"
		modified = true
	}
	return modified
}

func embyMetadataString(value any) string {
	text, _ := value.(string)
	return text
}

func isProgressiveVideoContainer(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "avi", "flv", "m2ts", "m4v", "mkv", "mov", "mp4", "mpeg", "mpg", "ts", "webm", "wmv":
		return true
	default:
		return false
	}
}
