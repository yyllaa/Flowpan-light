//go:build ignore

package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"time"
)

type apiResponse struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg,omitempty"`
}

type coreConfigData struct {
	Basic map[string]any `json:"basic"`
}

type storageResponse struct {
	Driver string          `json:"driver"`
	Result json.RawMessage `json:"result"`
}

type ensureResult struct {
	CID    int64  `json:"cid"`
	FileID int64  `json:"file_id"`
	ID     int64  `json:"id"`
	IDText string `json:"id_text,omitempty"`
}

type pageResult struct {
	Items []itemResult `json:"items"`
	Total int          `json:"total"`
}

type itemResult struct {
	FileID int64  `json:"file_id"`
	ID     int64  `json:"id"`
	Name   string `json:"name"`
}

type driverResult struct {
	Driver   string `json:"driver"`
	TestCID  int64  `json:"test_cid"`
	Created  string `json:"created"`
	Renamed  string `json:"renamed"`
	Target   string `json:"target"`
	CreateOK bool   `json:"create_ok"`
	RenameOK bool   `json:"rename_ok"`
	StarOK   bool   `json:"star_ok"`
	MoveOK   bool   `json:"move_ok"`
	CopyOK   bool   `json:"copy_ok"`
	DeleteOK bool   `json:"delete_ok"`
}

type tester struct {
	baseURL string
	token   string
	client  *http.Client
}

func main() {
	baseURL := flag.String("base", "http://192.168.9.16:8088", "Flowpan base URL")
	username := flag.String("username", "admin", "Flowpan username")
	password := flag.String("password", "", "Flowpan password")
	token := flag.String("token", "codex-ops-"+time.Now().Format("20060102150405"), "temporary external API token")
	driversRaw := flag.String("drivers", "open,cookie", "comma-separated drivers")
	flag.Parse()

	if strings.TrimSpace(*password) == "" {
		fatalf("password is required")
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		fatalf("cookie jar: %v", err)
	}
	t := &tester{
		baseURL: strings.TrimRight(*baseURL, "/"),
		token:   *token,
		client:  &http.Client{Jar: jar, Timeout: 30 * time.Second},
	}

	var original map[string]any
	configLoaded := false
	defer func() {
		if configLoaded {
			if err := t.saveConfig(original); err != nil {
				fmt.Fprintf(os.Stderr, "restore external api config failed: %v\n", err)
			}
		}
	}()

	if err := t.login(*username, *password); err != nil {
		fatalf("login: %v", err)
	}
	cfg, err := t.loadConfig()
	if err != nil {
		fatalf("load config: %v", err)
	}
	original = copyMap(cfg.Basic)
	configLoaded = true

	patched := copyMap(cfg.Basic)
	patched["EXTERNAL_API_ENABLED"] = true
	patched["EXTERNAL_API_TOKEN"] = *token
	patched["EXTERNAL_API_SCOPES"] = "read,write,delete"
	if err := t.saveConfig(patched); err != nil {
		fatalf("enable external api: %v", err)
	}

	results := make([]driverResult, 0, 2)
	for _, driver := range parseDrivers(*driversRaw) {
		result, err := t.testDriver(driver)
		if err != nil {
			fatalf("%s test failed: %v", driver, err)
		}
		results = append(results, result)
	}

	out := map[string]any{
		"ok":      true,
		"note":    "only touched temporary folders under /test; did not operate 影视资源",
		"results": results,
	}
	encoded, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(encoded))
}

func (t *tester) login(username string, password string) error {
	return t.request(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username,
		"password": password,
		"remember": false,
	}, nil)
}

func (t *tester) loadConfig() (coreConfigData, error) {
	var data coreConfigData
	if err := t.request(http.MethodGet, "/api/config/core", nil, &data); err != nil {
		return coreConfigData{}, err
	}
	return data, nil
}

func (t *tester) saveConfig(basic map[string]any) error {
	return t.request(http.MethodPost, "/api/config/core", map[string]any{"basic": basic}, nil)
}

func (t *tester) testDriver(driver string) (driverResult, error) {
	stamp := time.Now().Format("20060102150405")
	baseName := "flowpan-api-" + driver + "-" + stamp
	renamedName := baseName + "-renamed"
	targetName := baseName + "-target"
	cleanup := map[int64]bool{}
	defer func() {
		for id := range cleanup {
			_ = t.storageNoResult(driver, "delete", map[string]any{"ids": []int64{id}})
		}
	}()

	testCID, err := t.ensureDir(driver, 0, "test")
	if err != nil {
		return driverResult{}, err
	}

	workID, err := t.ensureDir(driver, testCID, baseName)
	if err != nil {
		return driverResult{}, err
	}
	cleanup[workID] = true

	if err := t.storageNoResult(driver, "rename", map[string]any{"file_id": workID, "name": renamedName}); err != nil {
		return driverResult{}, err
	}
	renamed, err := t.waitItem(driver, testCID, renamedName)
	if err != nil {
		return driverResult{}, err
	}
	workID = itemID(renamed)
	cleanup[workID] = true

	if err := t.storageNoResult(driver, "star", map[string]any{"ids": []int64{workID}, "starred": true}); err != nil {
		return driverResult{}, err
	}
	if err := t.storageNoResult(driver, "star", map[string]any{"ids": []int64{workID}, "starred": false}); err != nil {
		return driverResult{}, err
	}

	targetID, err := t.ensureDir(driver, testCID, targetName)
	if err != nil {
		return driverResult{}, err
	}
	cleanup[targetID] = true

	if err := t.storageNoResult(driver, "move", map[string]any{"ids": []int64{workID}, "parent_id": targetID}); err != nil {
		return driverResult{}, err
	}
	moved, err := t.waitItem(driver, targetID, renamedName)
	if err != nil {
		return driverResult{}, err
	}
	movedID := itemID(moved)

	if err := t.storageNoResult(driver, "copy", map[string]any{"ids": []int64{movedID}, "parent_id": testCID}); err != nil {
		return driverResult{}, err
	}
	copied, err := t.waitItem(driver, testCID, renamedName)
	if err != nil {
		return driverResult{}, err
	}
	copiedID := itemID(copied)
	cleanup[copiedID] = true

	if err := t.storageNoResult(driver, "delete", map[string]any{"ids": []int64{copiedID}}); err != nil {
		return driverResult{}, err
	}
	delete(cleanup, copiedID)

	if err := t.storageNoResult(driver, "delete", map[string]any{"ids": []int64{targetID}}); err != nil {
		return driverResult{}, err
	}
	delete(cleanup, targetID)
	delete(cleanup, workID)
	delete(cleanup, movedID)

	return driverResult{
		Driver:   driver,
		TestCID:  testCID,
		Created:  baseName,
		Renamed:  renamedName,
		Target:   targetName,
		CreateOK: true,
		RenameOK: true,
		StarOK:   true,
		MoveOK:   true,
		CopyOK:   true,
		DeleteOK: true,
	}, nil
}

func (t *tester) ensureDir(driver string, parentID int64, name string) (int64, error) {
	var result ensureResult
	if err := t.storage(driver, "dir/ensure", map[string]any{"cid": parentID, "path": name}, &result); err != nil {
		return 0, err
	}
	return ensureID(result)
}

func (t *tester) waitItem(driver string, parentID int64, name string) (itemResult, error) {
	var lastTotal int
	for i := 0; i < 12; i++ {
		page, err := t.listPage(driver, parentID)
		if err != nil {
			return itemResult{}, err
		}
		lastTotal = page.Total
		for _, item := range page.Items {
			if item.Name == name {
				return item, nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return itemResult{}, fmt.Errorf("item not found parent=%d name=%s total=%d", parentID, name, lastTotal)
}

func (t *tester) listPage(driver string, parentID int64) (pageResult, error) {
	var page pageResult
	err := t.storage(driver, "dir/list-page", map[string]any{
		"cid":      parentID,
		"offset":   0,
		"limit":    100,
		"show_dir": true,
	}, &page)
	return page, err
}

func (t *tester) storageNoResult(driver string, action string, body any) error {
	return t.storage(driver, action, body, nil)
}

func (t *tester) storage(driver string, action string, body any, out any) error {
	var data storageResponse
	if err := t.request(http.MethodPost, "/api/v1/storage/115/"+driver+"/"+action, body, &data); err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(data.Result, out); err != nil {
			return fmt.Errorf("decode result: %w", err)
		}
	}
	return nil
}

func (t *tester) request(method string, path string, body any, dataOut any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, t.baseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if strings.HasPrefix(path, "/api/v1/storage/115/") {
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var wrapper apiResponse
	if err := json.Unmarshal(respBody, &wrapper); err != nil {
		return err
	}
	if wrapper.Code != 200 {
		return fmt.Errorf("code=%d msg=%s", wrapper.Code, wrapper.Msg)
	}
	if dataOut != nil && len(wrapper.Data) > 0 {
		if err := json.Unmarshal(wrapper.Data, dataOut); err != nil {
			return fmt.Errorf("decode data: %w", err)
		}
	}
	return nil
}

func ensureID(result ensureResult) (int64, error) {
	switch {
	case result.CID > 0:
		return result.CID, nil
	case result.FileID > 0:
		return result.FileID, nil
	case result.ID > 0:
		return result.ID, nil
	default:
		return 0, fmt.Errorf("missing id in result: %+v", result)
	}
}

func itemID(item itemResult) int64 {
	if item.FileID > 0 {
		return item.FileID
	}
	return item.ID
}

func copyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func parseDrivers(raw string) []string {
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		driver := strings.ToLower(strings.TrimSpace(part))
		if driver == "" || seen[driver] {
			continue
		}
		seen[driver] = true
		out = append(out, driver)
	}
	return out
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
