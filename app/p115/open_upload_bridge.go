package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// OpenUploadBridgeInitOptions is the metadata-only OpenAPI upload entrypoint
// used by external uploaders. The caller uploads file bytes to OSS directly;
// Flowpan only initializes 115 OpenAPI upload state and signs OSS requests.
type OpenUploadBridgeInitOptions struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA1      string `json:"sha1"`
	PreID     string `json:"preid,omitempty"`
	TargetCID int64  `json:"target_cid"`
	SignKey   string `json:"sign_key,omitempty"`
	SignVal   string `json:"sign_val,omitempty"`
	Pickcode  string `json:"pickcode,omitempty"`
}

type OpenUploadBridgeSession struct {
	SessionID    string            `json:"session_id,omitempty"`
	Name         string            `json:"name,omitempty"`
	Size         int64             `json:"size,omitempty"`
	SHA1         string            `json:"sha1,omitempty"`
	PreID        string            `json:"preid,omitempty"`
	TargetCID    int64             `json:"target_cid,omitempty"`
	Target       string            `json:"target,omitempty"`
	Reused       bool              `json:"reused"`
	RequiresSign bool              `json:"requires_sign"`
	Status       int64             `json:"status,omitempty"`
	Code         int64             `json:"code,omitempty"`
	SignKey      string            `json:"sign_key,omitempty"`
	SignCheck    string            `json:"sign_check,omitempty"`
	RangeStart   int64             `json:"range_start,omitempty"`
	RangeEnd     int64             `json:"range_end,omitempty"`
	FileID       int64             `json:"file_id,omitempty"`
	Pickcode     string            `json:"pickcode,omitempty"`
	Bucket       string            `json:"bucket,omitempty"`
	Object       string            `json:"object,omitempty"`
	UploadURL    string            `json:"upload_url,omitempty"`
	Callback     map[string]string `json:"callback,omitempty"`
	UploadID     string            `json:"upload_id,omitempty"`
	PartSize     int64             `json:"part_size,omitempty"`
	Uploaded     int64             `json:"uploaded,omitempty"`
	Parts        []OpenUploadPart  `json:"parts,omitempty"`
	Response     map[string]any    `json:"response,omitempty"`
}

type OpenUploadPart struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
	Size       int64  `json:"size,omitempty"`
}

type OpenUploadPartURL struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

func (c *Client) OpenUploadBridgeInit(ctx context.Context, token string, opts OpenUploadBridgeInitOptions) (OpenUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return OpenUploadBridgeSession{}, errors.New("OpenAPI access token is required")
	}
	opts.Name = strings.TrimSpace(opts.Name)
	opts.SHA1 = strings.ToUpper(strings.TrimSpace(opts.SHA1))
	opts.PreID = strings.ToUpper(strings.TrimSpace(opts.PreID))
	opts.SignKey = strings.TrimSpace(opts.SignKey)
	opts.SignVal = strings.ToUpper(strings.TrimSpace(opts.SignVal))
	opts.Pickcode = strings.TrimSpace(opts.Pickcode)
	if opts.Name == "" {
		return OpenUploadBridgeSession{}, errors.New("upload file name is required")
	}
	if opts.Size <= 0 {
		return OpenUploadBridgeSession{}, errors.New("upload file size is required")
	}
	if len(opts.SHA1) != 40 {
		return OpenUploadBridgeSession{}, errors.New("upload file SHA1 is invalid")
	}
	if opts.PreID != "" && len(opts.PreID) != 40 {
		return OpenUploadBridgeSession{}, errors.New("upload file preid is invalid")
	}
	if opts.TargetCID <= 0 {
		return OpenUploadBridgeSession{}, errors.New("upload target cid is required")
	}
	if opts.SignKey != "" && len(opts.SignVal) != 40 {
		return OpenUploadBridgeSession{}, errors.New("upload sign_val SHA1 is invalid")
	}

	form := url.Values{
		"file_name": {opts.Name},
		"file_size": {strconv.FormatInt(opts.Size, 10)},
		"target":    {openUploadBridgeTarget(opts.TargetCID)},
		"fileid":    {opts.SHA1},
		"topupload": {"1"},
	}
	if opts.PreID != "" {
		form.Set("preid", opts.PreID)
	}
	if opts.Pickcode != "" {
		form.Set("pick_code", opts.Pickcode)
	}
	if opts.SignKey != "" {
		form.Set("sign_key", opts.SignKey)
		form.Set("sign_val", opts.SignVal)
	}
	resp, data, err := c.openUploadInit(ctx, token, form)
	session := openUploadBridgeSessionFromInit(opts, resp, data)
	if data.SignCheck != "" && (data.Code == 700 || data.Code == 701 || data.Status == 7) {
		session.RequiresSign = true
		if start, end, parseErr := parseOpenUploadRange(data.SignCheck); parseErr == nil {
			session.RangeStart = start
			session.RangeEnd = end
		}
	}
	if err != nil {
		return session, err
	}
	if session.Reused {
		c.clearOpenListCacheCID(opts.TargetCID)
	}
	session, err = c.rememberOpenBridgeSession(session)
	if err != nil {
		return session, err
	}
	return session, nil
}

func (c *Client) OpenUploadBridgeStartMultipart(ctx context.Context, token string, session OpenUploadBridgeSession) (OpenUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestedPartSize := session.PartSize
	requestedUploadID := strings.TrimSpace(session.UploadID)
	canonical, err := c.loadOpenBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	if canonical.UploadID == "" && requestedUploadID == "" && requestedPartSize > 0 {
		// PartSize is the only client-selected mutable setting before multipart
		// initialization; it is normalized and then pinned in server state.
		session.PartSize = normalizeUploadBridgePartSize(requestedPartSize)
	}
	uploadData := openUploadDataFromBridgeSession(session)
	if err := uploadData.validateBridge(); err != nil {
		return session, err
	}
	uploadToken, expiresAt, err := c.openUploadTokenWithExpiry(ctx, token)
	if err != nil {
		return session, err
	}
	objectURL, bucket, err := openUploadOSSObjectURL(uploadToken.Endpoint, uploadData)
	if err != nil {
		return session, err
	}
	uploadID := strings.TrimSpace(session.UploadID)
	var parts []cookieOSSPart
	var uploaded int64
	if uploadID != "" {
		parts, err = c.openOSSListParts(ctx, uploadToken, objectURL, bucket, uploadID)
		if err != nil {
			return session, err
		}
		parts, uploaded = cookieUsableParts(parts, session.Size)
	} else {
		uploadID, err = c.openOSSMultipartInit(ctx, uploadToken, objectURL, bucket)
		if err != nil {
			return session, err
		}
	}
	session.UploadID = uploadID
	session.PartSize = normalizeCookiePartSize(session.PartSize)
	session.Uploaded = uploaded
	session.Parts = openUploadPartsFromInternal(parts)
	c.rememberOpenBridgeUploadToken(uploadID, uploadToken, expiresAt)
	c.updateOpenBridgeSession(session)
	return session, nil
}

func (c *Client) OpenUploadBridgeResumeMultipart(ctx context.Context, token string, session OpenUploadBridgeSession) (OpenUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return session, errors.New("OpenAPI access token is required")
	}
	canonical, err := c.loadOpenBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	session.SHA1 = strings.ToUpper(strings.TrimSpace(session.SHA1))
	if session.Pickcode == "" && len(session.Callback) > 0 {
		session.Pickcode = cookiePickcodeFromCallback(session.Callback)
	}
	if session.Pickcode == "" && len(session.Callback) == 0 {
		return session, errors.New("resume upload pickcode or callback is required")
	}
	data := openUploadDataFromBridgeSession(session)
	resumed, err := c.openUploadResume(ctx, token, url.Values{
		"file_size": {strconv.FormatInt(session.Size, 10)},
		"target":    {openUploadBridgeSessionTarget(session)},
		"fileid":    {session.SHA1},
	}, data)
	if err != nil {
		return session, err
	}
	if len(resumed) > 0 {
		session.Callback = cloneStringMap(resumed)
	}
	if session.Pickcode == "" {
		session.Pickcode = cookiePickcodeFromCallback(session.Callback)
	}
	if session.Pickcode == "" {
		return session, errors.New("OpenAPI resume callback did not contain pickcode")
	}
	c.updateOpenBridgeSession(session)
	return c.OpenUploadBridgeStartMultipart(ctx, token, session)
}

func (c *Client) OpenUploadBridgeListParts(ctx context.Context, token string, session OpenUploadBridgeSession) ([]OpenUploadPart, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadOpenBridgeSession(session)
	if err != nil {
		return nil, 0, err
	}
	session = canonical
	uploadID := strings.TrimSpace(session.UploadID)
	if uploadID == "" {
		return nil, 0, errors.New("upload_id is required")
	}
	data := openUploadDataFromBridgeSession(session)
	if err := data.validateBridge(); err != nil {
		return nil, 0, err
	}
	uploadToken, err := c.openBridgeUploadToken(ctx, token, uploadID)
	if err != nil {
		return nil, 0, err
	}
	objectURL, bucket, err := openUploadOSSObjectURL(uploadToken.Endpoint, data)
	if err != nil {
		return nil, 0, err
	}
	parts, err := c.openOSSListParts(ctx, uploadToken, objectURL, bucket, uploadID)
	if err != nil {
		return nil, 0, err
	}
	parts, uploaded := cookieUsableParts(parts, session.Size)
	return openUploadPartsFromInternal(parts), uploaded, nil
}

func (c *Client) OpenUploadBridgeSignedPartURL(ctx context.Context, token string, session OpenUploadBridgeSession, partNumber int) (OpenUploadPartURL, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadOpenBridgeSession(session)
	if err != nil {
		return OpenUploadPartURL{}, err
	}
	session = canonical
	uploadID := strings.TrimSpace(session.UploadID)
	if uploadID == "" {
		return OpenUploadPartURL{}, errors.New("upload_id is required")
	}
	if err := validateBridgePartNumber(session.Size, session.PartSize, partNumber); err != nil {
		return OpenUploadPartURL{}, err
	}
	data := openUploadDataFromBridgeSession(session)
	if err := data.validateBridge(); err != nil {
		return OpenUploadPartURL{}, err
	}
	uploadToken, err := c.openBridgeUploadToken(ctx, token, uploadID)
	if err != nil {
		return OpenUploadPartURL{}, err
	}
	objectURL, bucket, err := openUploadOSSObjectURL(uploadToken.Endpoint, data)
	if err != nil {
		return OpenUploadPartURL{}, err
	}
	partURL, err := addOSSQuery(objectURL, map[string]string{
		"partNumber": strconv.Itoa(partNumber),
		"uploadId":   uploadID,
	})
	if err != nil {
		return OpenUploadPartURL{}, err
	}
	return OpenUploadPartURL{
		Method:  http.MethodPut,
		URL:     partURL,
		Headers: signOpenOSSHeaders(uploadToken, http.MethodPut, partURL, bucket, nil),
	}, nil
}

func (c *Client) OpenUploadBridgeComplete(ctx context.Context, token string, session OpenUploadBridgeSession, parts []OpenUploadPart) (OpenUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadOpenBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	uploadID := strings.TrimSpace(session.UploadID)
	if uploadID == "" {
		return session, errors.New("upload_id is required")
	}
	internalParts, err := validateOpenUploadParts(parts, uploadID, session.Size, session.PartSize)
	if err != nil {
		return session, err
	}
	data := openUploadDataFromBridgeSession(session)
	if err := data.validateBridge(); err != nil {
		return session, err
	}
	uploadToken, err := c.openBridgeUploadToken(ctx, token, uploadID)
	if err != nil {
		return session, err
	}
	resp, err := c.openUploadComplete(ctx, uploadToken, data, internalParts)
	if err != nil && isCookieOSSErrorCode(err, "SignatureDoesNotMatch") {
		c.forgetOpenBridgeUploadToken(uploadID)
		return session, fmt.Errorf("restart_required: multipart upload session signature was rejected; restart with a fresh OSS session: %w", err)
	}
	session.Response = resp
	if err != nil {
		return session, err
	}
	c.forgetOpenBridgeUploadToken(uploadID)
	c.forgetOpenBridgeSession(session.SessionID)
	session.Uploaded = session.Size
	if session.FileID == 0 {
		session.FileID = firstInt64(resp, "file_id", "fid", "id")
	}
	if session.FileID == 0 {
		session.FileID = firstInt64(uploadDataMap(resp), "file_id", "fid", "id")
	}
	if session.Pickcode == "" {
		session.Pickcode = FirstString(resp, "pick_code", "pickcode", "pc")
	}
	if session.Pickcode == "" {
		session.Pickcode = FirstString(uploadDataMap(resp), "pick_code", "pickcode", "pc")
	}
	if session.Pickcode == "" {
		session.Pickcode = data.Pickcode
	}
	c.clearOpenListCacheCID(session.TargetCID)
	return session, nil
}

func (c *Client) openUploadTokenWithExpiry(ctx context.Context, token string) (openUploadToken, time.Time, error) {
	uploadToken, err := c.openUploadTokenCached(ctx, token)
	if err != nil {
		return openUploadToken{}, time.Time{}, err
	}
	return uploadToken, time.Now().Add(cookieUploadTokenFallbackTTL), nil
}

func (c *Client) rememberOpenBridgeUploadToken(uploadID string, token openUploadToken, expiresAt time.Time) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" || token.AccessKeyID == "" || token.AccessKeySecret == "" || token.SecurityToken == "" {
		return
	}
	c.openBridgeUploadMu.Lock()
	if c.openBridgeUploadTokens == nil {
		c.openBridgeUploadTokens = map[string]openBridgeUploadToken{}
	}
	c.openBridgeUploadTokens[uploadID] = openBridgeUploadToken{token: token, expiresAt: expiresAt}
	c.openBridgeUploadMu.Unlock()
}

func (c *Client) openBridgeUploadToken(ctx context.Context, token string, uploadID string) (openUploadToken, error) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" {
		return openUploadToken{}, errors.New("upload_id is required")
	}
	now := time.Now()
	c.openBridgeUploadMu.Lock()
	if cached, ok := c.openBridgeUploadTokens[uploadID]; ok {
		if cookieUploadTokenUsable(cached.token, cached.expiresAt, now) {
			c.openBridgeUploadMu.Unlock()
			return cached.token, nil
		}
		delete(c.openBridgeUploadTokens, uploadID)
	}
	c.openBridgeUploadMu.Unlock()

	uploadToken, expiresAt, err := c.openUploadTokenWithExpiry(ctx, token)
	if err != nil {
		return openUploadToken{}, err
	}
	c.rememberOpenBridgeUploadToken(uploadID, uploadToken, expiresAt)
	return uploadToken, nil
}

func (c *Client) forgetOpenBridgeUploadToken(uploadID string) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" {
		return
	}
	c.openBridgeUploadMu.Lock()
	delete(c.openBridgeUploadTokens, uploadID)
	c.openBridgeUploadMu.Unlock()
}

func openUploadBridgeSessionFromInit(opts OpenUploadBridgeInitOptions, resp map[string]any, data openUploadData) OpenUploadBridgeSession {
	session := OpenUploadBridgeSession{
		Name:      opts.Name,
		Size:      opts.Size,
		SHA1:      opts.SHA1,
		PreID:     opts.PreID,
		TargetCID: opts.TargetCID,
		Target:    openUploadBridgeTarget(opts.TargetCID),
		Reused:    data.Status == 2,
		Status:    data.Status,
		Code:      data.Code,
		SignKey:   data.SignKey,
		SignCheck: data.SignCheck,
		FileID:    firstInt64(resp, "file_id", "fid", "id"),
		Pickcode:  FirstString(resp, "pick_code", "pickcode", "pc"),
		Bucket:    data.Bucket,
		Object:    data.Object,
		UploadURL: data.UploadURL,
		Callback:  cloneStringMap(data.Callback),
		PartSize:  openUploadDefaultPartSize,
		Response:  resp,
	}
	if session.FileID == 0 {
		session.FileID = firstInt64(uploadDataMap(resp), "file_id", "fid", "id")
	}
	if session.Pickcode == "" {
		session.Pickcode = data.Pickcode
	}
	if session.Pickcode == "" {
		session.Pickcode = FirstString(uploadDataMap(resp), "pick_code", "pickcode", "pc")
	}
	return session
}

func (c *Client) rememberOpenBridgeSession(session OpenUploadBridgeSession) (OpenUploadBridgeSession, error) {
	session.SessionID = strings.TrimSpace(session.SessionID)
	if session.SessionID == "" {
		id, err := newUploadBridgeSessionID()
		if err != nil {
			return session, fmt.Errorf("create upload bridge session: %w", err)
		}
		session.SessionID = id
	}
	session = cloneOpenUploadBridgeSession(session)
	c.bridgeSessionMu.Lock()
	if c.openBridgeSessions == nil {
		c.openBridgeSessions = map[string]openBridgeUploadSession{}
	}
	c.openBridgeSessions[session.SessionID] = openBridgeUploadSession{
		session:   session,
		expiresAt: time.Now().Add(uploadBridgeSessionTTL),
	}
	c.bridgeSessionMu.Unlock()
	return session, nil
}

func (c *Client) loadOpenBridgeSession(incoming OpenUploadBridgeSession) (OpenUploadBridgeSession, error) {
	if err := requireBridgeSessionID(incoming.SessionID); err != nil {
		return incoming, err
	}
	id := strings.TrimSpace(incoming.SessionID)
	now := time.Now()
	c.bridgeSessionMu.Lock()
	record, ok := c.openBridgeSessions[id]
	if ok && bridgeSessionExpired(record.expiresAt, now) {
		delete(c.openBridgeSessions, id)
		ok = false
	}
	if ok {
		record.expiresAt = now.Add(uploadBridgeSessionTTL)
		c.openBridgeSessions[id] = record
	}
	c.bridgeSessionMu.Unlock()
	if !ok {
		return incoming, errors.New("upload bridge session expired or unknown; restart upload init")
	}
	stored := cloneOpenUploadBridgeSession(record.session)
	if !optionalBridgeStringMatches(incoming.Name, stored.Name, false) ||
		!optionalBridgeStringMatches(incoming.SHA1, stored.SHA1, true) ||
		!optionalBridgeStringMatches(incoming.PreID, stored.PreID, true) ||
		!optionalBridgeStringMatches(incoming.Target, stored.Target, false) ||
		!optionalBridgeInt64Matches(incoming.Size, stored.Size) ||
		!optionalBridgeInt64Matches(incoming.TargetCID, stored.TargetCID) {
		return incoming, errors.New("upload bridge session metadata does not match server state")
	}
	return stored, nil
}

func (c *Client) updateOpenBridgeSession(session OpenUploadBridgeSession) {
	id := strings.TrimSpace(session.SessionID)
	if id == "" {
		return
	}
	session = cloneOpenUploadBridgeSession(session)
	c.bridgeSessionMu.Lock()
	if c.openBridgeSessions != nil {
		if record, ok := c.openBridgeSessions[id]; ok {
			record.session = session
			record.expiresAt = time.Now().Add(uploadBridgeSessionTTL)
			c.openBridgeSessions[id] = record
		}
	}
	c.bridgeSessionMu.Unlock()
}

func (c *Client) forgetOpenBridgeSession(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	c.bridgeSessionMu.Lock()
	delete(c.openBridgeSessions, id)
	c.bridgeSessionMu.Unlock()
}

func (c *Client) ClearOpenUploadBridgeSessions() {
	c.bridgeSessionMu.Lock()
	c.openBridgeSessions = nil
	c.bridgeSessionMu.Unlock()
}

func cloneOpenUploadBridgeSession(session OpenUploadBridgeSession) OpenUploadBridgeSession {
	session.SessionID = strings.TrimSpace(session.SessionID)
	session.Callback = cloneStringMap(session.Callback)
	session.Parts = append([]OpenUploadPart(nil), session.Parts...)
	return session
}

func openUploadDataFromBridgeSession(session OpenUploadBridgeSession) openUploadData {
	return openUploadData{
		Bucket:    strings.TrimSpace(session.Bucket),
		Object:    strings.TrimSpace(session.Object),
		UploadURL: strings.TrimSpace(session.UploadURL),
		Callback:  cloneStringMap(session.Callback),
		Pickcode:  strings.TrimSpace(session.Pickcode),
	}
}

func (d openUploadData) validateBridge() error {
	if strings.TrimSpace(d.Bucket) == "" && strings.TrimSpace(d.UploadURL) == "" {
		return errors.New("OpenAPI upload init returned no OSS bucket/url")
	}
	if strings.TrimSpace(d.Object) == "" && strings.TrimSpace(d.UploadURL) == "" {
		return errors.New("OpenAPI upload init returned no OSS object/url")
	}
	if strings.TrimSpace(d.Callback["callback"]) == "" || strings.TrimSpace(d.Callback["callback_var"]) == "" {
		return errors.New("OpenAPI upload init returned incomplete callback")
	}
	return nil
}

func openUploadBridgeTarget(cid int64) string {
	if cid <= 0 {
		return ""
	}
	return "U_1_" + strconv.FormatInt(cid, 10)
}

func openUploadBridgeSessionTarget(session OpenUploadBridgeSession) string {
	if target := strings.TrimSpace(session.Target); target != "" {
		return target
	}
	return openUploadBridgeTarget(session.TargetCID)
}

func openUploadPartsFromInternal(parts []cookieOSSPart) []OpenUploadPart {
	if len(parts) == 0 {
		return nil
	}
	out := make([]OpenUploadPart, 0, len(parts))
	for _, part := range parts {
		if part.PartNumber <= 0 || strings.TrimSpace(part.ETag) == "" {
			continue
		}
		out = append(out, OpenUploadPart{
			PartNumber: part.PartNumber,
			ETag:       strings.TrimSpace(part.ETag),
			Size:       part.Size,
		})
	}
	return out
}

func openUploadPartsToInternal(parts []OpenUploadPart, uploadID string) []openUploadPart {
	if len(parts) == 0 {
		return nil
	}
	out := make([]openUploadPart, 0, len(parts))
	for _, part := range parts {
		if part.PartNumber <= 0 || strings.TrimSpace(part.ETag) == "" {
			continue
		}
		out = append(out, openUploadPart{
			PartNumber: part.PartNumber,
			ETag:       normalizeOSSPartETag(part.ETag),
			UploadID:   uploadID,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PartNumber < out[j].PartNumber })
	return out
}

func validateOpenUploadParts(parts []OpenUploadPart, uploadID string, total, partSize int64) ([]openUploadPart, error) {
	if len(parts) == 0 {
		return nil, errors.New("upload parts are required")
	}
	seen := make(map[int]struct{}, len(parts))
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		if err := validateBridgePartNumber(total, partSize, part.PartNumber); err != nil {
			return nil, err
		}
		if strings.TrimSpace(part.ETag) == "" {
			return nil, fmt.Errorf("upload part %d etag is required", part.PartNumber)
		}
		if _, ok := seen[part.PartNumber]; ok {
			return nil, fmt.Errorf("upload part %d is duplicated", part.PartNumber)
		}
		seen[part.PartNumber] = struct{}{}
		numbers = append(numbers, part.PartNumber)
	}
	sort.Ints(numbers)
	if err := validateBridgePartSequence(numbers, total, partSize); err != nil {
		return nil, err
	}
	return openUploadPartsToInternal(parts, uploadID), nil
}
