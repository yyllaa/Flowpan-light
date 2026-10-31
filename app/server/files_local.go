package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

// Local paths belong to the service host/container, never the browser's PC.
// A task pins its selected root and account. No source is moved or removed.
type fileLocalEntry struct {
	SHA1     string `json:"sha1,omitempty"`
	Relative string `json:"relative"`
	ID       string `json:"id,omitempty"`
	Pickcode string `json:"pickcode,omitempty"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"`
	Dir      bool   `json:"dir,omitempty"`
	Phase    string `json:"phase"`
}
type fileLocalTask struct {
	Move      bool             `json:"move,omitempty"`
	ID        string           `json:"id"`
	Account   string           `json:"account"`
	Scope     string           `json:"scope"`
	Direction string           `json:"direction"`
	Root      string           `json:"root"`
	Target    string           `json:"target,omitempty"`
	Parent    string           `json:"parent"`
	Paths     []string         `json:"paths,omitempty"`
	IDs       []string         `json:"ids,omitempty"`
	Name      string           `json:"name"`
	Phase     string           `json:"phase"`
	Error     string           `json:"error,omitempty"`
	Size      int64            `json:"size"`
	Uploaded  int64            `json:"uploaded"`
	Created   int64            `json:"created"`
	Entries   []fileLocalEntry `json:"entries,omitempty"`
}

var fileTransferBearer = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]+=*`)
var fileTransferCookie = regexp.MustCompile(`(?i)\b(UID|CID|SEID|KID)\s*=\s*[^;\s"']+`)
var fileTransferSecret = regexp.MustCompile(`(?i)((?:access[_-]?token|refresh[_-]?token|security[_-]?token|authorization|cookie|userkey|user_key|accesskeysecret|signature|callback_var|callback)["']?\s*[:=]\s*["']?)[^\s,;"'<>]+`)
var fileTransferURL = regexp.MustCompile(`https?://[^\s"<>]+`)

func fileTransferError(err error) string {
	if err == nil {
		return ""
	}
	text := fileTransferURL.ReplaceAllString(redactRuntimeLogSecrets(err.Error()), "[远端地址]")
	text = fileTransferBearer.ReplaceAllString(text, "Bearer [已隐藏]")
	text = fileTransferSecret.ReplaceAllString(text, "${1}[已隐藏]")
	text = fileTransferCookie.ReplaceAllString(text, "${1}=[已隐藏]")
	if len([]rune(text)) > 500 {
		text = string([]rune(text)[:500])
	}
	return text
}
func (s *server) fileLocalDir() string {
	return filepath.Join(s.paths.ConfigDir, "files", "local-tasks")
}
func (s *server) saveLocalTask(t fileLocalTask) error {
	if !validFileTaskID(t.ID) {
		return errors.New("任务 ID 错误")
	}
	if e := os.MkdirAll(s.fileLocalDir(), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(t)
	if e != nil {
		return e
	}
	p := filepath.Join(s.fileLocalDir(), t.ID+".json")
	if e = os.WriteFile(p+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(p+".tmp", p)
}
func (s *server) readLocalTasks() []fileLocalTask {
	entries, _ := os.ReadDir(s.fileLocalDir())
	out := []fileLocalTask{}
	for _, en := range entries {
		if !strings.HasSuffix(en.Name(), ".json") {
			continue
		}
		var t fileLocalTask
		b, e := os.ReadFile(filepath.Join(s.fileLocalDir(), en.Name()))
		if e == nil && json.Unmarshal(b, &t) == nil && validFileTaskID(t.ID) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

// Reject symlinks, traversal, special files and a replaced root on every access.
func fileLocalPath(root, rel string) (string, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return "", errors.New("本机目录错误")
	}
	resolved, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	if resolved != root {
		return "", errors.New("本机目录包含链接")
	}
	st, e := os.Stat(root)
	if e != nil || !st.IsDir() {
		return "", errors.New("本机目录不存在")
	}
	if rel == "" {
		return root, nil
	}
	if filepath.IsAbs(rel) || strings.Contains(rel, "\\") || strings.Contains(rel, ":") {
		return "", errors.New("本机相对路径错误")
	}
	parts := strings.Split(rel, "/")
	if len(parts) > 32 {
		return "", errors.New("目录层级超过 32 层")
	}
	p := root
	for _, part := range parts {
		if !service.ValidFileBrowserName(part) {
			return "", errors.New("本机相对路径错误")
		}
		p = filepath.Join(p, part)
		st, e = os.Lstat(p)
		if e == nil && (st.Mode()&os.ModeSymlink != 0 || (!st.IsDir() && !st.Mode().IsRegular())) {
			return "", errors.New("跳过链接与特殊文件")
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
	}
	return p, nil
}
func (s *server) handleFilesLocalTasks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	f, e := s.flowpanService()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	s.files.taskMu.Lock()
	defer s.files.taskMu.Unlock()
	tasks := s.readLocalTasks()
	if r.Method == http.MethodGet {
		out := []map[string]any{}
		for i := len(tasks) - 1; i >= 0; i-- {
			t := tasks[i]
			if t.Direction == "local-copy" || t.Direction == "local-move" {
				out = append(out, map[string]any{"id": t.ID, "account": "本机", "name": t.Name, "direction": t.Direction, "move": t.Move, "phase": t.Phase, "error": t.Error, "size": t.Size, "uploaded": t.Uploaded, "root": t.Root, "target": t.Target})
				continue
			}
			a, e := f.FileAccount(t.Account)
			if e == nil && a.Scope == t.Scope {
				out = append(out, map[string]any{"id": t.ID, "account": a.Name, "name": t.Name, "direction": t.Direction, "move": t.Move, "phase": t.Phase, "error": t.Error, "size": t.Size, "uploaded": t.Uploaded, "count": len(t.Entries), "root": t.Root})
			}
		}
		writeAPIOK(w, out)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in fileLocalTask
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	a, e := f.FileAccount(in.Account)
	if e != nil || a.Scope != in.Scope {
		writeAPIBadRequest(w, "账号已变化，请重新选择")
		return
	}
	if !validFileTaskID(in.ID) || (in.Direction != "to-cloud" && in.Direction != "to-local") || len(in.Paths) > 100 || len(in.IDs) > 100 {
		writeAPIBadRequest(w, "本机传输参数错误")
		return
	}
	if _, e = fileID(in.Parent, true); e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	if !filepath.IsAbs(in.Root) {
		writeAPIBadRequest(w, "请选择本机绝对路径")
		return
	}
	root, e := filepath.Abs(in.Root)
	if e == nil {
		root, e = filepath.EvalSymlinks(root)
	}
	if e == nil {
		_, e = fileLocalPath(root, "")
	}
	if e != nil {
		writeAPIBadRequest(w, "请选择有效的本机映射目录")
		return
	}
	if (in.Direction == "to-cloud" && len(in.Paths) == 0) || (in.Direction == "to-local" && len(in.IDs) == 0) {
		writeAPIBadRequest(w, "请选择复制项目")
		return
	}
	for _, rel := range in.Paths {
		if _, e = fileLocalPath(root, rel); e != nil || rel == "" {
			writeAPIBadRequest(w, "本机项目路径错误")
			return
		}
	}
	for _, id := range in.IDs {
		if _, e = fileID(id, false); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
	}
	for _, t := range tasks {
		if t.ID == in.ID {
			if t.Move != in.Move || t.Account != a.ID || t.Scope != a.Scope || t.Root != root || t.Direction != in.Direction || t.Parent != in.Parent || strings.Join(t.Paths, "\x00") != strings.Join(in.Paths, "\x00") || strings.Join(t.IDs, ",") != strings.Join(in.IDs, ",") {
				writeAPIBadRequest(w, "任务 ID 已使用")
				return
			}
			writeAPIOK(w, map[string]any{"id": t.ID, "phase": t.Phase})
			return
		}
	}
	if len(tasks) >= 200 {
		writeAPIBadRequest(w, "本机传输任务记录已满")
		return
	}
	t := fileLocalTask{Move: in.Move, ID: in.ID, Account: a.ID, Scope: a.Scope, Direction: in.Direction, Root: root, Parent: in.Parent, Paths: in.Paths, IDs: in.IDs, Phase: "queued", Created: time.Now().UnixNano()}
	t.Name = fmt.Sprintf("%d 项", len(t.IDs))
	if t.Direction == "to-cloud" {
		t.Name = filepath.Base(t.Paths[0])
		if len(t.Paths) > 1 {
			t.Name += fmt.Sprintf(" 等 %d 项", len(t.Paths))
		}
	}
	if e = s.saveLocalTask(t); e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	s.wakeFileTasks()
	writeAPIOK(w, map[string]any{"id": t.ID, "phase": t.Phase})
}
func planLocalUpload(ctx context.Context, t *fileLocalTask) error {
	seen := map[string]bool{}
	for _, rel := range t.Paths {
		p, e := fileLocalPath(t.Root, rel)
		if e != nil {
			return e
		}
		e = filepath.WalkDir(p, func(path string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			relative, e := filepath.Rel(t.Root, path)
			if e != nil {
				return e
			}
			relative = filepath.ToSlash(relative)
			if seen[relative] {
				return nil
			}
			seen[relative] = true
			if len(t.Entries) >= 10000 {
				return errors.New("单次任务最多 10000 项")
			}
			if _, e = fileLocalPath(t.Root, relative); e != nil {
				return e
			}
			st, e := d.Info()
			if e != nil {
				return e
			}
			t.Entries = append(t.Entries, fileLocalEntry{Relative: relative, Size: st.Size(), Modified: st.ModTime().UnixNano(), Dir: d.IsDir(), Phase: "queued"})
			if !d.IsDir() {
				t.Size += st.Size()
			}
			return nil
		})
		if e != nil {
			return e
		}
	}
	return nil
}

type localTransferAccount interface {
	Current() bool
	List(context.Context, int64, int, int, string, bool, string) (service.MP115StoragePageResult, error)
	Download(context.Context, string, string) (service.MP115OpenDownloadURLResult, error)
	Upload(context.Context, p115.CookieUploadOptions) error
	Mkdir(context.Context, int64, string) (int64, error)
}

func planCloudDownload(ctx context.Context, t *fileLocalTask, a localTransferAccount) error {
	selected := map[string]bool{}
	for _, id := range t.IDs {
		selected[id] = true
	}
	var walk func(int64, string, bool) error
	walk = func(cid int64, prefix string, top bool) error {
		for off := 0; ; {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !a.Current() {
				return errors.New("账号已变化")
			}
			page, e := a.List(ctx, cid, off, 100, "file_name", true, "")
			if e != nil {
				return e
			}
			if len(page.Items) == 0 {
				if off < page.Total {
					return errors.New("目录列表不完整")
				}
				break
			}
			for _, it := range page.Items {
				if top && !selected[it.FileIDText] {
					continue
				}
				if !service.ValidFileBrowserName(it.Name) || it.Size < 0 {
					return errors.New("云盘文件名不适用于本机")
				}
				rel := it.Name
				if prefix != "" {
					rel = prefix + "/" + rel
				}
				if _, e = fileLocalPath(t.Root, rel); e != nil {
					return e
				}
				if len(t.Entries) >= 10000 {
					return errors.New("单次任务最多 10000 项")
				}
				t.Entries = append(t.Entries, fileLocalEntry{Relative: rel, ID: it.FileIDText, SHA1: strings.ToUpper(it.SHA1), Pickcode: it.Pickcode, Size: it.Size, Dir: it.Type == "dir", Phase: "queued"})
				if top {
					delete(selected, it.FileIDText)
				}
				if it.Type == "dir" {
					id, e := fileID(it.FileIDText, false)
					if e != nil {
						return e
					}
					if e = walk(id, rel, false); e != nil {
						return e
					}
				} else {
					t.Size += it.Size
				}
			}
			off += len(page.Items)
			if off >= page.Total || (top && len(selected) == 0) {
				break
			}
		}
		return nil
	}
	parent, _ := fileID(t.Parent, true)
	if e := walk(parent, "", true); e != nil {
		return e
	}
	if len(selected) > 0 {
		return errors.New("所选项目已变化，请刷新后重选")
	}
	if len(t.Entries) > 0 {
		t.Name = t.Entries[0].Relative
		if len(t.IDs) > 1 {
			t.Name += fmt.Sprintf(" 等 %d 项", len(t.IDs))
		}
	}
	return nil
}
func (s *server) runLocalTask(ctx context.Context, t fileLocalTask) {
	if t.Direction == "local-copy" || t.Direction == "local-move" {
		s.executeLocalManage(ctx, t)
		return
	}
	f, e := s.flowpanService()
	if e != nil {
		return
	}
	a, e := f.FileAccount(t.Account)
	if e != nil || a.Scope != t.Scope {
		t.Phase = "failed"
		t.Error = "账号已变化，任务已停止"
		_ = s.saveLocalTask(t)
		return
	}
	a, e = a.BackgroundCopy()
	if e != nil {
		t.Phase = "failed"
		t.Error = fileTransferError(e)
		_ = s.saveLocalTask(t)
		return
	}
	s.executeLocalTask(ctx, t, a)
}
func (s *server) executeLocalTask(ctx context.Context, t fileLocalTask, a localTransferAccount) {
	fail := func(e error) { t.Phase = "failed"; t.Error = fileTransferError(e); _ = s.saveLocalTask(t) }
	if _, e := fileLocalPath(t.Root, ""); e != nil {
		fail(e)
		return
	}
	if len(t.Entries) == 0 {
		t.Phase = "planning"
		if s.saveLocalTask(t) != nil {
			return
		}
		var e error
		if t.Direction == "to-cloud" {
			e = planLocalUpload(ctx, &t)
		} else {
			e = planCloudDownload(ctx, &t, a)
		}
		if e != nil {
			fail(e)
			return
		}
		if t.Move {
			if t.Direction == "to-cloud" {
				cloud, ok := a.(fileMoveAccount)
				if !ok {
					fail(errors.New("移动核验未就绪，来源保留"))
					return
				}
				parent, _ := fileID(t.Parent, true)
				existing, err := listMoveDir(ctx, cloud, parent)
				if err != nil {
					fail(err)
					return
				}
				for _, item := range existing {
					for _, name := range t.Paths {
						if item.Name == name {
							fail(errors.New("目标已存在同名项目，未执行跨盘移动"))
							return
						}
					}
				}
			}
			if e = prepareLocalMove(ctx, &t); e != nil {
				fail(e)
				return
			}
		}
		t.Phase = "queued"
		if s.saveLocalTask(t) != nil {
			return
		}
	}
	parents := map[string]int64{"": 0}
	parents[""], _ = fileID(t.Parent, true)
	t.Uploaded = 0
	for _, en := range t.Entries {
		if en.Phase == "complete" {
			if !en.Dir {
				t.Uploaded += en.Size
			}
			if t.Direction == "to-cloud" && en.Dir {
				parents[en.Relative], _ = fileID(en.ID, false)
			}
		}
	}
	for i := range t.Entries {
		en := &t.Entries[i]
		if en.Phase == "complete" {
			continue
		}
		if !a.Current() {
			fail(errors.New("账号已变化，任务已停止"))
			return
		}
		if e := ctx.Err(); e != nil {
			fail(e)
			return
		}
		path, e := fileLocalPath(t.Root, en.Relative)
		if e != nil {
			fail(e)
			return
		}
		if t.Direction == "to-local" {
			if _, e = os.Lstat(path); e == nil {
				fail(errors.New("本机目标已存在，未覆盖"))
				return
			} else if !os.IsNotExist(e) {
				fail(e)
				return
			}
		}
		en.Phase = "pending"
		t.Phase = "pending"
		if s.saveLocalTask(t) != nil {
			return
		}
		base := t.Uploaded
		last := time.Time{}
		progress := func(n, total int64) {
			t.Uploaded = base + n
			if time.Since(last) > time.Second || n == total {
				_ = s.saveLocalTask(t)
				last = time.Now()
			}
		}
		if t.Direction == "to-cloud" {
			st, se := os.Stat(path)
			if se != nil {
				fail(se)
				return
			}
			if st.ModTime().UnixNano() != en.Modified || (!en.Dir && st.Size() != en.Size) {
				fail(errors.New("本机源文件已变化，未继续复制"))
				return
			}
			parentRel := filepath.ToSlash(filepath.Dir(en.Relative))
			if parentRel == "." {
				parentRel = ""
			}
			parent, ok := parents[parentRel]
			if !ok {
				fail(errors.New("上传目录基线缺失"))
				return
			}
			if en.Dir {
				var id int64
				id, e = a.Mkdir(ctx, parent, filepath.Base(path))
				if e == nil {
					en.ID = fmt.Sprint(id)
					parents[en.Relative] = id
				}
			} else {
				e = a.Upload(ctx, p115.CookieUploadOptions{LocalPath: path, Name: filepath.Base(path), Size: en.Size, TargetCID: parent, Progress: progress})
			}
		} else if en.Dir {
			if _, se := os.Lstat(path); se == nil {
				e = errors.New("本机目标已存在，未覆盖")
			} else if !os.IsNotExist(se) {
				e = se
			} else {
				e = os.Mkdir(path, 0755)
			}
		} else {
			const ua = "Flowpan-LocalCopy/1.0"
			var direct service.MP115OpenDownloadURLResult
			direct, e = a.Download(ctx, en.Pickcode, ua)
			if e == nil {
				e = downloadLocalFile(ctx, http.DefaultClient, direct.URL, ua, path, en.Size, progress)
			}
		}
		if e != nil {
			fail(e)
			return
		}
		en.Phase = "complete"
		if !en.Dir {
			t.Uploaded = base + en.Size
		}
		if s.saveLocalTask(t) != nil {
			return
		}
	}
	if t.Move {
		if e := s.finishLocalMove(ctx, &t, a); e != nil {
			t.Phase = "check"
			t.Error = "目标复制已完成，来源待核验：" + fileTransferError(e)
			_ = s.saveLocalTask(t)
			return
		}
	}
	t.Phase = "complete"
	t.Error = ""
	t.Uploaded = t.Size
	_ = s.saveLocalTask(t)
	s.files.invalidate(t.Parent)
}
func downloadLocalFile(ctx context.Context, c *http.Client, source, ua, target string, size int64, progress func(int64, int64)) error {
	if _, e := os.Lstat(target); e == nil {
		return errors.New("本机目标已存在，未覆盖")
	} else if !os.IsNotExist(e) {
		return e
	}
	// A same-directory temporary file plus an exclusive final reservation never
	// truncates a pre-existing user file. The temporary payload is removed on error.
	tmp, e := os.CreateTemp(filepath.Dir(target), ".flowpan-copy-*.part")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if e != nil {
		return e
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := c.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return errors.New("下载长度与文件信息不一致")
	}
	buf := make([]byte, 256<<10)
	var n int64
	for {
		nr, re := resp.Body.Read(buf)
		if nr > 0 {
			n += int64(nr)
			if n > size {
				return errors.New("下载内容超过文件大小")
			}
			if _, e = tmp.Write(buf[:nr]); e != nil {
				return e
			}
			if progress != nil {
				progress(n, size)
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	if n != size {
		return errors.New("下载未完成，字节数不一致")
	}
	if e = tmp.Sync(); e != nil {
		return e
	}
	if e = tmp.Close(); e != nil {
		return e
	}
	// Hard-link publication is atomic and fails when the destination exists.
	return os.Link(tmp.Name(), target)
}
