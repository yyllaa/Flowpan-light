package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CookieUploadBridgeInitOptions is the metadata-only entrypoint used by
// external uploaders. The caller uploads file bytes to OSS directly; Flowpan
// only initializes 115 Cookie upload state and signs OSS requests.
type CookieUploadBridgeInitOptions struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA1      string `json:"sha1"`
	PreID     string `json:"preid,omitempty"`
	TargetCID int64  `json:"target_cid"`
	SignKey   string `json:"sign_key,omitempty"`
	SignVal   string `json:"sign_val,omitempty"`
}

type CookieUploadBridgeSession struct {
	SessionID    string             `json:"session_id,omitempty"`
	Name         string             `json:"name,omitempty"`
	Size         int64              `json:"size,omitempty"`
	SHA1         string             `json:"sha1,omitempty"`
	PreID        string             `json:"preid,omitempty"`
	TargetCID    int64              `json:"target_cid,omitempty"`
	Target       string             `json:"target,omitempty"`
	Reused       bool               `json:"reused"`
	RequiresSign bool               `json:"requires_sign"`
	Status       int64              `json:"status,omitempty"`
	SignKey      string             `json:"sign_key,omitempty"`
	SignCheck    string             `json:"sign_check,omitempty"`
	RangeStart   int64              `json:"range_start,omitempty"`
	RangeEnd     int64              `json:"range_end,omitempty"`
	FileID       int64              `json:"file_id,omitempty"`
	Pickcode     string             `json:"pickcode,omitempty"`
	Bucket       string             `json:"bucket,omitempty"`
	Object       string             `json:"object,omitempty"`
	UploadURL    string             `json:"upload_url,omitempty"`
	Callback     map[string]string  `json:"callback,omitempty"`
	UploadID     string             `json:"upload_id,omitempty"`
	PartSize     int64              `json:"part_size,omitempty"`
	Uploaded     int64              `json:"uploaded,omitempty"`
	Parts        []CookieUploadPart `json:"parts,omitempty"`
	Response     map[string]any     `json:"response,omitempty"`
}

type CookieUploadPart struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
	Size       int64  `json:"size,omitempty"`
}

type CookieUploadPartURL struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// CookieUploadBridgeInit starts or continues the 115 Cookie upload init flow.
// If RequiresSign is true, the external uploader must calculate SHA1 for
// RangeStart..RangeEnd and call this method again with SignKey/SignVal.
func (c *Client) CookieUploadBridgeInit(ctx context.Context, opts CookieUploadBridgeInitOptions) (CookieUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opts.Name = strings.TrimSpace(opts.Name)
	opts.SHA1 = strings.ToUpper(strings.TrimSpace(opts.SHA1))
	opts.PreID = strings.ToUpper(strings.TrimSpace(opts.PreID))
	opts.SignKey = strings.TrimSpace(opts.SignKey)
	opts.SignVal = strings.ToUpper(strings.TrimSpace(opts.SignVal))
	if opts.Name == "" {
		return CookieUploadBridgeSession{}, errors.New("upload file name is required")
	}
	if opts.Size <= 0 {
		return CookieUploadBridgeSession{}, errors.New("upload file size is required")
	}
	if len(opts.SHA1) != 40 {
		return CookieUploadBridgeSession{}, errors.New("upload file SHA1 is invalid")
	}
	if opts.PreID != "" && len(opts.PreID) != 40 {
		return CookieUploadBridgeSession{}, errors.New("upload file preid is invalid")
	}
	if opts.TargetCID <= 0 {
		return CookieUploadBridgeSession{}, errors.New("upload target cid is required")
	}
	if opts.SignKey != "" && len(opts.SignVal) != 40 {
		return CookieUploadBridgeSession{}, errors.New("upload sign_val SHA1 is invalid")
	}
	info, err := c.UploadInfo(ctx)
	if err != nil {
		return CookieUploadBridgeSession{}, err
	}
	rapid := RapidUploadOptions{
		Name:      opts.Name,
		Size:      opts.Size,
		SHA1:      opts.SHA1,
		PreID:     opts.PreID,
		TargetCID: opts.TargetCID,
	}
	result, err := c.uploadInit(ctx, rapidUploadPayload(info, rapid, opts.SignKey, opts.SignVal))
	session := cookieUploadBridgeSessionFromInit(opts, result)
	if result.Status == 7 {
		session.RequiresSign = true
		if start, end, parseErr := parseOpenUploadRange(result.SignCheck); parseErr == nil {
			session.RangeStart = start
			session.RangeEnd = end
		}
	}
	if err != nil {
		return session, err
	}
	if session.Reused {
		c.clearCookieListCacheCID(opts.TargetCID)
	}
	session, err = c.rememberCookieBridgeSession(session)
	if err != nil {
		return session, err
	}
	return session, nil
}

func (c *Client) CookieUploadBridgeStartMultipart(ctx context.Context, session CookieUploadBridgeSession) (CookieUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestedPartSize := session.PartSize
	requestedUploadID := strings.TrimSpace(session.UploadID)
	canonical, err := c.loadCookieBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	if canonical.UploadID == "" && requestedUploadID == "" && requestedPartSize > 0 {
		// PartSize is the only client-selected mutable setting before multipart
		// initialization; it is normalized and then pinned in server state.
		session.PartSize = normalizeUploadBridgePartSize(requestedPartSize)
	}
	data := cookieUploadDataFromBridgeSession(session)
	if err := data.validate(); err != nil {
		return session, err
	}
	token, expiresAt, err := c.cookieUploadTokenWithExpiry(ctx)
	if err != nil {
		return session, err
	}
	objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return session, err
	}
	uploadID := strings.TrimSpace(session.UploadID)
	var parts []cookieOSSPart
	var uploaded int64
	if uploadID != "" {
		parts, err = c.cookieOSSListParts(ctx, token, objectURL, bucket, uploadID)
		if err != nil {
			return session, err
		}
		parts, uploaded = cookieUsableParts(parts, session.Size)
	} else {
		uploadID, err = c.cookieOSSMultipartInit(ctx, token, objectURL, bucket)
		if err != nil {
			return session, err
		}
	}
	session.UploadID = uploadID
	session.PartSize = normalizeCookiePartSize(session.PartSize)
	session.Uploaded = uploaded
	session.Parts = cookieUploadPartsFromInternal(parts)
	c.rememberCookieBridgeUploadToken(uploadID, token, expiresAt)
	c.updateCookieBridgeSession(session)
	return session, nil
}

func (c *Client) CookieUploadBridgeResumeMultipart(ctx context.Context, session CookieUploadBridgeSession) (CookieUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadCookieBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	session.SHA1 = strings.ToUpper(strings.TrimSpace(session.SHA1))
	if session.Pickcode == "" && len(session.Callback) == 0 {
		return session, errors.New("resume upload pickcode or callback is required")
	}
	data, err := c.cookieUploadResume(ctx, CookieUploadResumeOptions{
		Pickcode: session.Pickcode,
		FileID:   session.SHA1,
		Size:     session.Size,
		Target:   cookieUploadBridgeTarget(session),
		Callback: session.Callback,
	})
	if err != nil {
		return session, err
	}
	session.Bucket = data.Bucket
	session.Object = data.Object
	session.UploadURL = data.UploadURL
	session.Callback = cloneStringMap(data.Callback)
	session.Pickcode = data.Pickcode
	c.updateCookieBridgeSession(session)
	return c.CookieUploadBridgeStartMultipart(ctx, session)
}

func (c *Client) CookieUploadBridgeListParts(ctx context.Context, session CookieUploadBridgeSession) ([]CookieUploadPart, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadCookieBridgeSession(session)
	if err != nil {
		return nil, 0, err
	}
	session = canonical
	uploadID := strings.TrimSpace(session.UploadID)
	if uploadID == "" {
		return nil, 0, errors.New("upload_id is required")
	}
	data := cookieUploadDataFromBridgeSession(session)
	if err := data.validate(); err != nil {
		return nil, 0, err
	}
	token, err := c.cookieBridgeUploadToken(ctx, uploadID)
	if err != nil {
		return nil, 0, err
	}
	objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return nil, 0, err
	}
	parts, err := c.cookieOSSListParts(ctx, token, objectURL, bucket, uploadID)
	if err != nil {
		return nil, 0, err
	}
	parts, uploaded := cookieUsableParts(parts, session.Size)
	return cookieUploadPartsFromInternal(parts), uploaded, nil
}

func (c *Client) CookieUploadBridgeSignedPartURL(ctx context.Context, session CookieUploadBridgeSession, partNumber int) (CookieUploadPartURL, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadCookieBridgeSession(session)
	if err != nil {
		return CookieUploadPartURL{}, err
	}
	session = canonical
	uploadID := strings.TrimSpace(session.UploadID)
	if uploadID == "" {
		return CookieUploadPartURL{}, errors.New("upload_id is required")
	}
	if err := validateBridgePartNumber(session.Size, session.PartSize, partNumber); err != nil {
		return CookieUploadPartURL{}, err
	}
	data := cookieUploadDataFromBridgeSession(session)
	if err := data.validate(); err != nil {
		return CookieUploadPartURL{}, err
	}
	token, err := c.cookieBridgeUploadToken(ctx, uploadID)
	if err != nil {
		return CookieUploadPartURL{}, err
	}
	objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return CookieUploadPartURL{}, err
	}
	partURL, err := addOSSQuery(objectURL, map[string]string{
		"partNumber": strconv.Itoa(partNumber),
		"uploadId":   uploadID,
	})
	if err != nil {
		return CookieUploadPartURL{}, err
	}
	return CookieUploadPartURL{
		Method:  http.MethodPut,
		URL:     partURL,
		Headers: signOSSHeaders(token, http.MethodPut, partURL, bucket, nil),
	}, nil
}

func (c *Client) CookieUploadBridgeComplete(ctx context.Context, session CookieUploadBridgeSession, parts []CookieUploadPart) (CookieUploadBridgeSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	canonical, err := c.loadCookieBridgeSession(session)
	if err != nil {
		return session, err
	}
	session = canonical
	if strings.TrimSpace(session.UploadID) == "" {
		return session, errors.New("upload_id is required")
	}
	internalParts, err := validateCookieUploadParts(parts, session.Size, session.PartSize)
	if err != nil {
		return session, err
	}
	data := cookieUploadDataFromBridgeSession(session)
	if err := data.validate(); err != nil {
		return session, err
	}
	resp, err := c.cookieOSSMultipartCompleteWithBridgeToken(ctx, data, session.UploadID, internalParts)
	if err != nil && isCookieOSSErrorCode(err, "SignatureDoesNotMatch") {
		c.forgetCookieBridgeUploadToken(session.UploadID)
		return session, fmt.Errorf("restart_required: multipart upload session signature was rejected; restart with a fresh OSS session: %w", err)
	}
	session.Response = resp
	if err != nil {
		return session, err
	}
	c.forgetCookieBridgeUploadToken(session.UploadID)
	c.forgetCookieBridgeSession(session.SessionID)
	session.Uploaded = session.Size
	if session.FileID == 0 {
		session.FileID = firstInt64(resp, "file_id", "fid", "id")
	}
	if session.Pickcode == "" {
		session.Pickcode = FirstString(resp, "pick_code", "pickcode", "pc")
	}
	if session.Pickcode == "" {
		session.Pickcode = data.Pickcode
	}
	c.clearCookieListCacheCID(session.TargetCID)
	return session, nil
}

func (c *Client) cookieOSSMultipartCompleteWithBridgeToken(ctx context.Context, data cookieUploadData, uploadID string, parts []cookieOSSPart) (map[string]any, error) {
	token, err := c.cookieBridgeUploadToken(ctx, uploadID)
	if err != nil {
		return nil, err
	}
	objectURL, bucket, err := cookieOSSObjectURL(token.Endpoint, data)
	if err != nil {
		return nil, err
	}
	return c.cookieOSSMultipartComplete(ctx, token, objectURL, bucket, uploadID, data.Callback, parts)
}

func cookieUploadBridgeSessionFromInit(opts CookieUploadBridgeInitOptions, result UploadInitResult) CookieUploadBridgeSession {
	session := CookieUploadBridgeSession{
		Name:      opts.Name,
		Size:      opts.Size,
		SHA1:      opts.SHA1,
		PreID:     opts.PreID,
		TargetCID: opts.TargetCID,
		Target:    cookieUploadTarget(opts.TargetCID),
		Reused:    result.Reuse,
		Status:    result.Status,
		SignKey:   result.SignKey,
		SignCheck: result.SignCheck,
		FileID:    result.FileID,
		Pickcode:  result.Pickcode,
		Bucket:    result.Bucket,
		Object:    result.Object,
		UploadURL: result.UploadURL,
		Callback:  cloneStringMap(result.Callback),
		PartSize:  cookieUploadDefaultPartSize,
		Response:  result.Response,
	}
	return session
}

func (c *Client) rememberCookieBridgeSession(session CookieUploadBridgeSession) (CookieUploadBridgeSession, error) {
	session.SessionID = strings.TrimSpace(session.SessionID)
	if session.SessionID == "" {
		id, err := newUploadBridgeSessionID()
		if err != nil {
			return session, fmt.Errorf("create upload bridge session: %w", err)
		}
		session.SessionID = id
	}
	session = cloneCookieUploadBridgeSession(session)
	c.bridgeSessionMu.Lock()
	if c.cookieBridgeSessions == nil {
		c.cookieBridgeSessions = map[string]cookieBridgeUploadSession{}
	}
	c.cookieBridgeSessions[session.SessionID] = cookieBridgeUploadSession{
		session:   session,
		expiresAt: time.Now().Add(uploadBridgeSessionTTL),
	}
	c.bridgeSessionMu.Unlock()
	return session, nil
}

func (c *Client) loadCookieBridgeSession(incoming CookieUploadBridgeSession) (CookieUploadBridgeSession, error) {
	if err := requireBridgeSessionID(incoming.SessionID); err != nil {
		return incoming, err
	}
	id := strings.TrimSpace(incoming.SessionID)
	now := time.Now()
	c.bridgeSessionMu.Lock()
	record, ok := c.cookieBridgeSessions[id]
	if ok && bridgeSessionExpired(record.expiresAt, now) {
		delete(c.cookieBridgeSessions, id)
		ok = false
	}
	if ok {
		record.expiresAt = now.Add(uploadBridgeSessionTTL)
		c.cookieBridgeSessions[id] = record
	}
	c.bridgeSessionMu.Unlock()
	if !ok {
		return incoming, errors.New("upload bridge session expired or unknown; restart upload init")
	}
	stored := cloneCookieUploadBridgeSession(record.session)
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

func (c *Client) updateCookieBridgeSession(session CookieUploadBridgeSession) {
	id := strings.TrimSpace(session.SessionID)
	if id == "" {
		return
	}
	session = cloneCookieUploadBridgeSession(session)
	c.bridgeSessionMu.Lock()
	if c.cookieBridgeSessions != nil {
		if record, ok := c.cookieBridgeSessions[id]; ok {
			record.session = session
			record.expiresAt = time.Now().Add(uploadBridgeSessionTTL)
			c.cookieBridgeSessions[id] = record
		}
	}
	c.bridgeSessionMu.Unlock()
}

func (c *Client) forgetCookieBridgeSession(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	c.bridgeSessionMu.Lock()
	delete(c.cookieBridgeSessions, id)
	c.bridgeSessionMu.Unlock()
}

func (c *Client) clearCookieBridgeSessions() {
	c.bridgeSessionMu.Lock()
	c.cookieBridgeSessions = nil
	c.bridgeSessionMu.Unlock()
}

func cloneCookieUploadBridgeSession(session CookieUploadBridgeSession) CookieUploadBridgeSession {
	session.SessionID = strings.TrimSpace(session.SessionID)
	session.Callback = cloneStringMap(session.Callback)
	session.Parts = append([]CookieUploadPart(nil), session.Parts...)
	return session
}

func cookieUploadDataFromBridgeSession(session CookieUploadBridgeSession) cookieUploadData {
	return cookieUploadData{
		Bucket:    strings.TrimSpace(session.Bucket),
		Object:    strings.TrimSpace(session.Object),
		UploadURL: strings.TrimSpace(session.UploadURL),
		Callback:  cloneStringMap(session.Callback),
		Pickcode:  strings.TrimSpace(session.Pickcode),
	}
}

func cookieUploadBridgeTarget(session CookieUploadBridgeSession) string {
	if target := strings.TrimSpace(session.Target); target != "" {
		return target
	}
	if session.TargetCID > 0 {
		return cookieUploadTarget(session.TargetCID)
	}
	return cookieTargetFromCallback(session.Callback)
}

func cookieUploadPartsFromInternal(parts []cookieOSSPart) []CookieUploadPart {
	if len(parts) == 0 {
		return nil
	}
	out := make([]CookieUploadPart, 0, len(parts))
	for _, part := range parts {
		if part.PartNumber <= 0 || strings.TrimSpace(part.ETag) == "" {
			continue
		}
		out = append(out, CookieUploadPart{
			PartNumber: part.PartNumber,
			ETag:       strings.TrimSpace(part.ETag),
			Size:       part.Size,
		})
	}
	return out
}

func cookieUploadPartsToInternal(parts []CookieUploadPart) []cookieOSSPart {
	if len(parts) == 0 {
		return nil
	}
	out := make([]cookieOSSPart, 0, len(parts))
	for _, part := range parts {
		if part.PartNumber <= 0 || strings.TrimSpace(part.ETag) == "" {
			continue
		}
		out = append(out, cookieOSSPart{
			PartNumber: part.PartNumber,
			ETag:       normalizeOSSPartETag(part.ETag),
			Size:       part.Size,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PartNumber < out[j].PartNumber })
	return out
}

func validateCookieUploadParts(parts []CookieUploadPart, total, partSize int64) ([]cookieOSSPart, error) {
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
	return cookieUploadPartsToInternal(parts), nil
}

func (c *Client) rememberCookieBridgeUploadToken(uploadID string, token openUploadToken, expiresAt time.Time) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" || token.AccessKeyID == "" || token.AccessKeySecret == "" || token.SecurityToken == "" {
		return
	}
	c.bridgeUploadTokenMu.Lock()
	if c.bridgeUploadTokens == nil {
		c.bridgeUploadTokens = map[string]cookieBridgeUploadToken{}
	}
	c.bridgeUploadTokens[uploadID] = cookieBridgeUploadToken{token: token, expiresAt: expiresAt}
	c.bridgeUploadTokenMu.Unlock()
}

func (c *Client) cookieBridgeUploadToken(ctx context.Context, uploadID string) (openUploadToken, error) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" {
		return openUploadToken{}, errors.New("upload_id is required")
	}
	now := time.Now()
	c.bridgeUploadTokenMu.Lock()
	if cached, ok := c.bridgeUploadTokens[uploadID]; ok {
		if cookieUploadTokenUsable(cached.token, cached.expiresAt, now) {
			c.bridgeUploadTokenMu.Unlock()
			return cached.token, nil
		}
		delete(c.bridgeUploadTokens, uploadID)
	}
	c.bridgeUploadTokenMu.Unlock()

	token, expiresAt, err := c.cookieUploadTokenWithExpiry(ctx)
	if err != nil {
		return openUploadToken{}, err
	}
	c.rememberCookieBridgeUploadToken(uploadID, token, expiresAt)
	return token, nil
}

func (c *Client) forgetCookieBridgeUploadToken(uploadID string) {
	uploadID = strings.TrimSpace(uploadID)
	if uploadID == "" {
		return
	}
	c.bridgeUploadTokenMu.Lock()
	delete(c.bridgeUploadTokens, uploadID)
	c.bridgeUploadTokenMu.Unlock()
}
