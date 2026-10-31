package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/service"
)

type mp115DirRequest struct {
	Path    string `json:"path"`
	CID     int64  `json:"cid,omitempty"`
	CIDText string `json:"cid_text,omitempty"`
	Type    string `json:"type,omitempty"`
	Storage string `json:"storage,omitempty"`
}

type mp115PartURLRequest struct {
	Session    service.MP115UploadSession `json:"session"`
	PartNumber int                        `json:"part_number"`
}

type mp115CompleteRequest struct {
	Session service.MP115UploadSession `json:"session"`
	Parts   []service.MP115UploadPart  `json:"parts"`
}

type mp115OpenPartURLRequest struct {
	Session    service.MP115OpenUploadSession `json:"session"`
	PartNumber int                            `json:"part_number"`
}

type mp115OpenSessionRequest struct {
	Session service.MP115OpenUploadSession `json:"session"`
}

type mp115OpenCompleteRequest struct {
	Session service.MP115OpenUploadSession `json:"session"`
	Parts   []service.MP115OpenUploadPart  `json:"parts"`
}

type mp115StorageIDsRequest struct {
	IDs          []int64  `json:"ids"`
	IDTexts      []string `json:"ids_text,omitempty"`
	FileIDs      []int64  `json:"file_ids"`
	FileIDTexts  []string `json:"file_ids_text,omitempty"`
	ParentID     int64    `json:"parent_id"`
	ParentIDText string   `json:"parent_id_text,omitempty"`
	CID          int64    `json:"cid"`
	CIDText      string   `json:"cid_text,omitempty"`
	Starred      bool     `json:"starred"`
}

type mp115StoragePasteRequest struct {
	mp115StorageIDsRequest
	Action string `json:"action"`
	Mode   string `json:"mode"`
}

type mp115StorageRenameRequest struct {
	ID         int64  `json:"id"`
	IDText     string `json:"id_text,omitempty"`
	FileID     int64  `json:"file_id"`
	FileIDText string `json:"file_id_text,omitempty"`
	Name       string `json:"name"`
}

type mp115StorageListRequest struct {
	service.MP115WebListOptions
	CIDText string `json:"cid_text,omitempty"`
	Storage string `json:"storage,omitempty"`
}

type mp115StorageSearchRequest struct {
	service.MP115WebSearchOptions
	CIDText string `json:"cid_text,omitempty"`
	Storage string `json:"storage,omitempty"`
}

type mp115OpenStorageListRequest struct {
	service.MP115OpenListOptions
	CIDText string `json:"cid_text,omitempty"`
}

type mp115OpenStorageSearchRequest struct {
	service.MP115OpenSearchOptions
	CIDText string `json:"cid_text,omitempty"`
}

type mp115OpenDownloadURLRequest struct {
	Pickcode  string `json:"pickcode"`
	PickCode  string `json:"pick_code,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
}

type mp115OpenVideoPickcodeRequest struct {
	Pickcode string `json:"pickcode"`
	PickCode string `json:"pick_code,omitempty"`
}

type mp115OpenVideoHistoryRequest struct {
	mp115OpenVideoPickcodeRequest
	Time     int `json:"time,omitempty"`
	WatchEnd int `json:"watch_end,omitempty"`
}

type mp115VideoHistoryRequest struct {
	Pickcode   string `json:"pickcode"`
	PickCode   string `json:"pick_code,omitempty"`
	Time       int    `json:"time,omitempty"`
	WatchEnd   int    `json:"watch_end,omitempty"`
	Definition int    `json:"definition,omitempty"`
	Category   int    `json:"category,omitempty"`
	ShareID    string `json:"share_id,omitempty"`
}

type mp115RecycleRequest struct {
	Days     int      `json:"days,omitempty"`
	Password string   `json:"password,omitempty"`
	Confirm  string   `json:"confirm,omitempty"`
	Account  string   `json:"account,omitempty"`
	IDs      []string `json:"ids,omitempty"`
	RIDs     []string `json:"rids,omitempty"`
}

type mp115OpenVideoPushRequest struct {
	mp115OpenVideoPickcodeRequest
	Op string `json:"op,omitempty"`
}

type mp115OpenUploadFileRequest struct {
	LocalPath     string `json:"local_path"`
	Name          string `json:"name,omitempty"`
	TargetCID     int64  `json:"target_cid"`
	TargetCIDText string `json:"target_cid_text,omitempty"`
	PartSize      int64  `json:"part_size,omitempty"`
}

func (p mp115DirRequest) cid() int64 {
	return mp115RequestID(p.CIDText, p.CID)
}

func (p mp115StorageIDsRequest) ids() []int64 {
	if ids := mp115RequestIDs(p.IDTexts); len(ids) > 0 {
		return ids
	}
	if ids := mp115RequestIDs(p.FileIDTexts); len(ids) > 0 {
		return ids
	}
	if len(p.IDs) > 0 {
		return p.IDs
	}
	return p.FileIDs
}

func (p mp115StorageIDsRequest) parentID() int64 {
	return mp115RequestID(p.ParentIDText, p.CIDText, p.ParentID, p.CID)
}

func (p mp115StoragePasteRequest) action() string {
	if value := strings.TrimSpace(p.Action); value != "" {
		return value
	}
	return p.Mode
}

func (p mp115StorageRenameRequest) id() int64 {
	if id := mp115RequestID(0, p.IDText, p.FileIDText); id > 0 {
		return id
	}
	if p.ID != 0 {
		return p.ID
	}
	return p.FileID
}

func (p mp115StorageListRequest) applyCIDText() mp115StorageListRequest {
	p.MP115WebListOptions.CID = mp115RequestID(p.CIDText, p.MP115WebListOptions.CID)
	return p
}

func (p mp115StorageSearchRequest) applyCIDText() mp115StorageSearchRequest {
	p.MP115WebSearchOptions.CID = mp115RequestID(p.CIDText, p.MP115WebSearchOptions.CID)
	return p
}

func (p mp115OpenStorageListRequest) applyCIDText() mp115OpenStorageListRequest {
	p.MP115OpenListOptions.CID = mp115RequestID(p.CIDText, p.MP115OpenListOptions.CID)
	return p
}

func (p mp115OpenStorageSearchRequest) applyCIDText() mp115OpenStorageSearchRequest {
	p.MP115OpenSearchOptions.CID = mp115RequestID(p.CIDText, p.MP115OpenSearchOptions.CID)
	return p
}

func (p mp115OpenUploadFileRequest) targetCID() int64 {
	return mp115RequestID(p.TargetCIDText, p.TargetCID)
}

func mp115RequestID(values ...any) int64 {
	for _, value := range values {
		switch typed := value.(type) {
		case int64:
			if typed > 0 {
				return typed
			}
		case string:
			parsed := mp115RequestIDText(typed)
			if parsed > 0 {
				return parsed
			}
		}
	}
	return 0
}

func mp115RequestIDs(values []string) []int64 {
	if len(values) == 0 {
		return nil
	}
	seen := map[int64]struct{}{}
	ids := make([]int64, 0, len(values))
	for _, value := range values {
		id := mp115RequestIDText(value)
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func mp115RequestIDText(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" || value == "0" {
		return 0
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (p mp115OpenVideoPickcodeRequest) pickcode() string {
	if value := strings.TrimSpace(p.PickCode); value != "" {
		return value
	}
	return p.Pickcode
}

func (p mp115VideoHistoryRequest) pickcode() string {
	if value := strings.TrimSpace(p.PickCode); value != "" {
		return value
	}
	return p.Pickcode
}

func (p mp115VideoHistoryRequest) payload() map[string]any {
	out := map[string]any{"pick_code": p.pickcode()}
	if p.Time != 0 {
		out["time"] = p.Time
	}
	if p.WatchEnd != 0 {
		out["watch_end"] = p.WatchEnd
	}
	if p.Definition != 0 {
		out["definition"] = p.Definition
	}
	if p.Category != 0 {
		out["category"] = p.Category
	}
	if value := strings.TrimSpace(p.ShareID); value != "" {
		out["share_id"] = value
	}
	return out
}

func (p mp115RecycleRequest) ids() []string {
	if len(p.IDs) > 0 {
		return p.IDs
	}
	return p.RIDs
}

func mp115OpenUserAgent(r *http.Request, payloadUserAgent string) string {
	if value := strings.TrimSpace(payloadUserAgent); value != "" {
		return value
	}
	return r.UserAgent()
}

func (s *server) handleMP115ListPage(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageListRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	payload = payload.applyCIDText()
	result, err := flowpan.MP115ListPageItems(r.Context(), payload.MP115WebListOptions, payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Search(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageSearchRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	payload = payload.applyCIDText()
	result, err := flowpan.MP115SearchItems(r.Context(), payload.MP115WebSearchOptions, payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Move(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Move(r.Context(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115MoveCheckConflict(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115MoveCheckConflict(r.Context(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Copy(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Copy(r.Context(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Paste(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StoragePasteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Paste(r.Context(), payload.action(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Rename(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageRenameRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Rename(r.Context(), payload.id(), payload.Name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Delete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Delete(r.Context(), payload.ids())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Star(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115StarSet(r.Context(), payload.ids(), payload.Starred)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Usage(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Usage(r.Context())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115RecyclePreview(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115RecyclePreview(r.Context(), payload.Days, payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115RecycleClean(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if err := service.ValidateRecycleCleanConfirm(payload.Confirm); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115RecycleClean(r.Context(), payload.Days, payload.Password, payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, service.RecycleCleanMessage(result))
}

func (s *server) handleMP115RecycleRevert(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115RecycleRevert(r.Context(), payload.ids(), payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115EnsureDir(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115EnsureDirUnder(r.Context(), payload.cid(), payload.Path)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115Item(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115Item(r.Context(), payload.Path, payload.cid(), payload.Type, payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115ListDir(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115ListDir(r.Context(), payload.Path, payload.cid(), payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"items": result})
}

func (s *server) handleMP115UploadInit(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload service.MP115UploadInitRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadInit(r.Context(), payload)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115UploadStart(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var session service.MP115UploadSession
	if !decodeRequestJSON(w, r, &session) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadStart(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115UploadResume(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var session service.MP115UploadSession
	if !decodeRequestJSON(w, r, &session) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadResume(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115UploadListParts(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var session service.MP115UploadSession
	if !decodeRequestJSON(w, r, &session) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadListParts(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115UploadPartURL(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115PartURLRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadPartURL(r.Context(), payload.Session, payload.PartNumber)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115UploadComplete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115CompleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115UploadComplete(r.Context(), payload.Session, payload.Parts)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadInit(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload service.MP115OpenUploadInitRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadInit(r.Context(), payload)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadStart(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	session, ok := decodeMP115OpenUploadSessionRequest(w, r)
	if !ok {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadStart(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadResume(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	session, ok := decodeMP115OpenUploadSessionRequest(w, r)
	if !ok {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadResume(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadListParts(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	session, ok := decodeMP115OpenUploadSessionRequest(w, r)
	if !ok {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadListParts(r.Context(), session)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadPartURL(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenPartURLRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadPartURL(r.Context(), payload.Session, payload.PartNumber)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadComplete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenCompleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadComplete(r.Context(), payload.Session, payload.Parts)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenListPage(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenStorageListRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	payload = payload.applyCIDText()
	result, err := flowpan.MP115OpenListPageItems(r.Context(), payload.MP115OpenListOptions)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenSearch(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenStorageSearchRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	payload = payload.applyCIDText()
	result, err := flowpan.MP115OpenSearchItems(r.Context(), payload.MP115OpenSearchOptions)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenMove(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenMove(r.Context(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenCopy(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenCopy(r.Context(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenPaste(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StoragePasteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenPaste(r.Context(), payload.action(), payload.ids(), payload.parentID())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenRename(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageRenameRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenRename(r.Context(), payload.id(), payload.Name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenStar(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenStarSet(r.Context(), payload.ids(), payload.Starred)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115StorageIDsRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenDelete(r.Context(), payload.ids())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUsage(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUsage(r.Context())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenRecyclePreview(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenRecyclePreview(r.Context(), payload.Days, payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenRecycleClean(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if err := service.ValidateRecycleCleanConfirm(payload.Confirm); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenRecycleClean(r.Context(), payload.Days, payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, service.RecycleCleanMessage(result))
}

func (s *server) handleMP115OpenRecycleRevert(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115RecycleRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenRecycleRevert(r.Context(), payload.ids(), payload.Account)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenEnsureDir(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenEnsureDirUnder(r.Context(), payload.cid(), payload.Path)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenItem(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenItem(r.Context(), payload.Path, payload.cid(), payload.Type, payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenListDir(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115DirRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenListDir(r.Context(), payload.Path, payload.cid(), payload.Storage)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"items": result})
}

func (s *server) handleMP115OpenDownloadURL(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenDownloadURLRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenDownloadURL(r.Context(), mp115OpenVideoPickcodeRequest{Pickcode: payload.Pickcode, PickCode: payload.PickCode}.pickcode(), mp115OpenUserAgent(r, payload.UserAgent))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115VideoHistory(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115VideoHistoryRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115VideoHistory(r.Context(), payload.payload())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115VideoSaveHistory(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115VideoHistoryRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115VideoSaveHistory(r.Context(), payload.payload())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenVideoPlay(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenVideoPickcodeRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenVideoPlay(r.Context(), payload.pickcode())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenVideoSubtitle(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenVideoPickcodeRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenVideoSubtitle(r.Context(), payload.pickcode())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenVideoHistory(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenVideoPickcodeRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenVideoHistory(r.Context(), payload.pickcode())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenVideoSaveHistory(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenVideoHistoryRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenVideoSaveHistory(r.Context(), p115.OpenVideoHistoryOptions{
		Pickcode: payload.pickcode(),
		Time:     payload.Time,
		WatchEnd: payload.WatchEnd,
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenVideoPush(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenVideoPushRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenVideoPush(r.Context(), p115.OpenVideoPushOptions{
		Pickcode: payload.pickcode(),
		Op:       payload.Op,
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handleMP115OpenUploadFile(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if !s.requireMP115UploadToken(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload mp115OpenUploadFileRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.MP115OpenUploadFile(r.Context(), p115.OpenUploadOptions{
		LocalPath: payload.LocalPath,
		Name:      payload.Name,
		TargetCID: payload.targetCID(),
		PartSize:  payload.PartSize,
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func decodeMP115OpenUploadSessionRequest(w http.ResponseWriter, r *http.Request) (service.MP115OpenUploadSession, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeAPIBadRequest(w, "请求体格式错误")
		return service.MP115OpenUploadSession{}, false
	}
	var payload mp115OpenSessionRequest
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&payload); err != nil {
		writeAPIBadRequest(w, "请求体格式错误")
		return service.MP115OpenUploadSession{}, false
	}
	if hasMP115OpenUploadSession(payload.Session) {
		return payload.Session, true
	}
	var session service.MP115OpenUploadSession
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&session); err != nil {
		writeAPIBadRequest(w, "请求体格式错误")
		return service.MP115OpenUploadSession{}, false
	}
	return session, true
}

func hasMP115OpenUploadSession(session service.MP115OpenUploadSession) bool {
	return session.Name != "" || session.Size != 0 || session.SHA1 != "" || session.UploadID != "" ||
		session.Bucket != "" || session.Object != "" || session.UploadURL != "" || len(session.Callback) != 0
}

func (s *server) requireMP115UploadToken(w http.ResponseWriter, r *http.Request) bool {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	if strmEventNotifyTokenOK(r, cfg.StrmEventNotifyToken) {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, cloudResponse{Code: 401, Data: map[string]any{}, Msg: "Flowpan 上传桥接密钥不匹配"})
	return false
}
