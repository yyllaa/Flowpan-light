package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"flowpan/app/service"
)

type offlineDeleteRequest struct {
	InfoHash     string `json:"info_hash"`
	DeleteSource bool   `json:"delete_source"`
}

type offlineClearRequest struct {
	Flag int `json:"flag"`
}

type offlineTorrentRequest struct {
	TorrentSHA1 string `json:"torrent_sha1"`
	SHA1        string `json:"sha1"`
	Pickcode    string `json:"pick_code"`
	PickCode    string `json:"pickcode"`
}

type offlineAddBTRequest struct {
	InfoHash    string `json:"info_hash"`
	Wanted      string `json:"wanted"`
	SavePath    string `json:"save_path"`
	TorrentSHA1 string `json:"torrent_sha1"`
	Pickcode    string `json:"pick_code"`
	PickCode    string `json:"pickcode"`
	WPPathID    int64  `json:"wp_path_id"`
	ParentID    int64  `json:"parent_id"`
	CID         int64  `json:"cid"`
}

func (p offlineTorrentRequest) options() service.Offline115TorrentOptions {
	pickcode := p.Pickcode
	if strings.TrimSpace(pickcode) == "" {
		pickcode = p.PickCode
	}
	return service.Offline115TorrentOptions{
		TorrentSHA1: p.TorrentSHA1,
		SHA1:        p.SHA1,
		Pickcode:    pickcode,
	}
}

func (p offlineAddBTRequest) options() service.Offline115AddBTOptions {
	parentID := p.WPPathID
	if parentID == 0 {
		parentID = p.ParentID
	}
	if parentID == 0 {
		parentID = p.CID
	}
	pickcode := p.Pickcode
	if strings.TrimSpace(pickcode) == "" {
		pickcode = p.PickCode
	}
	return service.Offline115AddBTOptions{
		InfoHash:    p.InfoHash,
		Wanted:      p.Wanted,
		SavePath:    p.SavePath,
		TorrentSHA1: p.TorrentSHA1,
		Pickcode:    pickcode,
		ParentID:    parentID,
	}
}

func (s *server) handlePlugin115OfflineTasks(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := flowpan.List115OfflineTasks(ctx, page)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handlePlugin115OfflineQuota(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, err := flowpan.Get115OfflineQuota(ctx)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handlePlugin115OfflineTorrent(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload offlineTorrentRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := flowpan.Parse115OfflineTorrent(ctx, payload.options())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "BT 种子解析完成")
}

func (s *server) handlePlugin115OfflineAddBT(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload offlineAddBTRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := flowpan.Add115OfflineBT(ctx, payload.options())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "BT 离线任务已提交")
}

func (s *server) handlePlugin115OfflineDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload offlineDeleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := flowpan.Delete115OfflineTask(ctx, payload.InfoHash, payload.DeleteSource)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "离线任务已删除")
}

func (s *server) handlePlugin115OfflineClear(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload offlineClearRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	result, err := flowpan.Clear115OfflineTasks(ctx, payload.Flag)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "离线任务已清理")
}
