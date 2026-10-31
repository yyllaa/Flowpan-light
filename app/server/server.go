package server

import (
	"context"
	"net/http"
	"path"
	"sync"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
	"flowpan/app/emby"
	"flowpan/app/pluginhost"
	"flowpan/app/pluginjobs"
	"flowpan/app/plugins"
	"flowpan/app/service"
)

type server struct {
	audiobookshelfAuth     *audiobookshelfAuth
	audiobookshelfSocket   *audiobookshelfSocket
	audiobookshelfPlayback *audiobookshelfPlayback
	audiobookMu            sync.Mutex
	audiobookLibrary       *audiobook.Store
	audiobookScan          audiobookScanManager
	audiobookSchedule      intervalScheduleState
	home                   string
	paths                  core.Paths
	mux                    *http.ServeMux

	runtime              serverRuntimeState
	baseURL              string
	runtimeLogFile       string
	runtimeLogMu         sync.Mutex
	runtimeLogNoise      runtimeLogNoise
	runtimeLogThrottleMu sync.Mutex
	runtimeLogThrottle   map[string]time.Time
	authMu               sync.Mutex
	authSessions         map[string]authSession
	pluginStoreMu        sync.Mutex
	pluginStore          *plugins.Store
	pluginQueueMu        sync.Mutex
	pluginJobs           *pluginjobs.Queue
	pluginHostMu         sync.Mutex
	pluginHost           *pluginhost.Host
	flowpanMu            sync.Mutex
	flowpan              *service.Flowpan
	fuseControlMu        sync.Mutex
	fuseStop             func() error
	fuseMu               sync.Mutex
	fuseActive           *service.FuseConfig
	fuseVolume           *service.FuseVolume
	fuseError            string
	files                fileBrowserState
	fntv                 fntvRuntime
	embyProxyMu          sync.Mutex
	embyProxy            *http.Server
	embyProxyHandler     *emby.Proxy
	embyProxyClose       func() error
	embyProxyPort        int
	embyNotifyMu         sync.Mutex
	embyNotifySeen       map[string]time.Time
	embyNotifyBatches    map[string]*embyNotifyBatch
	incrementalRuntimeState
	strmNotifyMu                 sync.Mutex
	strmNotifyPending            bool
	strmNotifyRunning            bool
	pluginSchedule               pluginScheduleState
	pluginTaskMu                 sync.Mutex
	pluginTaskSem                chan struct{}
	pluginActionRunning          map[string]string
	pluginTaskSeq                int64
	pluginTasks                  []pluginTaskRecord
	telegramPollMu               sync.Mutex
	telegramPollCancel           context.CancelFunc
	telegramPollToken            string
	telegramPollLastConflictLog  time.Time
	telegramPollLastFailureLog   time.Time
	interactionTaskSem           chan struct{}
	interactionSessionMu         sync.Mutex
	interactionSessionLocks      map[string]*sync.Mutex
	strmTaskMu                   sync.Mutex
	strmTasks                    map[string]bool
	dashboardStrmMu              sync.Mutex
	dashboardStrmRefreshMu       sync.Mutex
	dashboardStrmPath            string
	dashboardStrmCache           dashboardStrmStats
	dashboardStrmCachedAt        time.Time
	dashboardEmbyMu              sync.Mutex
	dashboardEmbyRefreshMu       sync.Mutex
	dashboardEmbyCache           dashboardEmbyStats
	dashboardEmbyCachedAt        time.Time
	dashboardEmbySummaryMu       sync.Mutex
	dashboardEmbySummaryCache    dashboardEmbySummary
	dashboardEmbySummaryCachedAt time.Time
	dashboardNetworkMu           sync.Mutex
	dashboardNetworkLast         dashboardNetworkStats
	dashboardNetworkAt           time.Time
}

type coreConfigData struct {
	Basic                 service.BasicConfigPayload `json:"basic"`
	OpenAPIStatus         openAPIStatus              `json:"openapi_status"`
	MainAccountConfigured bool                       `json:"main_account_configured"`
}

type openAPIStatus struct {
	Enabled          bool  `json:"enabled"`
	TokenExpiresTime int64 `json:"token_expires_time"`
}

type httpProxyProbeRequest struct {
	HTTPProxy string `json:"HTTP_PROXY"`
}

type aiRecognitionProbeRequest struct {
	Input string `json:"input"`
}

type cloudResponse struct {
	Code int         `json:"code"`
	Data interface{} `json:"data"`
	Msg  string      `json:"msg,omitempty"`
}

type dirListData struct {
	Current       string    `json:"current"`
	CurrentID     int64     `json:"current_id,omitempty"`
	CurrentIDText string    `json:"current_id_text,omitempty"`
	ParentID      int64     `json:"parent_id,omitempty"`
	ParentIDText  string    `json:"parent_id_text,omitempty"`
	Parent        string    `json:"parent"`
	Items         []dirItem `json:"items"`
}

type dirItem struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Type         string `json:"type"`
	IsDir        bool   `json:"is_dir"`
	ID           int64  `json:"id,omitempty"`
	IDText       string `json:"id_text,omitempty"`
	ParentID     int64  `json:"parent_id,omitempty"`
	ParentIDText string `json:"parent_id_text,omitempty"`
	Size         int64  `json:"size,omitempty"`
	SizeText     string `json:"size_text,omitempty"`
	Pickcode     string `json:"pickcode,omitempty"`
	SHA1         string `json:"sha1,omitempty"`
	UpdateTime   int64  `json:"update_time,omitempty"`
	ModifiedAt   string `json:"modified_at,omitempty"`
}

func newServer(home string, baseURL string) (*server, error) {
	paths, err := core.NewPaths(home)
	if err != nil {
		return nil, err
	}
	s := &server{
		home:                    home,
		paths:                   paths,
		mux:                     http.NewServeMux(),
		runtime:                 newServerRuntimeState(),
		baseURL:                 baseURL,
		runtimeLogFile:          path.Join(paths.LogsDir, "flowpan.log"),
		authSessions:            map[string]authSession{},
		interactionTaskSem:      make(chan struct{}, 2),
		interactionSessionLocks: map[string]*sync.Mutex{},
		pluginTaskSem:           make(chan struct{}, 3),
		pluginActionRunning:     map[string]string{},
		embyNotifySeen:          map[string]time.Time{},
		embyNotifyBatches:       map[string]*embyNotifyBatch{},
	}
	s.audiobookshelfAuth = newAudiobookshelfAuth(paths)
	s.audiobookshelfSocket = newAudiobookshelfSocket(s.audiobookshelfAuth)
	s.audiobookshelfPlayback = s.newAudiobookshelfPlaybackHandler()
	if webDir := s.webDiskDir(); webDir != "" {
		removeObsoleteWebAssets(webDir)
	}
	s.recoverPluginTasks()
	s.wakeFileTasks()
	s.routes()
	return s, nil
}

func (s *server) flowpanService() (*service.Flowpan, error) {
	s.flowpanMu.Lock()
	defer s.flowpanMu.Unlock()
	if s.flowpan != nil {
		return s.flowpan, nil
	}
	flowpan, err := service.New(s.home)
	if err != nil {
		return nil, err
	}
	flowpan.SetLogger(s.appendRuntimeLog)
	s.flowpan = flowpan
	return flowpan, nil
}

func New(home string) (http.Handler, error) {
	s, err := newServer(home, "")
	if err != nil {
		return nil, err
	}
	return s.handler(), nil
}

func Serve(addr string, home string) error {
	if addr == "" {
		addr = ":8080"
	}
	baseURL := schedulerBaseURL(addr)
	s, err := newServer(home, baseURL)
	if err != nil {
		return err
	}
	defer s.close()
	_, err = s.startFuse()
	if err != nil {
		s.fuseError = err.Error()
		s.appendRuntimeLog("[fuse] 挂载失败：%s", err)
	}
	defer s.stopFuseRuntime()
	if err := s.syncEmbyProxy(); err != nil {
		return err
	}
	if err := s.syncFNTVProxy(); err != nil {
		s.appendRuntimeLog("[fntv] 代理启动失败：%s", err)
	}
	s.startIncrementalScheduler()
	s.startAudiobookScheduler()
	if _, err = s.pluginQueue(); err != nil {
		return err
	}
	s.startPluginScheduler()
	s.startPluginEventRelay()
	s.syncTelegramPoller()
	s.syncWeComMenuOnStart()
	s.appendRuntimeLog("[system] Flowpan 服务已启动 addr=%s", addr)
	s.startStartupSelfCheck(addr)
	s.startMain115PlaybackKeepalive()
	return serveFuseAware(&http.Server{
		Addr:              addr,
		Handler:           s.handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	})
}

func (s *server) close() {
	s.audiobookScan.Close()
	if s.audiobookshelfSocket != nil {
		s.audiobookshelfSocket.Close()
	}
	s.fntv.mu.Lock()
	s.stopFNTVProxyLocked()
	s.fntv.mu.Unlock()
	s.stopTelegramPoller()
	s.runtime.stop()
	s.pluginQueueMu.Lock()
	if s.pluginJobs != nil {
		s.pluginJobs.Close()
		s.pluginJobs = nil
	}
	s.pluginQueueMu.Unlock()
	s.audiobookMu.Lock()
	if s.audiobookLibrary != nil {
		_ = s.audiobookLibrary.Close()
		s.audiobookLibrary = nil
	}
	s.audiobookMu.Unlock()

	s.pluginStoreMu.Lock()
	pluginStore := s.pluginStore
	s.pluginStore = nil
	s.pluginStoreMu.Unlock()
	if pluginStore != nil {
		_ = pluginStore.Close()
	}
	s.embyProxyMu.Lock()
	s.stopEmbyProxyLocked()
	s.embyProxyMu.Unlock()
	s.flushRuntimeLogNoise(true)
}

func (s *server) routes() {
	s.registerPlatformRoutes()
	s.registerAudiobookRoutes()
	s.registerMediaRoutes()
}

func (s *server) handleCoreConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAPIOK(w, coreConfigData{
			Basic:                 flowpan.BasicConfig(),
			MainAccountConfigured: flowpan.Main115Configured(),
			OpenAPIStatus: openAPIStatus{
				Enabled:          flowpan.OpenAPIEnabled(),
				TokenExpiresTime: flowpan.OpenAccessTokenExpiresAt(),
			},
		})
	case http.MethodPost:
		var payload coreConfigData
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		if err := flowpan.SaveBasicConfig(payload.Basic); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, nil, "\u914d\u7f6e\u4fdd\u5b58\u6210\u529f")
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (s *server) handleAIConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfig[service.AIConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.AIConfig() },
		func(flowpan *service.Flowpan, payload service.AIConfigPayload) (any, error) {
			return flowpan.SaveAIConfig(payload)
		},
		"AI 配置已保存",
	)
}

func (s *server) handleAIProviders(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	writeAPIOK(w, map[string]any{"providers": service.AIDirectoryProviders()})
}

func (s *server) handleAIModels(w http.ResponseWriter, r *http.Request) {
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
	var payload service.AIModelListRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	writeAPIOK(w, flowpan.ListAIModels(r.Context(), payload))
}

func (s *server) handleCoreHTTPProxyProbe(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload httpProxyProbeRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.ProbeTMDBHTTPProxy(r.Context(), payload.HTTPProxy)
	if err != nil {
		writeJSON(w, http.StatusOK, cloudResponse{Code: 400, Data: result, Msg: err.Error()})
		return
	}
	writeAPIOK(w, result, "TMDB 延迟检测完成")
}

func (s *server) handleCoreNetworkTest(w http.ResponseWriter, r *http.Request) {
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
	writeAPIOK(w, flowpan.ProbeNetworkEnvironment(r.Context()), "网络测试完成")
}

func (s *server) handleCoreAIRecognitionTest(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload aiRecognitionProbeRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeAPIOK(w, flowpan.ProbeAIRecognition(r.Context(), payload.Input), "AI 识别测试完成")
}

func (s *server) audiobookService() (*audiobook.Store, error) {
	s.audiobookMu.Lock()
	defer s.audiobookMu.Unlock()
	if s.audiobookLibrary != nil {
		return s.audiobookLibrary, nil
	}
	library, err := audiobook.Open(s.paths.ConfigDir)
	if err != nil {
		return nil, err
	}
	s.audiobookLibrary = library
	return library, nil
}
