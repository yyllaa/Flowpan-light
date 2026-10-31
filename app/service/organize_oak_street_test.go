package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const oakStreetRelease = "[逃出绝命街] [UHD原盘DIY简繁双语四字幕 国语+国配字幕 BDJ菜单修改] The End of Oak Street 2026 GBR UHD Blu-ray 2160p DV HDR HEVC TrueHD 7.1 Atmos-sh@CHDBits.iso"
const oakStreetMovie = `{"id":1101383,"title":"逃出绝命街","original_title":"The End of Oak Street","release_date":"2026-08-12"}`

type oakStreetTransport func(*http.Request) (*http.Response, error)

func (f oakStreetTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func oakStreetResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestOrganizeOakStreetTitle(t *testing.T) {
	for _, input := range []string{oakStreetRelease, "/Flowpan/整理目录/" + oakStreetRelease} {
		v := newOrganizeVideoInfo(input, 0, OrganizeConfigPayload{})
		if v.Name != "逃出绝命街" || v.EnName != "The End of Oak Street" || v.Year != "2026" || v.Ext != ".iso" {
			t.Fatalf("wrong parse: %+v", v)
		}
		t.Logf("name=%s english=%s year=%s ext=%s", v.Name, v.EnName, v.Year, v.Ext)
	}
}

func TestOrganizeOakStreetTransientRecovery(t *testing.T) {
	for _, failure := range []string{"EOF", "truncated", "503"} {
		t.Run(failure, func(t *testing.T) {
			searches, details := 0, 0
			c := &organizeTMDBClient{baseURL: "https://" + failure + ".fixture/3", apiKey: "fixture", language: "zh-CN"}
			c.httpClient = &http.Client{Transport: oakStreetTransport(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/search/") {
					searches++
					if r.URL.Query().Get("query") != "逃出绝命街" {
						t.Errorf("network fault switched title: %q", r.URL.Query().Get("query"))
					}
					if searches == 1 {
						switch failure {
						case "EOF":
							return nil, io.EOF
						case "truncated":
							return oakStreetResponse(200, `{"results":[`), nil
						default:
							return oakStreetResponse(503, "busy"), nil
						}
					}
					return oakStreetResponse(200, `{"results":[`+oakStreetMovie+`]}`), nil
				}
				details++
				return oakStreetResponse(200, oakStreetMovie), nil
			})}
			info, err := c.recognize(context.Background(), newOrganizeVideoInfo(oakStreetRelease, 0, OrganizeConfigPayload{}))
			if err != nil || info.TMDBID != "1101383" || searches != 2 || details != 1 {
				t.Fatalf("id=%s searches=%d details=%d err=%v", info.TMDBID, searches, details, err)
			}
			t.Logf("same-title retry recovered: searches=%d details=%d id=%s", searches, details, info.TMDBID)
		})
	}
}

func TestOrganizeOakStreetNetworkFailureBudget(t *testing.T) {
	aiCalls, calls := 0, 0
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aiCalls++
		io.WriteString(w, `{"choices":[{"message":{"content":"{\"name\":\"逃出绝命街\",\"year\":\"2026\",\"type\":\"movie\",\"confidence\":0.99}"}}]}`)
	}))
	defer ai.Close()
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{MediaExts: "iso", GPTStatus: "assist_use", OpenAIBaseURL: ai.URL, OpenAIAPIKey: "fixture", OpenAIModel: "fixture", TMDBAPIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	rt.paths = core.Paths{ConfigDir: t.TempDir()}
	rt.tmdb = &organizeTMDBClient{baseURL: "https://tmdb.fixture/3", apiKey: "private-fixture-key", httpClient: &http.Client{Transport: oakStreetTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, io.EOF })}}
	_, err = rt.recognizeWithRetry(context.Background(), p115.Entry{ID: 439, Name: oakStreetRelease, Path: "/Flowpan/整理目录/" + oakStreetRelease})
	if err == nil {
		t.Fatal("expected network failure")
	}
	for _, bad := range []string{"private-fixture-key", "api_key=", "未命中", organizeRecognitionExhaustedPrefix} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("misclassified or leaked error contains %q", bad)
		}
	}
	if !errors.Is(err, io.EOF) || calls != 3 || aiCalls != 0 || len(rt.recognitionFailures) != 0 || len(rt.tmdbGroupFailures) != 0 {
		t.Errorf("requests=%d ai=%d exhausted=%d groups=%d preservesEOF=%v", calls, aiCalls, len(rt.recognitionFailures), len(rt.tmdbGroupFailures), errors.Is(err, io.EOF))
	}
	t.Logf("requests=%d ai=%d exhausted=%d groups=%d error=%v", calls, aiCalls, len(rt.recognitionFailures), len(rt.tmdbGroupFailures), err)
	// A later manual retry must recover in the same runtime, without a poisoned failure cache.
	rt.cfg.MovieDirRule = "{title} ({year})"
	rt.cfg.MovieFileRule = "{title}.{year}"
	rt.tmdb.httpClient.Transport = oakStreetTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/search/") {
			return oakStreetResponse(200, `{"results":[`+oakStreetMovie+`]}`), nil
		}
		return oakStreetResponse(200, oakStreetMovie), nil
	})
	media, recoveryErr := rt.recognizeWithRetry(context.Background(), p115.Entry{ID: 439, Name: oakStreetRelease, Path: "/Flowpan/整理目录/" + oakStreetRelease})
	if recoveryErr != nil || media.TMDBID != "1101383" {
		t.Errorf("recovery blocked: id=%s err=%v", media.TMDBID, recoveryErr)
	}
	t.Logf("same-runtime recovery id=%s err=%v", media.TMDBID, recoveryErr)
}

func TestOrganizeOakStreetNoMatchStillUsesEnglish(t *testing.T) {
	var queries []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/search/") {
			q := r.URL.Query().Get("query")
			queries = append(queries, q)
			if q == "逃出绝命街" {
				io.WriteString(w, `{"results":[]}`)
			} else {
				io.WriteString(w, `{"results":[`+oakStreetMovie+`]}`)
			}
			return
		}
		io.WriteString(w, oakStreetMovie)
	}))
	defer s.Close()
	c := &organizeTMDBClient{baseURL: s.URL, apiKey: "fixture", httpClient: s.Client()}
	info, err := c.recognize(context.Background(), newOrganizeVideoInfo(oakStreetRelease, 0, OrganizeConfigPayload{}))
	if err != nil || info.TMDBID != "1101383" || len(queries) != 2 || queries[0] != "逃出绝命街" || queries[1] != "The End of Oak Street" {
		t.Fatalf("info=%+v queries=%v err=%v", info, queries, err)
	}
	t.Logf("real no-match fallback: %q", queries)
}

func TestOrganizeOakStreetRequestLimits(t *testing.T) {
	for _, status := range []int{401, 403, 429, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			c := &organizeTMDBClient{baseURL: "https://status.fixture/3", apiKey: "fixture", httpClient: &http.Client{Transport: oakStreetTransport(func(*http.Request) (*http.Response, error) { calls++; return oakStreetResponse(status, "error"), nil })}}
			_, err := c.recognize(context.Background(), newOrganizeVideoInfo(oakStreetRelease, 0, OrganizeConfigPayload{}))
			want := 1
			if status == 429 || status == 503 {
				want = 3
			}
			if err == nil || calls != want {
				t.Fatalf("status=%d calls=%d want=%d err=%v", status, calls, want, err)
			}
			t.Logf("status=%d requests=%d", status, calls)
		})
	}
	t.Run("cancel", func(t *testing.T) {
		calls := 0
		c := &organizeTMDBClient{baseURL: "https://cancel.fixture/3", apiKey: "fixture", httpClient: &http.Client{Transport: oakStreetTransport(func(*http.Request) (*http.Response, error) { calls++; return nil, io.EOF })}}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		var out any
		err := c.getJSON(ctx, "/search/movie", nil, &out)
		if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
			t.Fatalf("requests=%d err=%v", calls, err)
		}
	})
}
