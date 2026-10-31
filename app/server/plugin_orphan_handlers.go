package server

import "net/http"

func (s *server) handlePluginOrphanScan(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.ScanLocalOrphans()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.appendRuntimeLog("[plugin][orphan] scan files=%d dirs=%d orphan_files=%d orphan_dirs=%d synced_at=%s", result.ScannedFiles, result.ScannedDirs, len(result.OrphanFiles), len(result.OrphanDirs), result.SyncedAt)
	writeAPIOK(w, result, "孤儿文件检测完成")
}

type pluginOrphanDeleteRequest struct {
	Keys []string `json:"keys"`
}

func (s *server) handlePluginOrphanDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload pluginOrphanDeleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.DeleteLocalOrphans(payload.Keys)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.appendRuntimeLog("[plugin][orphan] delete files=%d dirs=%d metadata=%d failed=%d", result.DeletedFiles, result.DeletedDirs, result.DeletedMetadata, len(result.Failed))
	message := "已删除孤儿媒体及其元数据"
	if len(result.Failed) > 0 {
		message = "孤儿删除完成，部分项目未删除"
	}
	writeAPIOK(w, result, message)
}
