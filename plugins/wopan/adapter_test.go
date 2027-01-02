package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopan"
	"flowpan/plugins/storage/wopan/internal/wopanfixture"
)

func TestWopanQRCodeOnlyContract(t *testing.T) {
	data, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version    string `json:"version"`
		Definition struct {
			Version string                      `json:"version"`
			Network *pluginapi.NetworkPolicy    `json:"network"`
			Storage pluginapi.StorageDefinition `json:"storage"`
		} `json:"definition"`
	}
	if err = json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	s := manifest.Definition.Storage
	if manifest.Version == "" || manifest.Definition.Version != manifest.Version || manifest.Definition.Network == nil || manifest.Definition.Network.Proxy != pluginapi.ProxyDirect || len(s.LoginMethods) != 1 || s.LoginMethods[0] != "qrcode" || len(s.Fields) != 0 {
		t.Fatalf("QR-only package contract changed: %+v", manifest)
	}
}

func TestWopanDirectoryChain(t *testing.T) {
	library := objectRef{ID: "library", Parent: "0", Dir: true, Ancestors: []string{"0"}}
	season := objectRef{ID: "season", Parent: "library", Dir: true, Ancestors: []string{"0", "library"}}
	want := [][]string{{rootID}, {encodeRef(library), marshalRef(library)}, {encodeRef(season), marshalRef(season)}}
	for i, level := range want {
		for _, id := range level {
			call := &pluginapi.StorageCall{Operation: "directory_chain", Params: pluginapi.StorageParams{ID: id}}
			result, err := execute(t.Context(), call, nil)
			if err != nil || result.Failed || !reflect.DeepEqual(result.Data["storage"], want[:i+1]) {
				t.Fatalf("level %d: result=%+v err=%v", i, result, err)
			}
		}
	}
	for _, ref := range []objectRef{
		{ID: "file", Parent: "0", Ancestors: []string{"0"}},
		{ID: "dir", Parent: "0", Dir: true, FID: "unknown", Ancestors: []string{"0"}},
		{ID: "dir", Parent: "dir", Dir: true, Ancestors: []string{"0", "dir"}},
		{ID: "dir", Parent: "a", Dir: true, Ancestors: []string{"0", "a", "a"}},
		{ID: "dir", Parent: "b", Dir: true, Ancestors: []string{"0", "", "b"}},
		{ID: "dir", Parent: "b", Dir: true, Ancestors: []string{"0", "a"}},
	} {
		if got, err := directoryChain(marshalRef(ref)); err == nil || got != nil {
			t.Fatalf("accepted invalid chain: %+v", ref)
		}
	}
}

func TestWopanStatManyGroupsPagesAndPreservesOrder(t *testing.T) {
	server := wopanfixture.New()
	defer server.Close()
	items := make([]wopanfixture.File, 501)
	for i := range items {
		items[i] = wopanfixture.File{ID: fmt.Sprint(i + 1), Name: fmt.Sprintf("第%d集", i+1), Type: 1, Size: int64(i + 1)}
	}
	server.Files["a:0"] = append(items, wopanfixture.File{ID: "sub", Name: "目录", Type: 0})
	server.Files["a:sub"] = []wopanfixture.File{{ID: "1", Name: "另一目录", Type: 1}}
	ids := []string{
		mutationRef("501", "0", false, "0"), mutationRef("1", "sub", false, "0", "sub"),
		rootID, mutationRef("1", "0", false, "0"), mutationRef("sub", "0", true, "0"),
	}
	for len(ids) < 100 {
		ids = append(ids, ids[0])
	}
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "refresh-a", UID: "uid-a"})
	call := &pluginapi.StorageCall{Account: "fixture", Operation: "stat_many", Credentials: creds,
		Params: pluginapi.StorageParams{IDs: ids, RelayReadOnly: true}}
	res, err := execute(t.Context(), call, server.Client())
	if err != nil || res.Failed || server.Count("QueryAllFiles") != 3 || server.Count("AppRefreshToken") != 0 {
		t.Fatalf("batch=%+v err=%v listings=%d", res, err, server.Count("QueryAllFiles"))
	}
	page := res.Data["storage"].(pluginapi.StoragePage)
	if len(page.Items) != len(ids) || page.HasMore || page.Total != len(ids) {
		t.Fatalf("incomplete batch: %+v", page)
	}
	for i, name := range []string{"第501集", "另一目录", "联通云盘", "第1集", "目录"} {
		if page.Items[i].ID != ids[i] || page.Items[i].Name != name {
			t.Fatalf("entry %d: %+v", i, page.Items[i])
		}
	}
	if page.Items[1].ParentID != ids[4] || !reflect.DeepEqual(page.Items[0], page.Items[99]) {
		t.Fatal("lost parent or duplicate ID")
	}
	if err := server.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestWopanStatManyRejectsMissingOrInvalidBatch(t *testing.T) {
	server := wopanfixture.New()
	defer server.Close()
	server.Files["a:0"] = []wopanfixture.File{{ID: "media-a", FID: "current", Name: "文件", Type: 1}}
	first := mutationRef("media-a", "0", false, "0")
	stale := encodeRef(objectRef{ID: "media-a", FID: "old", Parent: "0", Ancestors: []string{"0"}})
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = rootID
	}
	for _, p := range []pluginapi.StorageParams{
		{RelayReadOnly: true},
		{RelayReadOnly: true, IDs: tooMany},
		{RelayReadOnly: true, IDs: []string{first}, Upload: &pluginapi.StorageUpload{}},
	} {
		a := adapter{call: &pluginapi.StorageCall{Operation: "stat_many", Params: p}}
		if _, err := a.dispatch(t.Context()); err == nil || err.Error() != "联通云盘核验请求无效" {
			t.Fatalf("invalid read-only batch reached provider: %v", err)
		}
	}
	for _, ids := range [][]string{
		nil, tooMany, {first, "invalid"},
		{first, stale},
		{first, mutationRef("missing", "0", false, "0")},
		{first, mutationRef("media-a", "0", true, "0")},
	} {
		res := mutationCall(t, server, t.Context(), "stat_many", ids, "")
		if !res.Failed || len(res.Data["storage"].(pluginapi.StoragePage).Items) != 0 {
			t.Fatalf("returned partial batch for %v: %+v", ids, res)
		}
	}
	if server.Count("QueryAllFiles") != 3 {
		t.Fatalf("invalid batches reached provider: %d", server.Count("QueryAllFiles"))
	}
}

func TestWopanRejectsManualLogin(t *testing.T) {
	for _, method := range []string{"token", "credentials", "cookie", ""} {
		call := &pluginapi.StorageCall{Account: "fixture", Operation: "login.begin", Params: pluginapi.StorageParams{Method: method}}
		result, err := execute(context.Background(), call, nil)
		if err != nil || !result.Failed || result.Message != "联通云盘登录方式无效" {
			t.Fatalf("manual login accepted %q: %+v %v", method, result, err)
		}
	}
	a, err := newAdapter(&pluginapi.StorageCall{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.ready(context.Background()); err == nil || err.Error() != "请扫码登录联通云盘" {
		t.Fatal("missing credential message", err)
	}
}

func TestOpaqueDirectoryRoundTrip(t *testing.T) {
	p := objectRef{ID: "0", Dir: true}
	for i := 0; i < 20; i++ {
		e := entry(wopan.Entry{ID: string(rune('a'+i)) + "+/=", Name: "目录", IsDir: true}, p)
		if e.ParentID != encodeRef(p) {
			t.Fatal("parent reference changed", i)
		}
		var err error
		p, err = decodeRef(e.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{"", "0", "/", "wo1:not-base64", "wo1:e30"} {
		if _, err := decodeRef(s); err == nil {
			t.Fatal("invalid reference accepted", s)
		}
	}
}

func TestWopanDirectoryRefs(t *testing.T) {
	parent := objectRef{ID: "library", FID: "0", Dir: true, Parent: "0", Ancestors: []string{"0"}}
	folder := wopan.Entry{ID: "show", IsDir: true, Name: "儿童剧集"}
	created := entry(folder, parent)
	folder.FID = "0"
	listed := entry(folder, parent)
	if created.ID != listed.ID || listed.ParentID != encodeRef(parent) {
		t.Fatalf("created=%+v listed=%+v", created, listed)
	}
	child, err := decodeRef(created.ID)
	if err != nil || child.FID != "0" {
		t.Fatalf("directory ref=%+v err=%v", child, err)
	}
	child.FID = ""
	legacyID := marshalRef(child)
	restored := statEntry(folder, child, legacyID)
	if restored.ID != legacyID || restored.ParentID != listed.ParentID {
		t.Fatalf("legacy stat=%+v", restored)
	}
	video := entry(wopan.Entry{ID: "file", FID: "fid+/=", Name: "movie.mkv"}, child)
	decoded, err := decodeRef(video.ID)
	if err != nil || decoded.FID != "fid+/=" || video.ParentID != legacyID {
		t.Fatalf("file=%+v legacy=%q err=%v", decoded, video.ParentID, err)
	}
	if actual := statEntry(wopan.Entry{ID: "file", FID: "fid+/="}, decoded, video.ID); actual.ParentID != listed.ID || actual.ID != video.ID {
		t.Fatalf("file stat=%+v", actual)
	}
}

func TestRotatedTokensSurviveBlankSettingsAndOldSeed(t *testing.T) {
	c := &pluginapi.StorageCall{Account: "fixture", Operation: "configure", Settings: map[string]any{"access_token": "1111111111111111-old", "refresh_token": "old-refresh"}}
	oldSeed := seed(c)
	c.Credentials, _ = json.Marshal(credentials{Access: "2222222222222222-new", Refresh: "new-refresh", UID: "stable-user", Seed: oldSeed})
	a, err := newAdapter(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token, _ := a.client.Tokens(); token != "2222222222222222-new" {
		t.Fatal("saved settings reverted the rotated token")
	}
	c.Settings = map[string]any{}
	a, err = newAdapter(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token, _ := a.client.Tokens(); token != "2222222222222222-new" {
		t.Fatal("blank settings discarded credentials")
	}
}

func TestWritePacingHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitWrite(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
