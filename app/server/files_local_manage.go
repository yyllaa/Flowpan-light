package server

import (
	"context"
	"errors"
	"flowpan/app/service"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fileLocalAction struct {
	ID     string   `json:"id"`
	Action string   `json:"action"`
	Root   string   `json:"root"`
	Paths  []string `json:"paths"`
	Target string   `json:"target"`
	Name   string   `json:"name"`
}

func localManageRoot(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("请选择本机目录")
	}
	root, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	_, err = fileLocalPath(root, "")
	return root, err
}
func validateLocalSelection(root string, paths []string) error {
	if len(paths) == 0 || len(paths) > 100 {
		return errors.New("请选择 1 至 100 项")
	}
	seen := map[string]bool{}
	for _, name := range paths {
		if !service.ValidFileBrowserName(name) || seen[name] {
			return errors.New("本机项目名称错误")
		}
		seen[name] = true
		p, e := fileLocalPath(root, name)
		if e != nil {
			return e
		}
		if _, e = os.Lstat(p); e != nil {
			return e
		}
	}
	return nil
}
func validateLocalDestination(root, target string, paths []string) error {
	if root == target {
		return errors.New("目标与来源目录相同")
	}
	for _, name := range paths {
		src, e := fileLocalPath(root, name)
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(src, target)
		if e == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))) {
			return errors.New("目标目录位于所选目录内")
		}
		dst, e := fileLocalPath(target, name)
		if e != nil {
			return e
		}
		if _, e = os.Lstat(dst); !os.IsNotExist(e) {
			return errors.New("本机目标已存在，未覆盖")
		}
	}
	return nil
}
func (s *server) handleFilesLocalAction(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		root, e := localManageRoot(r.URL.Query().Get("root"))
		name := r.URL.Query().Get("name")
		if e != nil || !service.ValidFileBrowserName(name) {
			writeAPIBadRequest(w, "本机文件路径错误")
			return
		}
		p, e := fileLocalPath(root, name)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		st, e := os.Stat(p)
		if e != nil || !st.Mode().IsRegular() {
			writeAPIBadRequest(w, "请选择本机文件")
			return
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeFile(w, r, p)
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in fileLocalAction
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	root, e := localManageRoot(in.Root)
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	s.files.taskMu.Lock()
	defer s.files.taskMu.Unlock()
	if in.Action == "copy" || in.Action == "move" {
		if !validFileTaskID(in.ID) {
			writeAPIBadRequest(w, "任务 ID 错误")
			return
		}
		target, e := localManageRoot(in.Target)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		tasks := s.readLocalTasks()
		for _, t := range tasks {
			if t.ID == in.ID {
				if t.Root != root || t.Target != target || t.Direction != "local-"+in.Action || strings.Join(t.Paths, "\x00") != strings.Join(in.Paths, "\x00") {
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
		if e = validateLocalSelection(root, in.Paths); e == nil {
			e = validateLocalDestination(root, target, in.Paths)
		}
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		t := fileLocalTask{ID: in.ID, Root: root, Target: target, Paths: in.Paths, Direction: "local-" + in.Action, Name: in.Paths[0], Phase: "queued", Created: time.Now().UnixNano()}
		if e = s.saveLocalTask(t); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		s.wakeFileTasks()
		writeAPIOK(w, map[string]any{"id": t.ID, "phase": t.Phase})
		return
	}
	if in.Action == "mkdir" {
		if !service.ValidFileBrowserName(in.Name) {
			writeAPIBadRequest(w, "名称错误")
			return
		}
		p, err := fileLocalPath(root, in.Name)
		if err == nil {
			err = os.Mkdir(p, 0755)
		}
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, map[string]any{})
		return
	}
	if e = validateLocalSelection(root, in.Paths); e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	switch in.Action {
	case "rename":
		if len(in.Paths) != 1 || !service.ValidFileBrowserName(in.Name) {
			writeAPIBadRequest(w, "名称错误")
			return
		}
		src, _ := fileLocalPath(root, in.Paths[0])
		dst, err := fileLocalPath(root, in.Name)
		if err == nil {
			if _, err = os.Lstat(dst); !os.IsNotExist(err) {
				writeAPIBadRequest(w, "本机目标已存在，未覆盖")
				return
			}
			err = os.Rename(src, dst)
		}
		e = err
	case "delete":
		if !validFileTaskID(in.ID) {
			writeAPIBadRequest(w, "操作 ID 错误")
			return
		}
		trash, err := fileLocalPath(root, ".flowpan-trash")
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		if err = os.MkdirAll(trash, 0700); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		destination, err := fileLocalPath(root, ".flowpan-trash/"+in.ID)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		if err = os.Mkdir(destination, 0700); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		for _, name := range in.Paths {
			p, err := fileLocalPath(root, name)
			if err != nil {
				e = err
				break
			}
			if err = os.Rename(p, filepath.Join(destination, name)); err != nil {
				e = err
				break
			}
		}
	default:
		writeAPIBadRequest(w, "本机操作错误")
		return
	}
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	writeAPIOK(w, map[string]any{})
}
func (s *server) executeLocalManage(ctx context.Context, t fileLocalTask) {
	fail := func(err error) { t.Phase = "failed"; t.Error = fileTransferError(err); _ = s.saveLocalTask(t) }
	root, e := localManageRoot(t.Root)
	if e != nil {
		fail(e)
		return
	}
	target, e := localManageRoot(t.Target)
	if e != nil {
		fail(e)
		return
	}
	if e = validateLocalSelection(root, t.Paths); e == nil {
		e = validateLocalDestination(root, target, t.Paths)
	}
	if e != nil {
		fail(e)
		return
	}
	t.Phase = "planning"
	t.Entries = nil
	t.Size = 0
	if e = planLocalUpload(ctx, &t); e != nil {
		fail(e)
		return
	}
	if t.Direction == "local-move" {
		for i := range t.Entries {
			en := &t.Entries[i]
			if !en.Dir {
				p, e := fileLocalPath(t.Root, en.Relative)
				if e != nil {
					fail(e)
					return
				}
				en.SHA1, e = localMoveHash(ctx, p)
				if e != nil {
					fail(e)
					return
				}
			}
		}
	}
	t.Phase = "pending"
	if s.saveLocalTask(t) != nil {
		return
	}

	{

		for _, en := range t.Entries {
			if e = ctx.Err(); e != nil {
				fail(e)
				return
			}
			src, e := fileLocalPath(root, en.Relative)
			if e != nil {
				fail(e)
				return
			}
			dst, e := fileLocalPath(target, en.Relative)
			if e != nil {
				fail(e)
				return
			}
			st, e := os.Stat(src)
			if e != nil {
				fail(e)
				return
			}
			if st.ModTime().UnixNano() != en.Modified || (!en.Dir && st.Size() != en.Size) {
				fail(errors.New("本机源文件已变化"))
				return
			}
			if en.Dir {
				e = os.Mkdir(dst, 0755)
			} else {
				last := time.Now()
				e = copyLocalExclusive(ctx, src, dst, en.Size, func(n int64) {
					t.Uploaded += n
					if time.Since(last) > time.Second {
						_ = s.saveLocalTask(t)
						last = time.Now()
					}
				})
			}
			if e != nil {
				fail(e)
				return
			}
			_ = s.saveLocalTask(t)
		}
	}
	if t.Direction == "local-move" {
		if e = verifyLocalMoveSource(ctx, t); e != nil {
			fail(e)
			return
		}
		for _, en := range t.Entries {
			if !en.Dir {
				p, e := fileLocalPath(t.Target, en.Relative)
				if e != nil {
					fail(e)
					return
				}
				sum, e := localMoveHash(ctx, p)
				if e != nil {
					fail(e)
					return
				}
				if !strings.EqualFold(sum, en.SHA1) {
					fail(errors.New("本机目标内容核验未通过，来源保留"))
					return
				}
			}
		}
		t.Phase = "removing-source"
		if e = s.saveLocalTask(t); e != nil {
			return
		}
		if e = recycleLocalMove(t); e != nil {
			t.Phase = "check"
			t.Error = fileTransferError(e)
			_ = s.saveLocalTask(t)
			return
		}
	}
	t.Phase = "complete"
	t.Error = ""
	t.Uploaded = t.Size
	_ = s.saveLocalTask(t)
}
func copyLocalExclusive(ctx context.Context, src, dst string, size int64, progress func(int64)) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	initial, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	complete := false
	defer func() {
		_ = out.Close()
		if !complete {
			_ = os.Remove(dst)
		}
	}()
	buf := make([]byte, 256<<10)
	var total int64
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		n, re := in.Read(buf)
		if n > 0 {
			var written int
			written, err = out.Write(buf[:n])
			total += int64(written)
			progress(int64(written))
			if err != nil {
				return
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	if total != size {
		return errors.New("本机源文件大小已变化")
	}
	if err = out.Sync(); err != nil {
		return
	}
	if err = out.Close(); err != nil {
		return
	}
	after, check := in.Stat()
	if check != nil {
		return check
	}
	before, check := os.Stat(src)
	if check != nil {
		return check
	}
	if after.Size() != size || !after.ModTime().Equal(initial.ModTime()) || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(after, before) {
		return errors.New("本机源文件已变化")
	}
	complete = true
	return nil
}
