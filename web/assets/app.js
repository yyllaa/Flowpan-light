(function () {
  const { createApp } = Vue;
  // Count requests by their actual function, not by the feature that issued them.
  const apiCallFunctions = [
    [/\/(?:open\/upload\/(?:init|get_token|resume)|app\/uploadinfo|[34]\.0\/(?:initupload|resumeupload|gettoken)\.php)$/, "上传"],
    [/\/(?:ufile\/(?:downurl|download)|files\/down(?:files|folders))$/, "下载/播放"],
    [/\/(?:behavior\/detail)$/, "事件增量"],
    [/\/(?:files\/index_info|open\/user\/info)$/, "账号信息"],
    [/\/(?:files\/getid|category\/get|open\/folder\/get_info|files\/file)$/, "文件信息"],
    [/\/(?:files|open\/ufile\/files)$/, "目录读取"],
    [/\/(?:files|open\/ufile)\/search$/, "搜索"],
    [/\/(?:files\/add|(?:open\/)?folder\/add)$/, "新建目录"],
    [/\/(?:files|open\/ufile)\/copy$/, "复制"],
    [/\/(?:files|open\/ufile)\/move$/, "移动"],
    [/\/files\/batch_rename$/, "重命名"],
    [/\/(?:open\/ufile\/update|folder\/update)$/, "文件属性修改"],
    [/\/(?:rb\/delete|open\/ufile\/delete)$/, "删除"],
    [/\/(?:open\/)?rb(?:\/(?:list|del|secret_del|clean|revert))?$/, "回收站"],
    [/\/share\/receive$/, "分享转存"],
    [/\/share\//, "分享"],
    [/\/(?:lixianssp|offline)(?:\/|$)/, "离线下载"],
    [/\/(?:open\/video|files\/video|files\/is_transcoded|movies)(?:\/|$)/, "视频/字幕"],
    [/\/files\/music(?:\/|$)/, "音乐信息"],
    [/\/files\/star$/, "收藏"],
    [/\/(?:files\/move_check_conflict|files\/get_repeat_sha)$/, "文件校验"],
    [/\/(?:login|login_log|oauth)(?:\/|$)/, "登录/授权"],
  ];
  function apiCallFunctionLabel(pathKey) {
    const endpoint = String(pathKey || "").replace(/^[a-z]+\s+/i, "").split(/[?#]/, 1)[0].toLowerCase();
    const path = endpoint.replace(/^https?:\/\/[^/]+/, "").replace(/\/+$/, "") || "/";
    const match = apiCallFunctions.find(([pattern]) => pattern.test(path));
    return match ? match[1] : "其他请求";
  }
  const {
    deviceOptions,
    normalizeLoginDevice,
    mediaExtOptions,
    defaultMediaExts,
    normalizeMediaExtToken,
    normalizeMediaExts,
    mediaExtsToArray,
    readLocalState,
    writeLocalState,
    createQRCodeLoginFlow,
  } = window.FlowpanPanelUtils;
  const embyPanel = window.FlowpanEmby || {};
  const fntvPanel = window.FlowpanFNTV || {};
  const embyDashboard = window.FlowpanEmbyDashboard || {};
  const sub115Pool = window.FlowpanSub115Pool || {};
  const transferPanel = window.FlowpanTransferPanel || {};
  const audiobookPanel = window.FlowpanAudiobookPanel || {};
  const fusePanel = window.FlowpanFusePanel || {};
  const filesPanel = window.FlowpanFilesPanel || {};
  const organizePanel = window.FlowpanOrganizePanel || {};
  const pluginPanel = window.FlowpanPluginPanel || {};
  const interactionPanel = window.FlowpanInteractionPanel || {};
  const moduleErrors = {};
  const checkPanelOptionConflicts = /^(localhost|127\.0\.0\.1|\[?::1\]?)$/.test(
    (window.location && window.location.hostname) || ""
  );
  let rootVm = null;
  const navigation = window.FlowpanNavigation || {};
  const navNames = navigation.navNames || ["dashboard", "transfer", "organize", "strm", "fuse", "emby", "sub115Pool", "plugin", "core", "logs"];
  const navNameSet = new Set(navNames);
  const navPathByName = navigation.navPathByName || {
    dashboard: "/dashboard",
    core: "/core",
    strm: "/strm",
    fuse: "/fuse",
    transfer: "/transfer",
    organize: "/organize",
    emby: "/emby",
    sub115Pool: "/accounts",
    plugin: "/plugin",
    logs: "/logs",
  };

  const moduleLabels = navigation.moduleLabels || {};
  const moduleDescriptions = navigation.moduleDescriptions || {};

  function moduleLabel(name) {
    return moduleLabels[name] || "页面模块";
  }

  function normalizeNavName(value) {
    if (value === "uploads") return "files";
    if (value === "interaction" || value === "fntv") {
      return "core";
    }
    return navNameSet.has(value) ? value : "dashboard";
  }

  function navFromPath() {
    const pathname = (window.location.pathname || "/").replace(/\/+$/, "") || "/";
    if (pathname === "/") {
      return "";
    }
    const name = decodeURIComponent(pathname.slice(1)).split("/")[0];
    if (name === "uploads") return "files";
    if (name === "audiobooks") return "audiobook";
    if (name === "interaction" || name === "fntv") {
      return "core";
    }
    if (name === "accounts" || name === "sub115-pool") {
      return "dashboard";
    }
    return navNameSet.has(name) ? name : "";
  }

  function isAccountRoutePath() {
    const pathname = (window.location.pathname || "/").replace(/\/+$/, "") || "/";
    const name = pathname === "/" ? "" : decodeURIComponent(pathname.slice(1)).split("/")[0];
    return name === "accounts" || name === "sub115-pool";
  }

  function syncNavPath(name, replace) {
    if (!window.history || !window.history.pushState) {
      return;
    }
    const nextPath = navPathByName[normalizeNavName(name)] || navPathByName.dashboard;
    if (window.location.pathname === nextPath) {
      return;
    }
    const nextURL = nextPath + window.location.search + window.location.hash;
    if (replace) {
      window.history.replaceState({ flowpanNav: name }, "", nextURL);
    } else {
      window.history.pushState({ flowpanNav: name }, "", nextURL);
    }
  }

  function errorMessage(error) {
    if (error && error.message) {
      return error.message;
    }
    return String(error || "未知错误");
  }

  function csrfToken() {
    const prefix = "flowpan_csrf=";
    const entry = document.cookie.split(";").map((value) => value.trim()).find((value) => value.startsWith(prefix));
    return entry ? decodeURIComponent(entry.slice(prefix.length)) : "";
  }

  function withCSRFHeader(headers, method, url) {
    if (["GET", "HEAD", "OPTIONS"].includes(String(method || "GET").toUpperCase()) || !String(url || "").startsWith("/api/")) {
      return headers;
    }
    const token = csrfToken();
    if (!token) {
      return headers;
    }
    const nextHeaders = new Headers(headers || {});
    nextHeaders.set("X-Flowpan-CSRF", token);
    return nextHeaders;
  }

  function reportModuleError(name, error) {
    const key = name || "app";
    moduleErrors[key] = errorMessage(error);
    if (window.console && window.console.error) {
      window.console.error("[flowpan][" + key + "]", error);
    }
  }

  const mainQRCodeLoginFlow = createQRCodeLoginFlow({
    timerKey: "pollTimer",
    pollMethod: "pollQRCode",
    intervalGuard() {
      return this.accountLoginActive && this.accountProvider === "115";
    },
    start: {
      tokenKey: "qrToken",
      reset: {
        qrToken: null,
        qrImage: "",
        qrContent: "",
      },
      statusKey: "qrStatus",
      loadingKey: "qrLoading",
      readyStatus: "请使用115扫码",
      successNotice: "二维码已生成，请在 115 中扫码。",
      beforeRequest() {
        return this.saveConfig({ quiet: true });
      },
      request() {
        return this.requestJSON(
          "/api/cloud/login_qrcode?device=" + encodeURIComponent(this.form.DEVICE_TYPE),
        );
      },
      render(data) {
        return this.renderQRCode(data.qrcode || "");
      },
    },
    poll: {
      pollingKey: "qrPolling",
      statusKey: "qrStatus",
      canRun() {
        return !!this.qrToken && !this.qrBinding && !this.qrPolling && !document.hidden && this.accountLoginActive && this.accountProvider === "115";
      },
      request() {
        return this.requestJSON("/api/cloud/check_qrcode", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            uid: this.qrToken.uid,
            time: this.qrToken.time,
            sign: this.qrToken.sign,
          }),
        });
      },
      async handle(data, payload) {
        const status = Number(data.status);
        switch (status) {
          case 0:
            this.qrStatus = "等待确认";
            break;
          case 1:
            this.qrStatus = "扫码成功，等待设备确认";
            break;
          case 2:
            this.qrStatus = "已确认登录，开始写入Cookie";
            this.stopPolling();
            await this.bindDevice();
            break;
          case -1:
            this.qrStatus = "二维码已失效";
            this.stopPolling();
            this.showNotice("二维码已失效，请重新扫码。", "warning");
            break;
          case -2:
            this.qrStatus = "二维码已取消";
            this.stopPolling();
            this.showNotice("登录已取消。", "warning");
            break;
          default:
            if (payload.data.msg) {
              this.qrStatus = String(payload.data.msg);
            }
        }
      },
    },
  });

  function escapeHTML(value) {
    return String(value || "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function moduleData(name, module) {
    if (!module || typeof module.data !== "function") {
      return {};
    }
    try {
      return module.data() || {};
    } catch (error) {
      reportModuleError(name, error);
      return {};
    }
  }

  function mergePanelOptions(type, entries) {
    const merged = {};
    const owners = {};
    entries.forEach(([name, options]) => {
      Object.keys(options || {}).forEach((key) => {
        if (checkPanelOptionConflicts && Object.prototype.hasOwnProperty.call(merged, key)) {
          throw new Error(`[flowpan] duplicate panel ${type} "${key}": ${owners[key]} and ${name}`);
        }
        merged[key] = options[key];
        owners[key] = name;
      });
    });
    return merged;
  }

  function fallbackSectionTemplate(name, label, message) {
    if (message) {
      moduleErrors[name] = message;
    }
    return `
          <section v-else-if="activeNav === '${name}'" class="config-panel module-error-panel">
            <div class="module-error-card">
              <strong>${label}加载失败</strong>
              <p>{{ moduleErrors.${name} || "该页面模块异常，其他页面不受影响。" }}</p>
              <div class="module-error-actions">
                <button class="button primary" type="button" @click="retryActivePanel()">重试</button>
                <button class="button" type="button" @click="setActiveNav('dashboard')">返回仪表盘</button>
              </div>
            </div>
          </section>`;
  }

  function safeTemplate(template) {
    return template || "";
  }

  function safeSectionTemplate(name, label, template, fallback) {
    if (!template) {
      return fallback || fallbackSectionTemplate(name, label, "模块脚本未加载");
    }
    return template;
  }

  function inferModuleName(instance) {
    const proxy = instance && instance.proxy;
    if (proxy && proxy.activeNav) {      return proxy.activeNav;
    }
    return "app";
  }

  function renderFatalError(error) {
    const target = document.getElementById("app");
    if (!target) {
      return;
    }
    target.innerHTML =
      '<div class="layout"><main class="main"><section class="config-panel module-error-panel">' +
      '<div class="module-error-card"><strong>前端加载失败</strong><p>' +
      escapeHTML(errorMessage(error)) +
      '</p><div class="module-error-actions"><button class="button primary" type="button" onclick="window.location.reload()">刷新页面</button></div></div>' +
      "</section></main></div>";
  }

  const transferNavTemplate = safeTemplate(transferPanel.navTemplate);
  const filesNavTemplate = safeTemplate(filesPanel.navTemplate);
  const filesSectionTemplate = safeSectionTemplate("files", "文件浏览", filesPanel.sectionTemplate);
  const audiobookNavTemplate = safeTemplate(audiobookPanel.navTemplate);
  const audiobookSectionTemplate = safeSectionTemplate("audiobook", "有声书", audiobookPanel.sectionTemplate);
  const audiobookPlayerTemplate = safeTemplate(audiobookPanel.playerTemplate);
  const fuseNavTemplate = safeTemplate(fusePanel.navTemplate);
  const fuseSectionTemplate = safeSectionTemplate("fuse", "挂载配置", fusePanel.sectionTemplate);
  const organizeNavTemplate = safeTemplate(organizePanel.navTemplate);
  const interactionCoreTemplate = safeTemplate(interactionPanel.coreTemplate);
  const embyNavTemplate = safeTemplate(embyPanel.navTemplate);
  const fntvCoreTemplate = safeTemplate(fntvPanel.coreTemplate);
  const embyDashboardTemplate = safeTemplate(embyDashboard.template);
  const transferSectionTemplate = safeSectionTemplate("transfer", "转存下载", transferPanel.sectionTemplate);
  const organizeSectionTemplate = safeSectionTemplate("organize", "整理", organizePanel.sectionTemplate);
  const embySectionTemplate = safeSectionTemplate("emby", "Emby代理", embyPanel.sectionTemplate);
  const sub115PoolSectionTemplate = safeSectionTemplate("sub115Pool", "账号", sub115Pool.sectionTemplate);
  const pluginFallbackSectionTemplate = `
          <section v-else-if="activeNav === 'plugin'" class="config-panel">
            <div class="empty-state">插件待接入。</div>
          </section>`;
  const pluginSectionTemplate = safeSectionTemplate("plugin", "插件", pluginPanel.sectionTemplate, pluginFallbackSectionTemplate);
  const embyDashboardDefaultStats = embyDashboard.defaultStats || {};
  const embyDefaultForm = embyPanel.defaultForm || {
    enabled: false,
    target_url: "",
    api_key: "",
    playback_mode: "redirect",
    user_playback_rules: [],
    bypass_lavf_probe: false,
    port: 8081,
    notify_token: "",
    notify_url: "",
    recent_watched_limit: 16,
    recently_added_limit: 16,
  };
  const { clonePlain: cloneForm } = window.FlowpanPanelUtils;

  function normalizeEmbyDashboardLimit(value) {
    const parsed = Number.parseInt(value, 10);
    if (!Number.isFinite(parsed) || parsed <= 0) {
      return 16;
    }
    return Math.min(64, Math.max(1, parsed));
  }

  function buildEmbyForm(data) {
    data = data || {};
    return {
      enabled: !!data.enabled,
      target_url: data.target_url || "",
      api_key: data.api_key || "",
      playback_mode: data.playback_mode === "proxy" ? "proxy" : "redirect",
      user_playback_rules: typeof embyPanel.normalizeUserPlaybackRules === "function"
        ? embyPanel.normalizeUserPlaybackRules(data.user_playback_rules)
        : [],
      bypass_lavf_probe: !!data.bypass_lavf_probe,
      port: Number(data.port || embyDefaultForm.port || 8081),
	  notify_token: data.notify_token || "",
	  notify_url: data.notify_url || "",
	  recent_watched_limit: normalizeEmbyDashboardLimit(data.recent_watched_limit || embyDefaultForm.recent_watched_limit),
      recently_added_limit: normalizeEmbyDashboardLimit(data.recently_added_limit || embyDefaultForm.recently_added_limit),
    };
  }

  const defaultAIForm = {
    provider: "",
    base_url_preset: "",
    openai_base_url: "",
    openai_model: "",
    openai_api_key: "",
    openai_wire_api: "chat_completions",
    openai_reasoning_effort: "",
    openai_disable_response_storage: false,
    openai_use_proxy: false,
    primary: null,
    fallbacks: [],
    timeout_ms: 30000,
    summary_timeout_ms: 18000,
    cooldown_seconds: 90,
  };

  function savedNav() {
    try {
      const pathNav = navFromPath();
      if (pathNav) {
        return pathNav;
      }
      const value = readLocalState("flowpan.activeNav", "");
      const nav = normalizeNavName(value);
      return nav === "sub115Pool" ? "dashboard" : nav;
    } catch (error) {
      return "dashboard";
    }
  }


  const flowpanApp = createApp({
	components: { PluginJobs:window.FlowpanPluginExtensions && window.FlowpanPluginExtensions.Jobs, PluginMarket:window.FlowpanPluginExtensions && window.FlowpanPluginExtensions.Market, PluginContributions:window.FlowpanPluginExtensions && window.FlowpanPluginExtensions.Contributions, Re0Plugin: window.FlowpanRE0Plugin, PluginHostGrid: window.FlowpanPluginFramework && window.FlowpanPluginFramework.Grid, PluginWindow: window.FlowpanPluginFramework && window.FlowpanPluginFramework.Dialog },
    data() {
      return {
        activeNav: savedNav(),
        moduleErrors: { ...moduleErrors },
        auth: { checked: false, configured: false, authenticated: false, username: "" },
        authForm: { username: "", password: "", remember: false, currentPassword: "", newUsername: "", newPassword: "" },
        authSaving: false,
        authMessage: "",
        authBackgroundUrl: "/api/auth/background",
        authBackgroundTimer: null,
        authBackgroundPreloader: null,
        authBackgroundRequestID: 0,
        authBackgroundObjectURL: "",
        authWallpaperMeta: { source: "", title: "", overview: "" },
        saving: false,
        checking: false,
        proxyChecking: false,
        proxyProbeStatus: "",
        proxyProbeOK: false,
        coreSaving: false,
	        updateStatus: null,
	        updatePackageFile: null,
	        updateInstalling: false,
	        updateMessage: "",
	        restartSubmitting: false,
        restartConfirmVisible: false,
        userMenuOpen: false,
        authSettingsModal: false,
        networkTestOpen: false,
        networkTesting: false,
        networkTestResults: [],
        networkTestDurationMS: 0,
        networkTestError: "",
        networkTestAt: "",
        aiRecognitionTesting: false,
        aiRecognitionInput: "西虹市首富",
        aiRecognitionResult: null,
        aiRecognitionError: "",
        aiRecognitionAt: "",
        aiForm: { ...defaultAIForm },
        aiProviders: [],
        aiProviderModels: [],
        aiProvidersLoading: false,
        aiModelsLoading: false,
        aiModelCustomMode: false,
        aiModelRefreshMessage: "",
        aiSaving: false,
        aiConfigModal: false,
        namingRulesModal: false,
        tmdbConfigModal: false,
        proxyConfigModal: false,
        embyConfigModal: false,
        qrLoading: false,
        qrBinding: false,
        qrPolling: false,
        notice: "",
        noticeType: "warning",
        noticeTimer: null,
        dashboardTimer: null,
        apiBreakdownModal: false,
        form: {
          COOKIE_FILE_PATH: "/config/115-cookies.txt",
          DEVICE_TYPE: "alipaymini",
          API_WAIT_TIME: 1,
          HTTP_PROXY: "",
          USE_OPEN_API: false,
          M115_APP_ID: 100195129,
          EXTERNAL_API_ENABLED: false,
          EXTERNAL_API_TOKEN: "",
          EXTERNAL_API_SCOPES: "read,write,upload,delete",
        },
        strmForm: {
          enabled: false,
          local_path: "",
          pan_path: "",
          media_exts: defaultMediaExts,
          download_subtitles: false,
          download_metadata: false,
          download_images: false,
          request_interval: 1.5,
          incremental_interval_minutes: 0,
          event_notify_token: "",
          event_notify_url: "",
          url_format: "pickcode",
          url_encode: false,
          clean_on_pan_path_change: false,
          internal_base_url: "",
          url_prefix: "",
        },
        embyForm: cloneForm(embyDefaultForm),
        originalForm: null,
        strmSaving: false,
        embySaving: false,
        strmGenerating: false,
        strmIncrementing: false,
        strmAssetDownloading: false,
        strmResult: null,
        strmStatus: { tasks: {} },
        strmStatusPollTimer: null,
        strmExtSearch: "",
        strmExtOpen: false,
        strmMediaExtExpanded: false,
        dirPicker: {
          visible: false,
          type: "local",
          scope: "strm",
          title: "",
          field: "",
          current: "",
          currentId: "",
          parentId: "",
          parent: "",
          items: [],
          loading: false,
          actionLoading: false,
          error: "",
          requestId: 0,
          accountId: "",
        },
        dirPickerNameDialog: {
          visible: false,
          mode: "mkdir",
          title: "",
          name: "",
          item: null,
          error: "",
        },
        dirPickerCache: {},
        dirPickerCacheTtl: 5 * 60 * 1000,
        dashboard: {
          loading: false,
          refreshing: false,
          data: null,
          error: "",
        },
        loginInfo: null,
        accountProvider: "115",
        accountLoginActive: false,
        accountRouteModalPending: isAccountRoutePath(),
        accountPickerActive: true,
        qrToken: null,
        qrImage: "",
        qrContent: "",
        qrStatus: "等待生成二维码",
        pollTimer: null,
        deviceOptions,
        mediaExtOptions,
        ...mergePanelOptions("data", [
        ["audiobook", moduleData("audiobook", audiobookPanel)],
          ["sub115Pool", moduleData("sub115Pool", sub115Pool)],
          ["transfer", moduleData("transfer", transferPanel)],
          ["files", moduleData("files", filesPanel)],
          ["fuse", moduleData("fuse", fusePanel)],
          ["organize", moduleData("organize", organizePanel)],
          ["emby", moduleData("emby", embyPanel)],
          ["fntv", moduleData("fntv", fntvPanel)],
          ["interaction", moduleData("interaction", interactionPanel)],
          ["plugin", moduleData("plugin", pluginPanel)],
        ]),
      };
    },
    computed: {
      ...mergePanelOptions("computed", [
        ["audiobook", audiobookPanel.computed],
        ["embyDashboard", embyDashboard.computed],
        ["emby", embyPanel.computed],
        ["fntv", fntvPanel.computed],
        ["sub115Pool", sub115Pool.computed],
        ["transfer", transferPanel.computed],
        ["files", filesPanel.computed],
        ["fuse", fusePanel.computed],
        ["organize", organizePanel.computed],
        ["interaction", interactionPanel.computed],
        ["plugin", pluginPanel.computed],
      ]),
      activePanelKey() {
        return this.activeNav || "app";
      },
      activePanelTitle() {
        return moduleLabel(this.activePanelKey);
      },
      activePanelDescription() {
        return moduleDescriptions[this.activePanelKey] ?? "管理当前模块配置与运行状态";
      },
      activePanelError() {
        return this.moduleErrors[this.activePanelKey] || "";
      },
      authBackgroundStyle() {
        const url = this.authBackgroundUrl || "/api/auth/background";
        return {
          backgroundImage: `linear-gradient(115deg, rgba(15, 23, 42, 0.76), rgba(15, 23, 42, 0.42)), url("${url}")`,
          backgroundPosition: "center center",
          backgroundSize: "cover",
          backgroundRepeat: "no-repeat",
        };
      },
      hasLoginInfo() {
        return !!(this.loginInfo && (this.loginInfo.configured || this.loginInfo.user_id));
      },
      dashboardStats() {
        return this.dashboard.data || {
          strm: {},
          
          system: {},
          space: {},
          api_calls: {},
          emby: embyDashboardDefaultStats,
        };
      },
      embyNotifyURL() {
        const raw = this.embyForm && this.embyForm.notify_url ? String(this.embyForm.notify_url).trim() : "";
        if (!raw) {
          return "";
        }
        const base = raw.split("?")[0];
        const token = this.embyForm && this.embyForm.notify_token ? String(this.embyForm.notify_token).trim() : "";
        return token ? base + "?token=" + encodeURIComponent(token) : base;
      },
      dashboardPathText() {
        const strm = this.dashboardStats.strm || {};
        return strm.path || "未配置本地目录";
      },
      dashboardFuse() {
        return this.dashboardStats.fuse || null;
      },
      dashboardFuseStatus() {
        const fuse = this.dashboardFuse;
        if (!fuse) return { label: "等待读取", tone: "idle" };
        if (fuse.mounted) return { label: fuse.apply_required ? "已挂载 · 待应用" : "已挂载", tone: fuse.error || fuse.apply_required ? "pending" : "mounted" };
        if (fuse.error) return { label: "挂载异常", tone: "error" };
        if (!fuse.enabled) return { label: "未启用", tone: "idle" };
        if (!fuse.supported) return { label: "当前平台未挂载", tone: "idle" };
        if (fuse.apply_required) return { label: "待应用", tone: "pending" };
        return { label: "未挂载", tone: "idle" };
      },
      apiCallBreakdownRows() {
        const apiCalls = this.dashboardStats.api_calls || {};
        const rows = [];
        const add = (account, values) => Object.entries(values || {}).forEach(([path, value]) => {
          const count = Number(value);
          if (Number.isFinite(count) && count > 0) {
            rows.push({ account, path, key: JSON.stringify([account, path]), count });
          }
        });
        Object.entries(apiCalls.by_account_path || {}).forEach(([account, values]) => add(account, values));
        if (!rows.length) add("", apiCalls.by_path);
        return rows.sort((a, b) =>
          b.count - a.count || a.account.localeCompare(b.account) || a.path.localeCompare(b.path));
      },
      apiCallFunctionRows() {
        const groups = new Map();
        this.apiCallBreakdownRows.forEach(({ account, path, count }) => {
          const label = apiCallFunctionLabel(path);
          const key = JSON.stringify([account, label]);
          if (!groups.has(key)) groups.set(key, { account, label, key, count: 0 });
          groups.get(key).count += count;
        });
        return Array.from(groups.values()).sort((a, b) =>
          b.count - a.count || a.account.localeCompare(b.account) || a.label.localeCompare(b.label));
      },
      dashboardErrors() {
        const errors = [];
        if (this.dashboard.error) {
          errors.push(this.dashboard.error);
        }
        if (this.dashboardStats.strm && this.dashboardStats.strm.error) {
          errors.push(this.dashboardStats.strm.error);
        }
        if (this.dashboardStats.system && this.dashboardStats.system.error) {
          errors.push(this.dashboardStats.system.error);
        }
        if (this.dashboardStats.emby && this.dashboardStats.emby.error) {
          errors.push(this.dashboardStats.emby.error);
        }
        return errors;
      },
      accountSummary() {
        if (!this.hasLoginInfo) {
          return "";
        }
        return "账号：" + (this.loginInfo.user_name || this.loginInfo.user_id) +
          "，容量：" + (this.loginInfo.size_used || "--") + " / " + (this.loginInfo.size_total || "--");
      },
      accountProviderTitle() {
        if (this.accountProvider === "sub115Pool") {
          return "115 号池";
        }
        return "115 网盘";
      },
      accountProviderStatusText() {
        if (this.accountProvider === "sub115Pool") {
          return this.hasSub115PoolInfo ? "已配置" : "未登录";
        }
        return this.hasLoginInfo ? "已配置" : "未登录";
      },
      accountProviderSummary() {
        if (this.accountProvider === "sub115Pool") {
          return this.sub115PoolSummary || "号池小号扫码登录";
        }
        return this.hasLoginInfo ? this.accountSummary : "115 扫码登录";
      },
      savePayload() {
        return {
          basic: cloneForm(this.form),
          openapi_status: {
            enabled: !!this.form.USE_OPEN_API,
            token_expires_time: 0,
          },
        };
      },
      selectedMediaExts() {
        return mediaExtsToArray(this.strmForm.media_exts);
      },
      allMediaExtOptions() {
        return Array.from(new Set(this.mediaExtOptions.concat(this.selectedMediaExts)));
      },
      filteredMediaExtOptions() {
        const keyword = this.strmExtSearch.trim().toLowerCase();
        if (!keyword) {
          return this.allMediaExtOptions;
        }
        return this.allMediaExtOptions.filter((ext) => ext.includes(keyword));
      },
      strmURLExample() {
        const prefix = this.strmForm.url_prefix || "";
        if (this.strmForm.url_format === "query") {
          return prefix.replace(/\/d$/, "/api/strm/redirect") + "?pickcode=xxx";
        }
        if (this.strmForm.url_format === "pickname") {
          return prefix + "/xxx.mp4?/示例文件.mp4";
        }
        return prefix + "/xxx.mp4";
      },
      hasAssetDownloadEnabled() {
        return !!(
          this.strmForm.download_subtitles ||
          this.strmForm.download_metadata ||
          this.strmForm.download_images
        );
      },
    },
    watch: {
      "auth.authenticated"() { this.syncAudiobookProgressAccount(); },
      "auth.username"() { this.syncAudiobookProgressAccount(); },
    },
    mounted() {
      syncNavPath(this.activeNav, true);
      this.syncAudiobookProgressAccount();
      this.bootstrap();
      document.addEventListener("click", this.handleDocumentClick);
      document.addEventListener("visibilitychange", this.handleVisibilityChange);
      window.addEventListener("message", this.handleWindowMessage);
      window.addEventListener("popstate", this.handlePopState);
      window.addEventListener("online", this.syncAudiobookProgressAccount);
      window.addEventListener("pagehide", this.flushAudiobookProgress);
    },
    beforeUnmount() {
      if (this.scheduleAudiobookStatusPoll) this.scheduleAudiobookStatusPoll(false);
      if (this.flushAudiobookProgress) void this.flushAudiobookProgress();
      if (this.audiobookProgressQueue) this.audiobookProgressQueue.dispose();
      if (this.filesStopPolling) this.filesStopPolling();
        if (this.stopFuseCachePolling) this.stopFuseCachePolling();
      this.stopDashboardTimer();
      this.scheduleStrmStatusPoll(false);
      this.stopPolling();
      if (this.stopSub115PoolPolling) {
        this.stopSub115PoolPolling();
      }
	      this.stopAuthWallpaperRotation();
	      window.clearTimeout(this.noticeTimer);
      document.removeEventListener("click", this.handleDocumentClick);
      document.removeEventListener("visibilitychange", this.handleVisibilityChange);
      window.removeEventListener("message", this.handleWindowMessage);
      window.removeEventListener("popstate", this.handlePopState);
      window.removeEventListener("online", this.syncAudiobookProgressAccount);
      window.removeEventListener("pagehide", this.flushAudiobookProgress);
    },
    methods: {
      ...mergePanelOptions("methods", [
        ["audiobook", audiobookPanel.methods],
        ["embyDashboard", embyDashboard.methods],
        ["emby", embyPanel.methods],
        ["fntv", fntvPanel.methods],
        ["sub115Pool", sub115Pool.methods],
        ["transfer", transferPanel.methods],
        ["files", filesPanel.methods],
        ["fuse", fusePanel.methods],
        ["organize", organizePanel.methods],
        ["interaction", interactionPanel.methods],
        ["plugin", pluginPanel.methods],
      ]),
      captureModuleError(name, error, options = {}) {
        const key = name || this.activePanelKey || "app";
        reportModuleError(key, error);
        this.moduleErrors = { ...moduleErrors };
        if (!options.quiet) {
          this.showNotice(moduleLabel(key) + "异常：" + errorMessage(error), "warning");
        }
      },
      clearModuleError(name) {
        const key = name || this.activePanelKey;
        if (key && moduleErrors[key]) {
          delete moduleErrors[key];
          this.moduleErrors = { ...moduleErrors };
        }
      },
      centerMobileNav(animate = true) {
        if (!window.matchMedia("(max-width: 860px)").matches || !this.$el) {
          return;
        }
        const active = this.$el.querySelector(".nav-group .nav-item.active");
        const nav = active && active.parentElement;
        if (!active || !nav) {
          return;
        }
        const left = active.offsetLeft - (nav.clientWidth - active.offsetWidth) / 2;
        nav.scrollTo({ left: Math.max(0, left), behavior: animate ? "smooth" : "auto" });
      },
      async safeModuleTask(name, task, options = {}) {
        try {
          return await task();
        } catch (error) {
          if (options.fatal) {
            this.captureModuleError(name, error, options);
          } else if (!options.quiet) {
            this.showNotice(moduleLabel(name) + "异常：" + errorMessage(error), "warning");
          }
          return null;
        }
      },
      retryActivePanel() {
        const nav = this.activeNav;
        this.clearModuleError(this.activePanelKey);
        this.setActiveNav(nav);
      },
      async bootstrap() {
        try {
          await this.loadAuthStatus();
          if (!this.auth.authenticated) {
            return;
          }
          await this.safeModuleTask("core", () => this.loadCoreConfig());
          await this.safeModuleTask("ai", () => this.loadAIConfig(), { quiet: true });
          await this.safeModuleTask("strm", () => this.loadStrmConfig());          if (this.loadPluginScheduleConfig) {
            await this.safeModuleTask("plugin", () => this.loadPluginScheduleConfig(), { quiet: true });
          }
          if (this.loadSub115PoolConfig) {
            await this.safeModuleTask("sub115Pool", () => this.loadSub115PoolConfig({ quiet: true }), { quiet: true });
          }
          if (this.loadOrganizeConfig) {
            await this.safeModuleTask("organize", () => this.loadOrganizeConfig({ quiet: true }), { quiet: true });
          }
          await this.safeModuleTask("emby", () => this.loadEmbyConfig(), { quiet: true });
          if (this.activeNav === "core" && this.loadFNTVConfig) {
            await this.safeModuleTask("fntv", () => this.loadFNTVConfig(), { quiet: true });
          }
          if (this.activeNav === "dashboard") {
            await this.safeModuleTask("dashboard", () => this.loadDashboard({ refreshSpace: false }), { quiet: true });
          }
          if (this.activeNav === "transfer" && this.loadTransferPage) {
            await this.safeModuleTask("transfer", () => this.loadTransferPage(), { quiet: true });
          }
        if (this.activeNav === "audiobook" && this.loadAudiobookPage) void this.safeModuleTask("audiobook", () => this.loadAudiobookPage({ quiet: true }), { quiet: true });
        if (this.activeNav === "files" && this.initFiles) void this.safeModuleTask("files", () => this.initFiles(), { quiet: true });
        if (this.activeNav === "fuse" && this.loadFuseConfig) {
            await this.safeModuleTask("fuse", () => this.loadFuseConfig(), { quiet: true });
          }
                    if (this.activeNav === "organize" && this.loadOrganizeConfig) {
            await this.safeModuleTask("organize", () => this.loadOrganizeConfig({ quiet: true }), { quiet: true });
          }




          if (this.activeNav === "core" && this.loadInteractionConfig) {
            await this.safeModuleTask("interaction", () => this.loadInteractionConfig({ quiet: true }), { quiet: true });
          }
          if (this.accountRouteModalPending) {
            this.accountRouteModalPending = false;
            this.openAccountDialog();
          }
          this.syncDashboardTimer();
          this.$nextTick(() => this.centerMobileNav(false));
        } catch (error) {
          this.captureModuleError("app", error);
        }
      },
      async loadAuthStatus() {
        try {
          const payload = await this.requestJSON("/api/auth/status", { authFree: true });
          const data = (payload && payload.data) || {};
          this.auth = {
            checked: true,
            configured: !!data.configured,
            authenticated: !!data.authenticated,
            username: data.username || "",
          };
          if (this.auth.username) {
            this.authForm.username = this.auth.username;
            this.authForm.newUsername = this.auth.username;
          }
          if (!this.auth.authenticated) {
            this.refreshAuthBackground();
          }
          this.applyAuthWallpaperConfig(data.wallpaper || {});
          document.body.classList.toggle("auth-start", !this.auth.authenticated);
          this.restartAuthWallpaperRotation();
          this.authMessage = "";
        } catch (error) {
          this.auth = { checked: true, configured: false, authenticated: false, username: "" };
          this.refreshAuthBackground();
          document.body.classList.add("auth-start");
          this.restartAuthWallpaperRotation();
          this.authMessage = errorMessage(error);
        }
      },
      applyAuthWallpaperConfig(data) {
        if (!data || typeof data !== "object") {
          return;
        }
        if (Object.prototype.hasOwnProperty.call(data, "enabled")) {
          this.pluginWallpaperEnabled = !!data.enabled;
        }
        if (data.source) {
          this.pluginWallpaperSource = String(data.source || "rotate");
        }
        if (data.interval_seconds) {
          this.pluginWallpaperIntervalSeconds = Number(data.interval_seconds || 60);
        }
      },
      authWallpaperIntervalMS() {
        const seconds = Number(this.pluginWallpaperIntervalSeconds || 60);
        if (!Number.isFinite(seconds) || seconds <= 0) {
          return 60000;
        }
        return Math.max(30000, Math.min(3600000, Math.floor(seconds) * 1000));
      },
      restartAuthWallpaperRotation() {
        this.stopAuthWallpaperRotation();
        if (this.auth.authenticated || !this.pluginWallpaperEnabled) {
          return;
        }
        this.authBackgroundTimer = window.setInterval(() => {
          if (!this.auth.authenticated && this.pluginWallpaperEnabled) {
            this.refreshAuthBackground();
          }
        }, this.authWallpaperIntervalMS());
      },
      stopAuthWallpaperRotation() {
        if (this.authBackgroundTimer) {
          window.clearInterval(this.authBackgroundTimer);
          this.authBackgroundTimer = null;
        }
      },
      decodeAuthWallpaperMeta(value) {
        try {
          let encoded = String(value || "").replace(/-/g, "+").replace(/_/g, "/");
          while (encoded.length % 4) {
            encoded += "=";
          }
          const binary = window.atob(encoded);
          const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
          const data = JSON.parse(new TextDecoder("utf-8").decode(bytes));
          return {
            source: String(data.source || ""),
            title: String(data.title || ""),
            overview: String(data.overview || ""),
          };
        } catch (error) {
          return { source: "", title: "", overview: "" };
        }
      },
      refreshAuthBackground() {
        const nextURL = "/api/auth/background?ts=" + Date.now();
        const requestID = ++this.authBackgroundRequestID;
        window.fetch(nextURL, { cache: "no-store" }).then(async (response) => {
          if (!response.ok) {
            throw new Error("壁纸加载失败");
          }
          const meta = this.decodeAuthWallpaperMeta(response.headers.get("X-Flowpan-Wallpaper-Meta"));
          const blob = await response.blob();
          if (requestID !== this.authBackgroundRequestID || this.auth.authenticated) {
            return;
          }
          const objectURL = URL.createObjectURL(blob);
          const preloader = new Image();
          this.authBackgroundPreloader = preloader;
          preloader.onload = () => {
            if (requestID !== this.authBackgroundRequestID || this.auth.authenticated) {
              URL.revokeObjectURL(objectURL);
              return;
            }
            const previousObjectURL = this.authBackgroundObjectURL;
            this.authBackgroundObjectURL = objectURL;
            this.authBackgroundUrl = objectURL;
            this.authWallpaperMeta = meta;
            this.authBackgroundPreloader = null;
            if (previousObjectURL) {
              URL.revokeObjectURL(previousObjectURL);
            }
          };
          preloader.onerror = () => {
            URL.revokeObjectURL(objectURL);
            if (requestID === this.authBackgroundRequestID) {
              this.authBackgroundPreloader = null;
            }
          };
          preloader.src = objectURL;
        }).catch(() => {
          if (requestID === this.authBackgroundRequestID) {
            this.authBackgroundPreloader = null;
          }
        });
      },
      async submitAuth() {
        if (this.authSaving) {
          return;
        }
        this.authSaving = true;
        this.authMessage = "";
        try {
          const wasConfigured = this.auth.configured;
          const endpoint = this.auth.configured ? "/api/auth/login" : "/api/auth/setup";
          const payload = await this.requestJSON(endpoint, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              username: this.authForm.username,
              password: this.authForm.password,
              remember: !!this.authForm.remember,
            }),
            authFree: true,
            strictCode: true,
          });
          const data = (payload && payload.data) || {};
          this.auth = {
            checked: true,
            configured: true,
            authenticated: true,
            username: data.username || this.authForm.username,
          };
          this.authForm.password = "";
          this.authForm.currentPassword = "";
          this.authForm.newPassword = "";
          this.authForm.newUsername = this.auth.username;
          document.body.classList.remove("auth-start");
          this.stopAuthWallpaperRotation();
          this.showNotice(wasConfigured ? "登录成功" : "账号已设置", "success");
          await this.bootstrap();
        } catch (error) {
          this.authMessage = errorMessage(error);
        } finally {
          this.authSaving = false;
        }
      },
      async saveAuthPassword() {
        if (this.authSaving) {
          return false;
        }
        this.authSaving = true;
        this.authMessage = "";
        try {
          const payload = await this.requestJSON("/api/auth/password", {
            method: "POST",
            strictCode: true,
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              current_password: this.authForm.currentPassword,
              username: this.authForm.newUsername || this.auth.username,
              password: this.authForm.newPassword,
            }),
          });
          const data = (payload && payload.data) || {};
          this.auth.username = data.username || this.authForm.newUsername || this.auth.username;
          this.authForm.currentPassword = "";
          this.authForm.newPassword = "";
          this.authForm.newUsername = this.auth.username;
          this.showNotice("登录账号已更新", "success");
          return true;
        } catch (error) {
          this.showNotice(errorMessage(error), "warning");
          return false;
        } finally {
          this.authSaving = false;
        }
      },
      async logoutAuth() {
        this.flushAudiobookProgress();
        try {
          await this.requestJSON("/api/auth/logout", { method: "POST", authFree: true, strictCode: true });
        } catch (error) {
          // ignore
        }
        this.auth = { ...this.auth, authenticated: false };
        this.refreshAuthBackground();
        document.body.classList.add("auth-start");
        this.restartAuthWallpaperRotation();
      },
      async requestJSON(url, options = {}) {
        if (!options.pluginInline && window.FlowpanPluginExtensions) {
          const response = await window.FlowpanPluginExtensions.backgroundRequest((u,o) => this.requestJSON(u,{...o,pluginInline:true}),url,options,(id) => this.pluginPageID === id);
          if (response) return response;
        }
        const { timeoutMs, authFree, strictCode, allowEmpty, pluginInline, ...fetchOptions } = options || {};
        fetchOptions.headers = withCSRFHeader(fetchOptions.headers, fetchOptions.method, url);
        let timeoutID = null;
        if (timeoutMs && typeof AbortController !== "undefined") {
          const controller = new AbortController();
          timeoutID = window.setTimeout(() => controller.abort(), timeoutMs);
          fetchOptions.signal = controller.signal;
        }
        let response;
        try {
          response = await fetch(url, fetchOptions);
          if (response.status === 401 && !authFree) {
            this.auth = { ...this.auth, checked: true, authenticated: false };
            this.refreshAuthBackground();
            document.body.classList.add("auth-start");
            this.restartAuthWallpaperRotation();
            throw Object.assign(new Error("请先登录"), { status: 401 });
          }
          if (!response.ok) {
            let message = "请求失败：" + response.status;
            try {
              const payload = await response.json();
              if (payload && payload.msg) {
                message = payload.msg;
              }
            } catch (error) {
              // ignore invalid json error body
            }
            throw Object.assign(new Error(message), { status: response.status });
          }
          const responseText = await response.text();
          if (!responseText.trim()) {
            if (allowEmpty) {
              return { code: 200, data: {}, msg: "" };
            }
            throw new Error("响应为空");
          }
          let payload;
          try {
            payload = JSON.parse(responseText);
          } catch (error) {
            throw new Error("响应格式无效");
          }
          if (strictCode && payload && payload.code && payload.code !== 200) {
            throw Object.assign(new Error(payload.msg || "\u8bf7\u6c42\u5931\u8d25"), { status: payload.code });
          }
          return payload;
        } catch (error) {
          if (error && error.name === "AbortError") {
            throw new Error("请求超时，请稍后重试");
          }
          throw error;
        } finally {
          if (timeoutID) {
            window.clearTimeout(timeoutID);
          }
        }
      },
      setActiveNav(name, options = {}) {
        if (normalizeNavName(name) === "sub115Pool") {
          this.openAccountDialog();
          const fallback = this.activeNav && this.activeNav !== "sub115Pool" ? this.activeNav : "dashboard";
          this.activeNav = fallback;
          writeLocalState("flowpan.activeNav", this.activeNav);
          if (!options.skipURL) {
            syncNavPath(this.activeNav, true);
          }
          this.syncDashboardTimer();
          return;
        }
        if (this.pluginPageID && this.backPluginList) this.backPluginList();
        if (this.filesStopPolling) this.filesStopPolling();
        this.filesQueueOpen = false; this.filesLocalOpen = false; this.filesProperties = null;
        if (this.stopFuseCachePolling) this.stopFuseCachePolling();
        this.activeNav = normalizeNavName(name);
        writeLocalState("flowpan.activeNav", this.activeNav);
        if (!options.skipURL) {
          syncNavPath(this.activeNav, !!options.replace);
        }
        this.syncDashboardTimer();
        this.accountLoginActive = false;
        this.accountPickerActive = true;
        this.stopPolling();
        if (this.stopSub115PoolPolling) {
          this.stopSub115PoolPolling();
        }
        if (this.activeNav === "transfer" && this.loadTransferPage) {
          void this.safeModuleTask("transfer", () => this.loadTransferPage(), { quiet: true });
        }
        if (this.activeNav === "core" && this.loadFNTVConfig) {
          void this.safeModuleTask("fntv", () => this.loadFNTVConfig(), { quiet: true });
        }
        if (this.activeNav === "audiobook" && this.loadAudiobookPage) void this.safeModuleTask("audiobook", () => this.loadAudiobookPage({ quiet: true }), { quiet: true });
        if (this.activeNav === "files" && this.initFiles) void this.safeModuleTask("files", () => this.initFiles(), { quiet: true });
        if (this.activeNav === "fuse" && this.loadFuseConfig) {
          void this.safeModuleTask("fuse", () => this.loadFuseConfig(), { quiet: true });
        }
        if (this.activeNav === "organize" && this.loadOrganizeConfig) {
          void this.safeModuleTask("organize", () => this.loadOrganizeConfig({ quiet: true }), { quiet: true });
        }




        if (this.activeNav === "sub115Pool" && this.loadSub115PoolConfig) {
          void this.safeModuleTask("sub115Pool", () => this.loadSub115PoolConfig({ quiet: true }), { quiet: true });
        }
        if (this.activeNav === "core") {
          void this.safeModuleTask("core", () => this.loadCoreConfig(), { quiet: true });
          void this.safeModuleTask("ai", () => this.loadAIConfig(), { quiet: true });
          if (this.loadInteractionConfig) {
            void this.safeModuleTask("interaction", () => this.loadInteractionConfig({ quiet: true }), { quiet: true });
          }
          if (this.loadOrganizeConfig) {
            void this.safeModuleTask("organize", () => this.loadOrganizeConfig({ quiet: true }), { quiet: true });
          }
        }
        window.scrollTo({ top: 0, left: 0, behavior: "auto" });
        this.$nextTick(() => this.centerMobileNav());
      },
      openApiBreakdownModal() {
        this.apiBreakdownModal = true;
      },
      closeApiBreakdownModal() {
        this.apiBreakdownModal = false;
      },
      openAccountDialog() {
        this.accountPickerActive = true;
        this.accountLoginActive = true;
        if (this.loadSub115PoolConfig) {
          void this.safeModuleTask("sub115Pool", () => this.loadSub115PoolConfig({ quiet: true }), { quiet: true });
        }
      },
      setAccountProvider(provider) {
        this.accountProvider = provider === "sub115Pool" ? "sub115Pool" : "115";
      },
      openAccountProvider(provider) {
        const nextProvider = provider === "sub115Pool" ? provider : "115";
        const changed = this.accountProvider !== nextProvider;
        if (changed) {
          this.setAccountProvider(nextProvider);
        }
        this.accountPickerActive = false;
        this.accountLoginActive = true;
        if (this.accountProvider === "115") {
          void this.checkAvailability(false);
        } else if (this.accountProvider === "sub115Pool") {
          if (!changed && this.loadSub115PoolConfig) {
            void this.loadSub115PoolConfig({ quiet: true });
          }
        }
      },
      backAccountPicker() {
        this.accountPickerActive = true;
        this.stopPolling();
        if (this.stopSub115PoolPolling) {
          this.stopSub115PoolPolling();
        }
      },
      closeAccountLogin() {
        this.accountLoginActive = false;
        this.accountPickerActive = true;
        this.stopPolling();
        if (this.stopSub115PoolPolling) {
          this.stopSub115PoolPolling();
        }
      },
      syncDashboardTimer() {
        this.stopDashboardTimer();
        if (this.activeNav !== "dashboard") {
          return;
        }
        void this.safeModuleTask("dashboard", () => this.loadDashboard({ quiet: true, refreshSpace: false }), { quiet: true });
        this.dashboardTimer = window.setInterval(() => {
          if (document.hidden) {
            return;
          }
          void this.safeModuleTask("dashboard", () => this.loadDashboard({ quiet: true, refreshSpace: false }), { quiet: true });
        }, 2000);
      },
      stopDashboardTimer() {
        if (this.dashboardTimer) {
          window.clearInterval(this.dashboardTimer);
          this.dashboardTimer = null;
        }
      },
      async loadDashboard(options) {
        const quiet = !!(options && options.quiet);
        const refreshSpace = !!(options && options.refreshSpace);
        const refreshEmby = !!(options && options.refreshEmby);
        const refreshStrm = !!(options && options.refreshStrm);
        if (quiet && this.dashboard.refreshing) {
          return;
        }
        this.dashboard.refreshing = true;
        if (!quiet) {
          this.dashboard.loading = true;
          this.dashboard.error = "";
        }
        try {
          const params = new URLSearchParams();
          if (refreshSpace) {
            params.set("refresh_space", "1");
          }
          if (refreshEmby) {
            params.set("refresh_emby", "1");
          }
          if (refreshStrm) {
            params.set("refresh_strm", "1");
          }
          const query = params.toString();
          const payload = await this.requestJSON("/api/dashboard" + (query ? "?" + query : ""));
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "读取仪表盘失败");
          }
          this.dashboard.data = payload.data;
          if (quiet) {
            this.dashboard.error = "";
          }
        } catch (error) {
          this.dashboard.error = error.message || "读取仪表盘失败";
        } finally {
          this.dashboard.refreshing = false;
          if (!quiet) {
            this.dashboard.loading = false;
          }
        }
      },
      formatDashboardPercent(value) {
        const number = Number(value);
        if (!Number.isFinite(number)) {
          return "--";
        }
        return number.toFixed(1) + "%";
      },
      async loadCoreConfig() {
        const payload = await this.requestJSON("/api/config/core");
        if (payload.code !== 200 || !payload.data || !payload.data.basic) {
          throw new Error(payload.msg || "读取配置失败");
        }
        this.form = {
          COOKIE_FILE_PATH: payload.data.basic.COOKIE_FILE_PATH || "/config/115-cookies.txt",
          DEVICE_TYPE: normalizeLoginDevice(payload.data.basic.DEVICE_TYPE),
          API_WAIT_TIME: Number(payload.data.basic.API_WAIT_TIME || 1),
          HTTP_PROXY: payload.data.basic.HTTP_PROXY || "",
          USE_OPEN_API: !!payload.data.basic.USE_OPEN_API,
          M115_APP_ID: Number(payload.data.basic.M115_APP_ID || 100195129),
          EXTERNAL_API_ENABLED: !!payload.data.basic.EXTERNAL_API_ENABLED,
          EXTERNAL_API_TOKEN: payload.data.basic.EXTERNAL_API_TOKEN || "",
          EXTERNAL_API_SCOPES: payload.data.basic.EXTERNAL_API_SCOPES || "read,write,upload,delete",
        };
        if (payload.data.main_account_configured && !this.hasLoginInfo) {
          this.loginInfo = { configured: true, user_name: "已保存", verified: false };
        } else if (!payload.data.main_account_configured && this.loginInfo && this.loginInfo.configured && !this.loginInfo.user_id) {
          this.loginInfo = null;
        }
        this.originalForm = cloneForm(this.form);
        void this.loadUpdateStatus();
      },
      async loadUpdateStatus() {
        try {
          const payload = await this.requestJSON("/api/update/status", { timeoutMs: 8000 });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "读取更新状态失败");
          }
          this.updateStatus = payload.data || null;
        } catch (error) {
          this.updateMessage = error.message || "读取更新状态失败";
        }
      },
      handleUpdatePackageChange(event) {
        const files = event && event.target && event.target.files;
        this.updatePackageFile = files && files.length ? files[0] : null;
        this.updateMessage = this.updatePackageFile ? this.updatePackageFile.name : "";
      },
      async installUpdatePackage() {
        if (this.updateInstalling) {
          return;
        }
        if (!this.updatePackageFile) {
          this.showNotice("请选择更新包。", "warning");
          return;
        }
        this.updateInstalling = true;
        this.updateMessage = "正在校验并安装更新包...";
        try {
          const body = new FormData();
          body.append("package", this.updatePackageFile);
          const response = await fetch("/api/update/install", {
            method: "POST",
            body,
            headers: withCSRFHeader(null, "POST", "/api/update/install"),
          });
          if (!response.ok) {
            throw new Error("请求失败：" + response.status);
          }
          const payload = await response.json();
          if (payload.code !== 200) {
            throw new Error(payload.msg || "安装更新失败");
          }
          const data = payload.data || {};
          this.updateMessage = "更新已安装，重启容器后生效。备份：" + (data.backup_dir || "-");
          this.showNotice("更新已安装，重启容器后生效。", "success");
          await this.loadUpdateStatus();
        } catch (error) {
          this.updateMessage = error.message || "安装更新失败";
          this.showNotice(this.updateMessage, "warning");
        } finally {
          this.updateInstalling = false;
        }
      },
      async restartApplication() {
        if (this.restartSubmitting) {
          return;
        }
        this.restartConfirmVisible = true;
      },
      async confirmRestartApplication() {
        if (this.restartSubmitting) {
          return;
        }
        this.restartConfirmVisible = false;
        this.restartSubmitting = true;
        this.updateMessage = "\u6b63\u5728\u53d1\u9001\u91cd\u542f\u8bf7\u6c42...";
        try {
          const payload = await this.requestJSON("/api/system/restart", {
            method: "POST",
            timeoutMs: 5000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "\u91cd\u542f\u8bf7\u6c42\u5931\u8d25");
          }
          this.showNotice("\u91cd\u542f\u8bf7\u6c42\u5df2\u53d1\u9001\uff0c\u6b63\u5728\u7b49\u5f85\u670d\u52a1\u6062\u590d\u3002", "success");
          await this.waitForRestartReady();
        } catch (error) {
          this.updateMessage = "\u91cd\u542f\u8bf7\u6c42\u5df2\u53d1\u9001\uff0c\u6b63\u5728\u786e\u8ba4\u670d\u52a1\u72b6\u6001...";
          try {
            await this.waitForRestartReady();
          } catch (waitError) {
            this.restartSubmitting = false;
            this.showNotice((waitError && waitError.message) || error.message || "\u91cd\u542f\u8bf7\u6c42\u5931\u8d25", "warning");
          }
        }
      },
      async waitForRestartReady() {
        const deadline = Date.now() + 90000;
        await new Promise((resolve) => window.setTimeout(resolve, 1500));
        while (Date.now() < deadline) {
          try {
            const payload = await this.requestJSON("/api/update/status?_=" + Date.now(), { timeoutMs: 3000 });
            if (payload.code === 200) {
              this.updateStatus = payload.data || null;
              this.updateMessage = "\u670d\u52a1\u5df2\u6062\u590d\u3002";
              this.restartSubmitting = false;
              this.showNotice("\u670d\u52a1\u5df2\u6062\u590d\u3002", "success");
              return;
            }
          } catch (error) {
            // restarting: keep polling
          }
          await new Promise((resolve) => window.setTimeout(resolve, 2000));
        }
        throw new Error("\u91cd\u542f\u540e\u670d\u52a1\u6682\u672a\u6062\u590d\uff0c\u8bf7\u7a0d\u540e\u624b\u52a8\u5237\u65b0\u9875\u9762\u3002");
      },
      normalizeAIProviderID(value) {
        const provider = String(value || "").trim().toLowerCase();
        return !provider || provider === "deepseek" ? provider : "custom";
      },
            currentAIProvider() {
        const provider = this.normalizeAIProviderID(this.aiForm.provider);
        return (this.aiProviders || []).find((item) => item.id === provider) || null;
      },
      inferAIProviderFromBaseURL(baseURL) {
        const value = String(baseURL || "").trim();
        if (!value) return "";
        try {
          const host = new URL(value).hostname.toLowerCase();
          return host === "deepseek.com" || host.endsWith(".deepseek.com") ? "deepseek" : "custom";
        } catch (error) {
          return "custom";
        }
      },
      aiBaseURLPresets() {
        const provider = this.currentAIProvider();
        return provider && Array.isArray(provider.base_url_presets) ? provider.base_url_presets : [];
      },
      aiModelOptions() {
        const current = String(this.aiForm.openai_model || "").trim();
        const models = Array.isArray(this.aiProviderModels) ? [...this.aiProviderModels] : [];
        if (current && !models.some((item) => item && item.id === current)) {
          models.unshift({ id: current, name: current, source: "current" });
        }
        return models;
      },
      aiModelSelectValue() {
        const current = String(this.aiForm.openai_model || "").trim();
        if (!current) return "";
        const models = Array.isArray(this.aiProviderModels) ? this.aiProviderModels : [];
        if (models.some((item) => item && item.id === current)) {
          return current;
        }
        return "__custom__";
      },
      aiModelOptionLabel(model) {
        if (!model) return "";
        const id = String(model.id || "").trim();
        const name = String(model.name || "").trim();
        const meta = [];
        if (model.context_tokens_k) meta.push(String(model.context_tokens_k) + "K");
        if (model.supports_tools) meta.push("Tools");
        if (model.supports_reasoning) meta.push("Reasoning");
        const title = name && name !== id ? name + " (" + id + ")" : id;
        return meta.length ? title + " - " + meta.join(" / ") : title;
      },
      onAIModelSelectChanged(value) {
        if (value === "__custom__") {
          this.aiModelCustomMode = true;
          return;
        }
        this.aiModelCustomMode = false;
        this.aiForm.openai_model = value || "";
      },
      matchAIBaseURLPreset(baseURL) {
        const normalized = String(baseURL || "").trim().replace(/\/+$/, "");
        if (!normalized) return "";
        const preset = this.aiBaseURLPresets().find((item) => String(item.value || "").trim().replace(/\/+$/, "") === normalized);
        return preset ? preset.id : "";
      },
      onAIBaseURLChanged() {
        const inferred = this.inferAIProviderFromBaseURL(this.aiForm.openai_base_url);
        if (inferred && inferred !== this.aiForm.provider && this.aiProviders.some((item) => item.id === inferred)) {
          this.aiForm.provider = inferred;
        }
        this.aiForm.base_url_preset = this.matchAIBaseURLPreset(this.aiForm.openai_base_url);
      },
      async loadAIProviderDirectory() {
        if (this.aiProvidersLoading) return;
        this.aiProvidersLoading = true;
        try {
          const payload = await this.requestJSON("/api/config/ai/providers", { timeoutMs: 10000 });
          const providers = payload && payload.data && Array.isArray(payload.data.providers) ? payload.data.providers : [];
          this.aiProviders = providers.filter((item) => item.id === "deepseek" || item.id === "custom")
            .map((item) => item.id === "custom" ? { ...item, name: "自定义 API" } : item);
          this.aiForm.provider = this.normalizeAIProviderID(this.aiForm.provider);
          if (!this.aiForm.provider) {
            this.aiForm.provider = this.inferAIProviderFromBaseURL(this.aiForm.openai_base_url) || (this.aiProviders[0] && this.aiProviders[0].id) || "custom";
          }
          this.aiForm.base_url_preset = this.aiForm.base_url_preset || this.matchAIBaseURLPreset(this.aiForm.openai_base_url);
        } catch (error) {
          this.aiProviders = [];
        } finally {
          this.aiProvidersLoading = false;
        }
      },
      applyAIProviderPreset(resetModel) {
        const provider = this.currentAIProvider();
        if (!provider) return;
        this.aiForm.provider = provider.id;
        this.aiForm.base_url_preset = provider.base_url_presets && provider.base_url_presets.length ? provider.base_url_presets[0].id : "";
        if (provider.default_base_url || resetModel) {
          this.aiForm.openai_base_url = provider.default_base_url || "";
        }
        if (provider.default_wire_api) {
          this.aiForm.openai_wire_api = provider.default_wire_api;
        }
        if (resetModel) {
          this.aiForm.openai_model = "";
          this.aiProviderModels = [];
        }
      },
      onAIProviderChanged() {
        this.applyAIProviderPreset(true);
      },
      onAIBaseURLPresetChanged() {
        const presetID = String(this.aiForm.base_url_preset || "");
        const preset = this.aiBaseURLPresets().find((item) => item.id === presetID);
        if (preset && preset.value) {
          this.aiForm.openai_base_url = preset.value;
        }
      },
      async refreshAIModels(force) {
        if (this.aiModelsLoading) return;
        if (!this.aiForm.provider) {
          this.aiForm.provider = this.inferAIProviderFromBaseURL(this.aiForm.openai_base_url) || "custom";
        }
        this.aiModelsLoading = true;
        this.aiModelRefreshMessage = "";
        try {
          const payload = await this.requestJSON("/api/config/ai/models", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              provider: this.aiForm.provider,
              base_url: this.aiForm.openai_base_url,
              base_url_preset: this.aiForm.base_url_preset,
              api_key: this.aiForm.openai_api_key,
              use_proxy: !!this.aiForm.openai_use_proxy,
              force_refresh: !!force,
            }),
            timeoutMs: force ? 30000 : 12000,
          });
          const data = payload && payload.data ? payload.data : {};
          this.aiProviderModels = Array.isArray(data.models) ? data.models : [];
          if (!this.aiForm.openai_model && this.aiProviderModels.length) {
            this.aiForm.openai_model = this.aiProviderModels[0].id || "";
          }
          this.aiModelCustomMode = !!this.aiForm.openai_model && !this.aiProviderModels.some((item) => item && item.id === this.aiForm.openai_model);
          if (data.message === "api_key_missing") {
            this.aiModelRefreshMessage = "未填写 API Key，当前显示预设模型。";
          } else if (data.source === "cache") {
            this.aiModelRefreshMessage = "已使用缓存模型列表。";
          } else if (data.source === "preset" && data.message) {
            this.aiModelRefreshMessage = "远端模型获取失败，当前显示预设模型：" + data.message;
          } else if (data.source === "remote") {
            this.aiModelRefreshMessage = "已获取服务商模型列表。";
          }
        } catch (error) {
          if (this.aiProviderModels.length) {
            this.aiModelRefreshMessage = "模型刷新失败，已保留当前列表：" + (error.message || "请求失败");
          } else {
            this.aiModelRefreshMessage = error.message || "模型列表获取失败";
          }
        } finally {
          this.aiModelsLoading = false;
        }
      },
      normalizeAIProviderForm(provider, index) {
        const source = provider || {};
        return {
          name: source.name || (index > 0 ? "备用 AI " + index : "主 AI"),
          provider: this.normalizeAIProviderID(source.provider),
          base_url_preset: source.base_url_preset || "",
          base_url: source.base_url || "",
          model: source.model || "",
          api_key: source.api_key || "",
          wire_api: source.wire_api || "chat_completions",
          reasoning_effort: source.reasoning_effort || "",
          disable_response_storage: !!source.disable_response_storage,
          use_proxy: !!source.use_proxy,
        };
      },
      buildAIFormFromPayload(data) {
        data = data || {};
        const primary = this.normalizeAIProviderForm(data.primary || {
          name: "主 AI",
          provider: data.provider || "",
          base_url_preset: data.base_url_preset || "",
          base_url: data.openai_base_url || "",
          model: data.openai_model || "",
          api_key: data.openai_api_key || "",
          wire_api: data.openai_wire_api || "chat_completions",
          reasoning_effort: data.openai_reasoning_effort || "",
          disable_response_storage: !!data.openai_disable_response_storage,
          use_proxy: !!data.openai_use_proxy,
        }, 0);
        const fallbacks = Array.isArray(data.fallbacks)
          ? data.fallbacks.map((item, index) => this.normalizeAIProviderForm(item, index + 1))
          : [];
        return {
          ...defaultAIForm,
          provider: primary.provider || this.normalizeAIProviderID(data.provider) || this.inferAIProviderFromBaseURL(primary.base_url),
          base_url_preset: primary.base_url_preset || data.base_url_preset || "",
          openai_base_url: primary.base_url,
          openai_model: primary.model,
          openai_api_key: primary.api_key,
          openai_wire_api: primary.wire_api,
          openai_reasoning_effort: primary.reasoning_effort,
          openai_disable_response_storage: primary.disable_response_storage,
          openai_use_proxy: primary.use_proxy,
          primary,
          fallbacks,
          timeout_ms: Number(data.timeout_ms || defaultAIForm.timeout_ms),
          summary_timeout_ms: Number(data.summary_timeout_ms || defaultAIForm.summary_timeout_ms),
          cooldown_seconds: Number(data.cooldown_seconds || defaultAIForm.cooldown_seconds),
        };
      },
      addAIFallback() {
        this.aiForm.fallbacks = [
          ...(this.aiForm.fallbacks || []),
          this.normalizeAIProviderForm({}, (this.aiForm.fallbacks || []).length + 1),
        ];
      },
      removeAIFallback(index) {
        this.aiForm.fallbacks = (this.aiForm.fallbacks || []).filter((_, itemIndex) => itemIndex !== index);
      },
      openAIConfigModal() {
        this.aiConfigModal = true;
        void this.loadAIProviderDirectory();
      },
      closeAIConfigModal() {
        this.aiConfigModal = false;
      },
      async saveAIConfigFromModal() {
        if (await this.saveAIConfig()) {
          this.closeAIConfigModal();
        }
      },
      openNamingRulesModal() {
        this.namingRulesModal = true;
      },
      closeNamingRulesModal() {
        this.namingRulesModal = false;
      },
      async saveNamingRulesFromModal() {
        if (await this.saveOrganizeConfig()) {
          this.closeNamingRulesModal();
        }
      },
      openTMDBConfigModal() {
        this.tmdbConfigModal = true;
      },
      closeTMDBConfigModal() {
        this.tmdbConfigModal = false;
      },
      async saveTMDBConfigFromModal() {
        if (await this.saveOrganizeConfig()) {
          this.closeTMDBConfigModal();
        }
      },
      openEmbyConfigModal() {
        this.embyConfigModal = true;
      },
      closeEmbyConfigModal() {
        this.embyConfigModal = false;
      },
      async saveEmbyConfigFromModal() {
        if (!(await this.saveEmbyConfig())) return;
        this.closeEmbyConfigModal();
        if (this.activeNav === "dashboard") {
          await this.safeModuleTask("dashboard", () => this.loadDashboard({ quiet: true, refreshEmby: true }), { quiet: true });
        }
      },
      openProxyConfigModal() {
        this.proxyConfigModal = true;
      },
      closeProxyConfigModal() {
        this.proxyConfigModal = false;
      },
      async saveProxyConfigFromModal() {
        try {
          if (await this.saveConfig()) {
            this.closeProxyConfigModal();
          }
        } catch (error) {
          this.showNotice(error.message || "保存代理配置失败", "warning");
        }
      },
      syncAIFormToOrganizeForm() {
        if (!this.organizeForm) {
          return;
        }
        this.organizeForm.openai_base_url = this.aiForm.openai_base_url || "";
        this.organizeForm.openai_model = this.aiForm.openai_model || "";
        this.organizeForm.openai_api_key = this.aiForm.openai_api_key || "";
        this.organizeForm.openai_wire_api = this.aiForm.openai_wire_api || "chat_completions";
        this.organizeForm.openai_reasoning_effort = this.aiForm.openai_reasoning_effort || "";
        this.organizeForm.openai_disable_response_storage = !!this.aiForm.openai_disable_response_storage;
      },
      async loadAIConfig() {
        const payload = await this.requestJSON("/api/config/ai");
        if (payload.code !== 200 || !payload.data) {
          throw new Error(payload.msg || "读取 AI 配置失败");
        }
        this.aiForm = this.buildAIFormFromPayload(payload.data);
        await this.loadAIProviderDirectory();
        if (!this.aiForm.provider) {
          this.aiForm.provider = this.inferAIProviderFromBaseURL(this.aiForm.openai_base_url) || "custom";
        }
        this.syncAIFormToOrganizeForm();
      },
      async saveAIConfig(options) {
        const quiet = options && options.quiet;
        this.aiSaving = true;
        try {
          const primary = this.normalizeAIProviderForm({
            name: this.aiForm.primary && this.aiForm.primary.name ? this.aiForm.primary.name : "主 AI",
            provider: this.aiForm.provider,
            base_url_preset: this.aiForm.base_url_preset,
            base_url: this.aiForm.openai_base_url,
            model: this.aiForm.openai_model,
            api_key: this.aiForm.openai_api_key,
            wire_api: this.aiForm.openai_wire_api,
            reasoning_effort: this.aiForm.openai_reasoning_effort,
            disable_response_storage: this.aiForm.openai_disable_response_storage,
            use_proxy: this.aiForm.openai_use_proxy,
          }, 0);
          const body = {
            ...this.aiForm,
            openai_use_proxy: !!this.aiForm.openai_use_proxy,
            primary,
            fallbacks: (this.aiForm.fallbacks || []).map((item, index) => this.normalizeAIProviderForm(item, index + 1)),
          };
          const payload = await this.requestJSON("/api/config/ai", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
            timeoutMs: 15000,
          });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "保存 AI 配置失败");
          }
          this.aiForm = this.buildAIFormFromPayload(payload.data);
          this.syncAIFormToOrganizeForm();
          if (!quiet) {
            this.showNotice(payload.msg || "AI 配置已保存", "success");
          }
          return true;
        } catch (error) {
          if (!quiet) {
            this.showNotice(error.message || "保存 AI 配置失败", "warning");
          }
          if (quiet) {
            throw error;
          }
        } finally {
          this.aiSaving = false;
        }
      },
      async loadStrmConfig() {
        const payload = await this.requestJSON("/api/config/strm");
        if (payload.code !== 200 || !payload.data) {
          throw new Error(payload.msg || "读取 STRM 配置失败");
        }
        this.strmForm = {
          enabled: !!payload.data.enabled,
          local_path: payload.data.local_path || "",
          pan_path: payload.data.pan_path || "",
          media_exts: normalizeMediaExts(payload.data.media_exts),
          download_subtitles: !!payload.data.download_subtitles,
          download_metadata: !!payload.data.download_metadata,
          download_images: !!payload.data.download_images,
          request_interval: Number(payload.data.request_interval || 1.5),
          incremental_interval_minutes: Number(payload.data.incremental_interval_minutes || 0),
          event_notify_token: payload.data.event_notify_token || "",
          event_notify_url: payload.data.event_notify_url || "",
          url_format: payload.data.url_format || "pickcode",
          url_encode: false,
          clean_on_pan_path_change: !!payload.data.clean_on_pan_path_change,
          internal_base_url: payload.data.internal_base_url || "",
          url_prefix: payload.data.url_prefix || "",
        };
        await this.refreshStrmStatus({ quiet: true });
      },
      applyStrmStatus(status) {
        this.strmStatus = status || { tasks: {} };
        this.scheduleStrmStatusPoll(!!this.strmStatus.running);
      },
      isStrmTaskRunning(key) {
        const tasks = (this.strmStatus && this.strmStatus.tasks) || {};
        return !!tasks[key];
      },
      currentStrmProgress(provider) {
        const progressMap = (this.strmStatus && this.strmStatus.progress) || {};
        const tasks = (this.strmStatus && this.strmStatus.tasks) || {};
        const definitions = [
          { key: "115_generate", label: "115 STRM同步" },
          { key: "115_incremental", label: "事件增量" },
          { key: "115_assets", label: "附属文件" },
        ];
        for (const item of definitions) {
          const progress = progressMap[item.key];
          if (tasks[item.key] && progress && progress.message) {
            return { ...progress, label: item.label };
          }
        }
        return null;
      },
      scheduleStrmStatusPoll(enabled) {
        if (this.strmStatusPollTimer) {
          window.clearTimeout(this.strmStatusPollTimer);
          this.strmStatusPollTimer = null;
        }
        if (!enabled) {
          return;
        }
        this.strmStatusPollTimer = window.setTimeout(() => {
          this.refreshStrmStatus({ quiet: true }).catch(() => {});
        }, 3000);
      },
      async refreshStrmStatus(options = {}) {
        try {
          const payload = await this.requestJSON("/api/strm/status", { timeoutMs: 8000 });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "读取 STRM 状态失败");
          }
          this.applyStrmStatus(payload.data || {});
        } catch (error) {
          this.scheduleStrmStatusPoll(false);
          if (!options.quiet) {
            this.showNotice(error.message || "读取 STRM 状态失败", "warning");
          }
        }
      },
      async loadEmbyConfig() {
        const payload = await this.requestJSON("/api/config/emby");
        if (payload.code !== 200 || !payload.data) {
          throw new Error(payload.msg || "读取 Emby 配置失败");
        }
        this.embyForm = buildEmbyForm(payload.data);
        if (this.syncEmbyPlaybackRulesWithUsers) {
          this.syncEmbyPlaybackRulesWithUsers();
        }
        if (this.loadEmbyPlaybackUsers) {
          void this.loadEmbyPlaybackUsers({ quiet: true });
        }
      },
      async saveStrmConfig(options) {
        if (this.strmSaving) return false;
        const quiet = options && options.quiet;
        this.strmSaving = true;
        try {
          const payload = await this.requestJSON("/api/config/strm", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(this.strmForm),
            timeoutMs: 15000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "读取 STRM 配置失败");
          }
          if (payload.data) {
            this.strmForm = {
              enabled: !!payload.data.enabled,
              local_path: payload.data.local_path || "",
              pan_path: payload.data.pan_path || "",
              media_exts: normalizeMediaExts(payload.data.media_exts),
              download_subtitles: !!payload.data.download_subtitles,
              download_metadata: !!payload.data.download_metadata,
              download_images: !!payload.data.download_images,
              request_interval: Number(payload.data.request_interval || 1.5),
              incremental_interval_minutes: Number(payload.data.incremental_interval_minutes || 0),
              event_notify_token: payload.data.event_notify_token || "",
              event_notify_url: payload.data.event_notify_url || "",
              url_format: payload.data.url_format || "pickcode",
              url_encode: false,
              clean_on_pan_path_change: !!payload.data.clean_on_pan_path_change,
              internal_base_url: payload.data.internal_base_url || "",
              url_prefix: payload.data.url_prefix || "",
            };
          }
          if (!quiet) {
            this.showNotice("STRM 配置已保存。", "success");
          }
        } finally {
          this.strmSaving = false;
        }
      },
      generateStrmEventNotifyToken() {
        const bytes = new Uint8Array(24);
        window.crypto.getRandomValues(bytes);
        this.strmForm.event_notify_token = Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
        this.showNotice("事件通知密钥已生成，保存配置后生效。", "success");
      },
      generateExternalAPIToken() {
        const bytes = new Uint8Array(24);
        window.crypto.getRandomValues(bytes);
        this.form.EXTERNAL_API_TOKEN = Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
        this.showNotice("外部 API Token 已生成，保存配置后生效。", "success");
      },
      externalAPIScopes() {
        return String(this.form.EXTERNAL_API_SCOPES || "")
          .split(/[,\s;|]+/)
          .map((value) => value.trim().toLowerCase())
          .filter(Boolean);
      },
      isExternalAPIScopeSelected(scope) {
        return this.externalAPIScopes().includes(scope);
      },
      toggleExternalAPIScope(scope) {
        const normalized = String(scope || "").trim().toLowerCase();
        if (!normalized) return;
        const allowed = ["read", "write", "upload", "delete"];
        if (!allowed.includes(normalized)) return;
        const scopes = this.externalAPIScopes().filter((value) => allowed.includes(value));
        const index = scopes.indexOf(normalized);
        if (index >= 0) {
          scopes.splice(index, 1);
        } else {
          scopes.push(normalized);
        }
        this.form.EXTERNAL_API_SCOPES = allowed.filter((value) => scopes.includes(value)).join(",");
      },
      async saveEmbyConfig() {
        if (this.embySaving) return false;
        this.embySaving = true;
        try {
          const payload = await this.requestJSON("/api/config/emby", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(this.embyForm),
            timeoutMs: 15000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "读取 Emby 配置失败");
          }
          if (payload.data) {
            this.embyForm = buildEmbyForm(payload.data);
          }
          if (this.syncEmbyPlaybackRulesWithUsers) {
            this.syncEmbyPlaybackRulesWithUsers();
          }
          this.showNotice("Emby 配置已保存。", "success");
          return true;
        } finally {
          this.embySaving = false;
        }
      },
      isMediaExtSelected(ext) {
        return this.selectedMediaExts.includes(ext);
      },
      toggleMediaExt(ext) {
        const selected = this.selectedMediaExts;
        if (selected.includes(ext)) {
          this.strmForm.media_exts = selected.filter((item) => item !== ext).join(",");
          return;
        }
        this.strmForm.media_exts = selected.concat(ext).join(",");
      },
      addMediaExtFromSearch() {
        const ext = normalizeMediaExtToken(this.strmExtSearch);
        if (!ext) {
          return;
        }
        if (!this.selectedMediaExts.includes(ext)) {
          this.strmForm.media_exts = this.selectedMediaExts.concat(ext).join(",");
        }
        this.strmExtSearch = "";
        this.strmExtOpen = true;
      },
      removeMediaExt(ext) {
        this.strmForm.media_exts = this.selectedMediaExts.filter((item) => item !== ext).join(",");
      },
      handleDocumentClick(event) {
        if (this.strmExtOpen) {
          const box = this.$refs.strmExtBox;
          if (!box || !box.contains(event.target)) {
            this.strmExtOpen = false;
          }
        }        if (this.networkTestOpen) {
          const box = this.$refs.networkTestBox;
          if (!box || !box.contains(event.target)) {
            this.networkTestOpen = false;
            this.clearTopbarTestResults();
          }
        }
        if (this.userMenuOpen) {
          const box = this.$refs.userMenuBox;
          if (!box || !box.contains(event.target)) {
            this.userMenuOpen = false;
          }
        }
      },
      openLocalDirPicker() {
        this.openDirPicker("strm", "local", "选择本地输出目录", "local_path", this.strmForm.local_path);
      },
      openCloudDirPicker() {
        this.openDirPicker("strm", "cloud", "选择115网盘目录", "pan_path", this.strmForm.pan_path || "/");
      },
      async openDirPicker(scope, type, title, field, startPath) {
        if (this.dirPicker.actionLoading) return;
        this.cancelDirPickerNameDialog();
        const pickerType = type || "local";
        const requestId = (Number(this.dirPicker.requestId) || 0) + 1;
        this.dirPicker = {
          ...this.dirPicker,
          visible: true,
          scope,
          type: pickerType,
          title,
          field,
          current: "",
          currentId: "",
          parentId: "",
          parent: "",
          items: [],
          loading: true,
          error: "",
          accountId: pickerType === "sub115Pool" ? (this.dirPicker.accountId || "") : "",
          requestId,
        };
        const initialPath = pickerType === "local" ? this.normalizeLocalPickerStart(startPath) : (startPath || "");
        await this.loadDirPicker(initialPath, { fallbackPath: pickerType === "local" ? "" : "/", pickerType, requestId });
      },
      closeDirPicker() {
        if (this.dirPicker.actionLoading) return;
        if (this.dirPicker.scope === "files") {
          this.filesClipboard = null;
          this.$nextTick(() => this.filesFocusReturn?.focus());
        }
        this.cancelDirPickerNameDialog();
        this.dirPicker.visible = false;
        this.dirPicker.requestId = (Number(this.dirPicker.requestId) || 0) + 1;
      },
      dirPickerCacheKey(type, targetPath) {
        const normalized = type === "local" ? String(targetPath || "") : (targetPath || "/");
        const account = type === "sub115Pool" ? String(this.dirPicker.accountId || "") : "";
        return `${type}:${account}:${normalized}`;
      },
      dirPickerCachedData(type, targetPath, options = {}) {
        const cacheKey = this.dirPickerCacheKey(type, targetPath);
        const cached = this.dirPickerCache && this.dirPickerCache[cacheKey];
        if (!cached || Date.now() - cached.time >= this.dirPickerCacheTtl) {
          return null;
        }
        if (cached.cidOnly && !options.allowCIDOnly) {
          return null;
        }
        return this.cloneDirPickerData(cached.data || {});
      },
      cloneDirPickerData(data) {
        return {
          current: data.current || "",
          current_id: data.current_id || 0,
          current_id_text: data.current_id_text || (data.current_id ? String(data.current_id) : ""),
          parent_id: data.parent_id || 0,
          parent_id_text: data.parent_id_text || (data.parent_id ? String(data.parent_id) : ""),
          parent: data.parent || "",
          items: (data.items || []).map((item) => ({
            ...item,
            type: item.type || (item.is_dir === false ? "file" : "dir"),
            is_dir: item.is_dir !== false && item.type !== "file",
            id_text: item.id_text || (item.id ? String(item.id) : ""),
            parent_id_text: item.parent_id_text || (item.parent_id ? String(item.parent_id) : ""),
          })),
        };
      },
      cacheDirPickerData(type, targetPath, data) {
        const cacheKey = this.dirPickerCacheKey(type, targetPath);
        const cloned = this.cloneDirPickerData(data || {});
        this.dirPickerCache = {
          ...(this.dirPickerCache || {}),
          [cacheKey]: { time: Date.now(), data: cloned, cidOnly: false },
        };
        return cloned;
      },
      cacheDirCID(type, targetPath, cid) {
        const target = String(targetPath || "").trim();
        const value = String(cid || "").trim();
        if (!target || !value || value === "0") {
          return;
        }
        const cacheKey = this.dirPickerCacheKey(type, target);
        const cached = this.dirPickerCache && this.dirPickerCache[cacheKey];
        const keepFullList = cached && !cached.cidOnly && Date.now() - cached.time < this.dirPickerCacheTtl;
        const existing = keepFullList && cached.data ? cached.data : {};
        const data = this.cloneDirPickerData({
          ...existing,
          current: target,
          current_id_text: value,
          items: existing.items || [],
        });
        this.dirPickerCache = {
          ...(this.dirPickerCache || {}),
          [cacheKey]: { time: Date.now(), data, cidOnly: !keepFullList },
        };
      },
      cacheCloudDirCID(targetPath, cid) {
        return this.cacheDirCID("cloud", targetPath, cid);
      },
      cacheSub115DirCID(targetPath, cid) {
        return this.cacheDirCID("sub115", targetPath, cid);
      },      applyDirPickerData(data) {
        this.dirPicker.current = data.current || "";
        this.dirPicker.currentId = data.current_id_text || (data.current_id ? String(data.current_id) : "");
        this.dirPicker.parentId = data.parent_id_text || (data.parent_id ? String(data.parent_id) : "");
        this.dirPicker.parent = data.parent || "";
        this.dirPicker.items = (data.items || []).map((item) => ({ ...item }));
      },
      dirPickerRequestActive(type, requestId) {
        return this.dirPicker.visible && this.dirPicker.type === type && this.dirPicker.requestId === requestId;
      },
      async refreshDirPicker() {
        await this.loadDirPicker(this.dirPicker.current, { force: true, cid: this.dirPicker.currentId, parentCid: this.dirPicker.parentId });
      },
      normalizeDirPickerCID(value) {
        const text = String(value || "").trim();
        if (!text || text === "0" || !/^\d+$/.test(text)) {
          return "";
        }
        return text;
      },
      clearDirPickerCacheForCurrentType() {
        const type = this.dirPicker.type || "local";
        const account = type === "sub115Pool" ? String(this.dirPicker.accountId || "") : "";
        const prefix = `${type}:${account}:`;
        const next = {};
        for (const [key, value] of Object.entries(this.dirPickerCache || {})) {
          if (!key.startsWith(prefix)) {
            next[key] = value;
          }
        }
        this.dirPickerCache = next;
      },
      dirPickerCanCreateFolder() {
        if (!this.dirPicker.visible || this.dirPicker.loading || this.dirPicker.actionLoading) {
          return false;
        }
        if (this.dirPicker.type === "local") {
          return !!this.dirPicker.current;
        }
        return true;
      },
      dirPickerCanRenameItem(item) {
        if (!item || this.dirPicker.loading || this.dirPicker.actionLoading) {
          return false;
        }
        if (this.dirPicker.type === "local") {
          return !!item.path;
        }
        return !!(item.id || item.id_text);
      },
      dirPickerItemKind(item) {
        return item && item.is_dir === false ? "文件" : "目录";
      },
      dirPickerItemSizeText(item) {
        if (!item || item.is_dir !== false) return "";
        if (item.size_text) return item.size_text;
        const bytes = Number(item.size || 0);
        if (!bytes) return "0 B";
        const units = ["B", "KB", "MB", "GB", "TB"];
        let value = bytes;
        let unit = 0;
        while (value >= 1024 && unit < units.length - 1) {
          value /= 1024;
          unit += 1;
        }
        return unit === 0 ? `${bytes} ${units[unit]}` : `${value.toFixed(2)} ${units[unit]}`;
      },
      dirPickerItemMeta(item) {
        if (!item) return [];
        const parts = [this.dirPickerItemKind(item)];
        const size = this.dirPickerItemSizeText(item);
        if (size) parts.push(size);
        if (item.id_text || item.id) parts.push(`ID ${item.id_text || item.id}`);
        if (item.parent_id_text || item.parent_id) parts.push(`PID ${item.parent_id_text || item.parent_id}`);
        if (item.pickcode) parts.push(`Pickcode ${item.pickcode}`);
        if (item.sha1) parts.push(`SHA1 ${item.sha1}`);
        if (item.modified_at) parts.push(`修改 ${item.modified_at}`);
        return parts;
      },
      createDirPickerFolder() {
        if (!this.dirPickerCanCreateFolder()) return;
        this.openDirPickerNameDialog("mkdir", null);
      },
      renameDirPickerItem(item) {
        if (!this.dirPickerCanRenameItem(item)) return;
        this.openDirPickerNameDialog("rename", item);
      },
      openDirPickerNameDialog(mode, item) {
        const isRename = mode === "rename";
        const currentName = isRename ? String(item && item.name || "").trim() : "";
        this.dirPickerNameDialog = {
          visible: true,
          mode: isRename ? "rename" : "mkdir",
          title: isRename ? `修改${this.dirPickerItemKind(item)}名称` : "新建文件夹",
          name: currentName,
          item: item ? { ...item } : null,
          error: "",
        };
        if (typeof this.$nextTick === "function") {
          this.$nextTick(() => {
            const input = document.querySelector("[data-dir-picker-name-input]");
            if (input) {
              input.focus();
              input.select();
            }
          });
        }
      },
      cancelDirPickerNameDialog() {
        if (this.dirPicker.actionLoading) return;
        this.dirPickerNameDialog = {
          visible: false,
          mode: "mkdir",
          title: "",
          name: "",
          item: null,
          error: "",
        };
      },
      validateDirPickerName(name) {
        const cleaned = String(name || "").trim();
        if (!cleaned) {
          throw new Error("名称不能为空");
        }
        if (/[\\/]/.test(cleaned)) {
          throw new Error("名称不能包含路径分隔符");
        }
        return cleaned;
      },
      async submitDirPickerNameDialog() {
        if (!this.dirPickerNameDialog.visible || this.dirPicker.actionLoading) return;
        let name;
        try {
          name = this.validateDirPickerName(this.dirPickerNameDialog.name);
        } catch (error) {
          this.dirPickerNameDialog.error = error.message || "名称无效";
          return;
        }
        const mode = this.dirPickerNameDialog.mode;
        const item = this.dirPickerNameDialog.item || {};
        if (mode === "rename" && name === String(item.name || "").trim()) {
          this.cancelDirPickerNameDialog();
          return;
        }
        const ok = await this.runDirPickerAction(mode === "rename" ? "/api/dir-picker/rename" : "/api/dir-picker/mkdir", {
          type: this.dirPicker.type || "cloud",
          path: mode === "rename" ? (item.path || "") : (this.dirPicker.current || (this.dirPicker.type === "local" ? "" : "/")),
          id: mode === "rename" ? Number(item.id || item.id_text || 0) : 0,
          name,
          account_id: this.dirPicker.accountId || "",
        }, mode === "rename" ? "名称已修改" : "文件夹已创建");
        if (ok) {
          this.cancelDirPickerNameDialog();
        }
      },
      async runDirPickerAction(endpoint, payload, successMessage) {
        this.dirPicker.actionLoading = true;
        this.dirPicker.error = "";
        try {
          const response = await this.requestJSON(endpoint, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
            timeoutMs: 30000,
          });
          if (response.code !== 200) {
            throw new Error(response.msg || "目录操作失败");
          }
          this.clearDirPickerCacheForCurrentType();
          this.showNotice(response.msg || successMessage || "目录操作完成", "success");
          await this.loadDirPicker(this.dirPicker.current, { force: true });
          return true;
        } catch (error) {
          this.dirPicker.error = error.message || "目录操作失败";
          if (this.dirPickerNameDialog && this.dirPickerNameDialog.visible) {
            this.dirPickerNameDialog.error = this.dirPicker.error;
          }
          this.showNotice(this.dirPicker.error, "warning");
          return false;
        } finally {
          this.dirPicker.actionLoading = false;
        }
      },
      async loadDirPickerRoot() {
        await this.loadDirPicker(this.dirPicker.type === "local" || (this.dirPicker.filesLocalTarget && this.dirPicker.filesAccount === "local") ? "" : "/", { cid: "" });
      },
      async loadDirPicker(targetPath, options = {}) {
        if (this.dirPicker.scope === "files") return this.filesLoadPicker(this.dirPicker.filesLocalTarget && this.dirPicker.filesAccount === "local" ? (targetPath || "") : (targetPath || "/"), options);
        const pickerType = options.pickerType || this.dirPicker.type || "local";
        const requestId = options.requestId || ((Number(this.dirPicker.requestId) || 0) + 1);
        this.dirPicker.requestId = requestId;
        this.dirPicker.loading = true;
        this.dirPicker.error = "";
        this.dirPicker.current = targetPath || (pickerType === "local" ? "" : "/");
        this.dirPicker.currentId = "";
        this.dirPicker.parentId = "";
        this.dirPicker.parent = "";
        this.dirPicker.items = [];
        try {
          let endpoint = "/api/cloud/dirs";
          if (pickerType === "local") {
            endpoint = "/api/local/dirs";          } else if (pickerType === "sub115") {
            endpoint = "/api/sub115/dirs";
          } else if (pickerType === "sub115Pool") {
            endpoint = "/api/sub115/pool/dirs";
          }
          const cached = options.force ? null : this.dirPickerCachedData(pickerType, targetPath);
          if (cached) {
            if (this.dirPickerRequestActive(pickerType, requestId)) {
              this.applyDirPickerData(cached);
            }
            return;
          }
          const params = new URLSearchParams({ path: targetPath || "" });
          params.set("only_dirs", "1");
          const cid = this.normalizeDirPickerCID(options.cid);
          const parentCid = this.normalizeDirPickerCID(options.parentCid);
          if (cid && pickerType !== "local") {
            params.set("cid", cid);
          }
          if (parentCid && pickerType !== "local") {
            params.set("parent_cid", parentCid);
          }
          if (pickerType === "sub115Pool" && this.dirPicker.accountId) {
            params.set("account_id", this.dirPicker.accountId);
          }
          if (options.force) {
            params.set("refresh", "1");
          }
          const payload = await this.requestJSON(endpoint + "?" + params.toString(), { timeoutMs: 15000 });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "读取目录失败");
          }
          if (!this.dirPickerRequestActive(pickerType, requestId)) {
            return;
          }
          const data = this.cacheDirPickerData(pickerType, targetPath, payload.data);
          if (this.dirPickerRequestActive(pickerType, requestId)) {
            this.applyDirPickerData(data);
          }
        } catch (error) {
          if (!this.dirPickerRequestActive(pickerType, requestId)) {
            return;
          }
          if (Object.prototype.hasOwnProperty.call(options, "fallbackPath") && options.fallbackPath !== targetPath) {
            await this.loadDirPicker(options.fallbackPath, { force: options.force, pickerType, requestId });
            return;
          }
          this.dirPicker.error = error.message || "读取目录失败";
          this.dirPicker.items = [];
        } finally {
          if (this.dirPickerRequestActive(pickerType, requestId)) {
            this.dirPicker.loading = false;
          }
        }
      },
      normalizeLocalPickerStart(targetPath) {
        const text = String(targetPath || "").trim();
        if (!text) {
          return "";
        }
        if (/[?*<>|]/.test(text)) {
          return "";
        }
        return text;
      },
      useDirPickerCurrent() {
        if (!this.dirPicker.current) {
          return;
        }
        this.useDirPickerPath(this.dirPicker.current, {
          id: this.dirPicker.currentId,
          id_text: this.dirPicker.currentId,
          path: this.dirPicker.current,
          name: this.dirPicker.current ? this.dirPicker.current.split(/[\\/]/).filter(Boolean).pop() : "",
        });
      },
      useDirPickerPath(targetPath, item) {
        if (this.dirPicker.scope === "files") return this.filesUseTarget(targetPath, item);
        if (this.dirPicker.scope === "filesLocal") return this.filesApplyLocal(targetPath);
        if (!targetPath) {
          return;
        }
        if (this.dirPicker.scope === "sub115Pool" && typeof this.applySub115PoolReceiveDir === "function") {
          this.applySub115PoolReceiveDir(this.dirPicker.field, targetPath, item || {});
        } else if (this.dirPicker.scope === "audiobook" && this.audiobookServiceConfig) {
          this.audiobookServiceConfig[this.dirPicker.field] = targetPath;
        } else if (this.dirPicker.scope === "fuse" && this.fuseForm) {
          this.fuseForm[this.dirPicker.field] = targetPath;
        } else if (this.dirPicker.scope === "transfer") {
          this[this.dirPicker.field] = targetPath;
          if (typeof this.setTransferTargetCID === "function") {
            this.setTransferTargetCID(item && (item.id_text || item.id), targetPath);
          }
          if (typeof this.saveTransferSettings === "function") {
            this.saveTransferSettings();
          }
        } else if (this.dirPicker.scope === "organize" && this.organizeForm) {
          this.organizeForm[this.dirPicker.field] = targetPath;
          if (typeof this.setOrganizeDirCID === "function") {
            this.setOrganizeDirCID(this.dirPicker.field, item && (item.id_text || item.id));
          }        } else if (this.dirPicker.scope === "organizeCategoryRules" && typeof this.applyOrganizeCategoryDir === "function") {
          this.applyOrganizeCategoryDir(targetPath, item || {});
        } else if (this.dirPicker.scope === "interaction" && this.interactionForm) {
          const field = String(this.dirPicker.field || "");
          if (field === "workflow.transfer_target_path") {
            this.interactionForm.workflow.transfer_target_path = targetPath;
          }
        } else if (this.dirPicker.scope === "plugin115FolderClean" && typeof this.apply115FolderCleanDir === "function") {
          this.apply115FolderCleanDir(this.dirPicker.field, targetPath, item || {});
        } else {
          this.strmForm[this.dirPicker.field] = targetPath;
        }
        this.closeDirPicker();
      },
      async generateStrm() {
        if (this.strmSaving || this.strmGenerating || this.isStrmTaskRunning("115_generate")) return;
        this.strmGenerating = true;
        this.applyStrmStatus({ ...(this.strmStatus || {}), running: true, tasks: { ...((this.strmStatus && this.strmStatus.tasks) || {}), "115_generate": true } });
        this.strmResult = null;
        try {
          await this.saveStrmConfig({ quiet: true });
          const payload = await this.requestJSON("/api/strm/generate", { method: "POST" });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "STRM 生成失败");
          }
          this.strmResult = payload.data || null;
          this.showNotice("STRM 同步完成。", "success");
          void this.loadDashboard({ quiet: true, refreshSpace: false, refreshStrm: true });
          if (this.hasAssetDownloadEnabled) {
            void this.downloadStrmAssets({ background: true });
          }
        } catch (error) {
          this.showNotice(error.message || "STRM 生成失败", "warning");
        } finally {
          this.strmGenerating = false;
          await this.refreshStrmStatus({ quiet: true });
        }
      },
      async runStrmIncremental() {
        this.strmIncrementing = true;
        this.applyStrmStatus({ ...(this.strmStatus || {}), running: true, tasks: { ...((this.strmStatus && this.strmStatus.tasks) || {}), "115_incremental": true } });
        this.strmResult = null;
        try {
          const payload = await this.requestJSON("/api/strm/incremental", { method: "POST" });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "事件增量同步失败");
          }
          this.strmResult = payload.data || null;
          this.showNotice(payload.msg || "事件增量同步完成。", "success");
          void this.loadDashboard({ quiet: true, refreshSpace: false, refreshStrm: true });
        } catch (error) {
          this.showNotice(error.message || "事件增量同步失败", "warning");
        } finally {
          this.strmIncrementing = false;
          await this.refreshStrmStatus({ quiet: true });
        }
      },
      async downloadStrmAssets(options) {
        if (this.strmAssetDownloading) {
          return;
        }
        const background = !!(options && options.background);
        this.strmAssetDownloading = true;
        this.applyStrmStatus({ ...(this.strmStatus || {}), running: true, tasks: { ...((this.strmStatus && this.strmStatus.tasks) || {}), "115_assets": true } });
        try {
          const payload = await this.requestJSON("/api/strm/download-assets", { method: "POST" });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "附属文件下载失败");
          }
          this.showNotice(background ? "附属文件后台下载完成。" : "附属文件下载完成。", "success");
          if (background) {
            void this.loadDashboard({ quiet: true, refreshSpace: false, refreshStrm: true });
          }
        } catch (error) {
          this.showNotice(
            background
              ? ("附属文件后台下载失败：" + (error.message || "未知错误"))
              : (error.message || "附属文件下载失败"),
            "warning"
          );
        } finally {
          this.strmAssetDownloading = false;
          await this.refreshStrmStatus({ quiet: true });
        }
      },
      async saveConfig(options) {
        const quiet = options && options.quiet;
        const skipBootstrap = options && options.skipBootstrap;
        const shouldBootstrapOpenApi =
          !skipBootstrap &&
          this.form.USE_OPEN_API &&
          (!this.originalForm ||
            !this.originalForm.USE_OPEN_API ||
            Number(this.originalForm.M115_APP_ID) !== Number(this.form.M115_APP_ID));
        this.saving = true;
        try {
          const payload = await this.requestJSON("/api/config/core", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(this.savePayload),
            timeoutMs: 15000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "保存配置失败");
          }
          this.originalForm = cloneForm(this.form);
          if (!quiet) {
            this.showNotice("配置已保存。", "success");
          }

          if (shouldBootstrapOpenApi) {
            this.showNotice("配置已保存，正在自动初始化 OPENAPI，请稍候。", "success");
            await this.bootstrapOpenApi();
          }
          return true;
        } finally {
          this.saving = false;
        }
      },
      async bootstrapOpenApi() {
        try {
          const payload = await this.requestJSON("/api/openapi/bootstrap", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ app_id: this.form.M115_APP_ID }),
            timeoutMs: 160000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "OPENAPI 自动授权失败");
          }
          this.showNotice("OPENAPI 授权成功。", "success");
        } catch (error) {
          this.showNotice("OPENAPI 自动授权失败：" + error.message, "warning");
        } finally {
          try {
            await this.loadCoreConfig();
          } catch (refreshError) {
            // keep the current form when status refresh fails
          }
        }
      },
      async setOpenApiPreference(enabled) {
        enabled = !!enabled;
        if (this.form.USE_OPEN_API === enabled) {
          return;
        }
        this.form.USE_OPEN_API = enabled;
        try {
          await this.saveConfig({ quiet: true, skipBootstrap: true });
          if (enabled) {
            this.showNotice("正在初始化 OpenAPI，请稍候。", "success");
            await this.bootstrapOpenApi();
            return;
          }
          this.showNotice("已切换为 Cookie 模式。", "success");
        } catch (error) {
          this.showNotice((enabled ? "开启 OpenAPI 失败：" : "切换 Cookie 模式失败：") + (error.message || "未知错误"), "warning");
          try {
            await this.loadCoreConfig();
          } catch (refreshError) {
            // keep the local form if status refresh also fails
          }
        }
      },
      resetConfig() {
        if (this.originalForm) {
          this.form = cloneForm(this.originalForm);
          this.showNotice("已恢复到上次读取的配置。", "warning");
        }
      },
      async saveCoreSettings() {
        if (this.coreSaving) {
          return;
        }
        this.coreSaving = true;
        try {
          await this.saveAIConfig({ quiet: true });
          await this.saveConfig({ quiet: true, skipBootstrap: true });
          if (this.saveOrganizeConfig) {
            await this.saveOrganizeConfig({ quiet: true, skipResolve: true });
          }
          this.showNotice("其他设置已保存。", "success");
          return true;
        } catch (error) {
          this.showNotice(error.message || "保存其他设置失败", "warning");
          return false;
        } finally {
          this.coreSaving = false;
        }
      },
      async probeHTTPProxy() {
        this.proxyChecking = true;
        this.proxyProbeStatus = "";
        this.proxyProbeOK = false;
        try {
          const payload = await this.requestJSON("/api/config/core/proxy-probe", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ HTTP_PROXY: this.form.HTTP_PROXY || "" }),
            timeoutMs: 12000,
          });
          const data = payload.data || {};
          const latency = Number(data.latency_ms || 0);
          const status = data.status_code ? ("HTTP " + data.status_code) : (data.message || "");
          if (payload.code !== 200) {
            throw new Error(payload.msg || data.message || "TMDB 延迟检测失败");
          }
          this.proxyProbeOK = true;
          this.proxyProbeStatus = "TMDB " + latency + "ms" + (status ? " · " + status : "");
        } catch (error) {
          this.proxyProbeStatus = error.message || "TMDB 延迟检测失败";
          this.proxyProbeOK = false;
        } finally {
          this.proxyChecking = false;
        }
      },
      async checkAvailability(forceRefresh = false) {
        const persistedLoginInfo = this.loginInfo && this.loginInfo.configured ? { ...this.loginInfo } : null;
        this.checking = true;
        try {
          const endpoint = forceRefresh ? "/api/cloud/login_info?refresh=1" : "/api/cloud/login_info";
          const payload = await this.requestJSON(endpoint);
          if (payload.code !== 200) {
            this.loginInfo = persistedLoginInfo;
            return;
          }
          this.loginInfo = payload.data || persistedLoginInfo;
        } catch (error) {
          this.loginInfo = persistedLoginInfo;
        } finally {
          this.checking = false;
        }
      },
      async startQRCodeLogin() {
        return mainQRCodeLoginFlow.start(this);
      },
      async renderQRCode(content) {
        this.qrImage = "";
        this.qrContent = "";
        await this.$nextTick();
        const mount = this.$refs.qrMount;
        if (mount) {
          mount.innerHTML = "";
        }
        if (!content) {
          return;
        }
        if (/^data:image\//i.test(content)) {
          this.qrImage = content;
          return;
        }
        this.qrContent = content;
        await this.$nextTick();
        if (window.QRCode && this.$refs.qrMount) {
          new window.QRCode(this.$refs.qrMount, {
            text: content,
            width: 220,
            height: 220,
          });
        }
      },
      startPolling() {
        mainQRCodeLoginFlow.startPolling(this);
      },
      stopPolling() {
        mainQRCodeLoginFlow.stopPolling(this);
      },
      async pollQRCode() {
        return mainQRCodeLoginFlow.poll(this);
      },
      async bindDevice() {
        if (!this.qrToken) {
          return;
        }
        this.qrBinding = true;
        try {
          const payload = await this.requestJSON("/api/cloud/bind_device", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              uid: this.qrToken.uid,
              app: this.form.DEVICE_TYPE,
            }),
          });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "绑定设备失败");
          }
          this.qrStatus = "登录成功，Cookie 已写入";
          this.showNotice("扫码登录成功。", "success");
          await this.checkAvailability(true);
        } catch (error) {
          this.qrStatus = error.message || "绑定设备失败";
          this.showNotice(this.qrStatus, "warning");
        } finally {
          this.qrBinding = false;
        }
      },
      showNotice(message, type) {
        const text = String(message || "").trim();
        if (!text) {
          return;
        }
        window.clearTimeout(this.noticeTimer);
        this.notice = text;
        this.noticeType = type || "warning";
        const baseDuration = this.noticeType === "success" ? 2200 : 3600;
        const duration = Math.min(6000, Math.max(baseDuration, text.length * 90));
        this.noticeTimer = window.setTimeout(() => {
          this.notice = "";
        }, duration);
      },
      openLogViewer() {
        this.userMenuOpen = false;
        this.networkTestOpen = false;
        this.clearTopbarTestResults();
        this.setActiveNav("logs");
      },
      toggleUserMenu() {
        this.userMenuOpen = !this.userMenuOpen;
        this.networkTestOpen = false;
        this.clearTopbarTestResults();
      },
      openAccountFromUserMenu() {
        this.userMenuOpen = false;
        this.openAccountDialog();
      },
      openAuthSettingsFromUserMenu() {
        this.userMenuOpen = false;
        this.authSettingsModal = true;
        this.authForm.newUsername = this.auth.username || this.authForm.newUsername || "";
      },
      closeAuthSettingsModal() {
        this.authSettingsModal = false;
      },
      async saveAuthSettingsFromModal() {
        if (await this.saveAuthPassword()) {
          this.closeAuthSettingsModal();
        }
      },
      openCoreFromUserMenu() {
        this.userMenuOpen = false;
        this.setActiveNav("core");
      },
      restartFromUserMenu() {
        this.userMenuOpen = false;
        this.restartApplication();
      },
      logoutFromUserMenu() {
        this.userMenuOpen = false;
        this.logoutAuth();
      },
      clearTopbarTestResults() {
        this.networkTestResults = [];
        this.networkTestDurationMS = 0;
        this.networkTestError = "";
        this.networkTestAt = "";
        this.aiRecognitionResult = null;
        this.aiRecognitionError = "";
        this.aiRecognitionAt = "";
        this.interactionTestResults = [];
        this.interactionTestError = "";
        this.interactionTestAt = "";
      },
      toggleNetworkTestMenu() {
        this.networkTestOpen = !this.networkTestOpen;
        if (this.networkTestOpen) {
          this.userMenuOpen = true;
        }
        if (!this.networkTestOpen) {
          this.clearTopbarTestResults();
        }
      },
      async runNetworkTest() {
        this.networkTesting = true;
        this.networkTestError = "";
        this.aiRecognitionResult = null;
        this.aiRecognitionError = "";
        this.aiRecognitionAt = "";
        this.interactionTestResults = [];
        this.interactionTestError = "";
        this.interactionTestAt = "";
        try {
          const payload = await this.requestJSON("/api/config/core/network-test", {
            method: "POST",
            timeoutMs: 25000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "网络测试失败");
          }
          const data = payload.data || {};
          this.networkTestResults = Array.isArray(data.results) ? data.results : [];
          this.networkTestDurationMS = Number(data.duration_ms || 0);
          this.networkTestAt = new Date().toLocaleTimeString();
          if (!this.networkTestResults.length) {
            this.networkTestError = "没有返回测试结果";
          }
        } catch (error) {
          this.networkTestError = error.message || "网络测试失败";
        } finally {
          this.networkTesting = false;
        }
      },
      async runAIRecognitionTest() {
        this.aiRecognitionTesting = true;
        this.aiRecognitionError = "";
        this.networkTestResults = [];
        this.networkTestError = "";
        this.networkTestDurationMS = 0;
        this.networkTestAt = "";
        this.interactionTestResults = [];
        this.interactionTestError = "";
        this.interactionTestAt = "";
        try {
          const input = (this.aiRecognitionInput || "西虹市首富").trim() || "西虹市首富";
          this.aiRecognitionInput = input;
          const payload = await this.requestJSON("/api/config/core/ai-recognition-test", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ input }),
            timeoutMs: 45000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "AI识别测试失败");
          }
          this.aiRecognitionResult = payload.data || null;
          this.aiRecognitionAt = new Date().toLocaleTimeString();
          if (!this.aiRecognitionResult) {
            this.aiRecognitionError = "没有返回测试结果";
          }
        } catch (error) {
          this.aiRecognitionError = error.message || "AI识别测试失败";
        } finally {
          this.aiRecognitionTesting = false;
        }
      },
      networkLatencyText(item) {
        if (!item || !item.reachable) {
          return "失败";
        }
        const latency = Number(item.latency_ms || 0);
        return latency > 0 ? latency + "ms" : "已连接";
      },
      aiRecognitionMeta(result) {
        if (!result) {
          return "";
        }
        const parts = [];
        if (result.type) {
          parts.push(result.type);
        }
        if (result.year) {
          parts.push(result.year);
        }
        if (result.tmdb_id) {
          parts.push("TMDB " + result.tmdb_id);
        }
        if (typeof result.confidence === "number") {
          parts.push("可信度 " + Math.round(result.confidence * 100) + "%");
        }
        return parts.join(" · ");
      },
      aiErrorLabel(type) {
        const map = {
          not_configured: "未配置",
          auth_failed: "鉴权失败",
          upstream_timeout: "上游超时",
          upstream_bad_gateway: "上游网关异常",
          protocol_mismatch: "接口协议不兼容",
          rate_limited: "请求受限",
          network_error: "网络异常",
        };
        return map[type] || type || "";
      },
      aiRecognitionProviderText(ai) {
        if (!ai) {
          return "";
        }
        const parts = [];
        if (ai.provider) {
          parts.push(ai.provider);
        }
        if (ai.model) {
          parts.push(ai.model);
        }
        if (ai.fallback) {
          parts.push("备用接管");
        }
        if (ai.error_type) {
          parts.push(this.aiErrorLabel(ai.error_type));
        }
        return parts.join(" · ");
      },
      aiRecognitionRawText(result) {
        if (!result) {
          return "";
        }
        return JSON.stringify({
          name: result.name || "",
          year: result.year || "",
          type: result.type || "",
          season: result.season ?? null,
          episode: result.episode ?? null,
          tmdb_id: result.tmdb_id || "",
          confidence: result.confidence ?? null,
          reason: result.reason || "",
        });
      },
      tmdbRecognitionMeta(result) {
        if (!result) {
          return "";
        }
        const parts = [];
        if (result.tmdb_id) {
          parts.push("TMDB " + result.tmdb_id);
        }
        if (result.type) {
          parts.push(result.type);
        }
        if (result.year) {
          parts.push(result.year);
        }
        if (Array.isArray(result.origin_country) && result.origin_country.length) {
          parts.push(result.origin_country.join(","));
        }
        if (Array.isArray(result.genre_ids) && result.genre_ids.length) {
          parts.push("genre " + result.genre_ids.slice(0, 4).join(","));
        }
        return parts.join(" · ");
      },
      handlePopState() {
        this.setActiveNav(navFromPath() || "dashboard", { skipURL: true });
      },
      handleVisibilityChange() {
        if (document.hidden) this.flushAudiobookProgress();
        else this.syncAudiobookProgressAccount();
        if (this.filesSyncPolling) this.filesSyncPolling();
        if (this.syncFuseCachePolling) this.syncFuseCachePolling();
        if (!document.hidden && this.activeNav === "dashboard") {
          void this.safeModuleTask("dashboard", () => this.loadDashboard({ quiet: true, refreshSpace: false }), { quiet: true });
        }
        if (!document.hidden && this.accountLoginActive) {
          if (this.accountProvider === "115" && this.pollTimer) {
            void this.pollQRCode();
          }
          if (this.accountProvider === "sub115Pool" && this.sub115PoolPollTimer && this.pollSub115PoolQRCode) {
            void this.pollSub115PoolQRCode();
          }
        }
      },
      handleWindowMessage(event) {
        if (event.origin !== window.location.origin || !event.data) {
          return;
        }
        if (event.data.type === "flowpan:logs-back") {
          this.setActiveNav("dashboard");
          return;
        }
        if (event.data.type === "flowpan:auth-required") {
          this.auth = { ...this.auth, checked: true, authenticated: false };
          this.refreshAuthBackground();
          document.body.classList.add("auth-start");
          this.restartAuthWallpaperRotation();
        }
      },
    },
    template: `
      <div>
        <div v-if="auth.checked && !auth.authenticated" class="modal-mask auth-mask" :style="authBackgroundStyle">
          <div v-if="authWallpaperMeta.title || authWallpaperMeta.overview" class="auth-intro">
            <span>{{ authWallpaperMeta.source || "影视推荐" }}</span>
            <strong v-if="authWallpaperMeta.title">{{ authWallpaperMeta.title }}</strong>
            <p v-if="authWallpaperMeta.overview">{{ authWallpaperMeta.overview }}</p>
          </div>
          <section class="auth-modal">
            <header class="auth-modal-head">
              <strong>{{ auth.configured ? "登录 Flowpan" : "首次设置账号密码" }}</strong>
            </header>
            <div class="auth-modal-body">
              <label class="plugin-modal-field">
                <span>账号</span>
                <input v-model.trim="authForm.username" class="input" type="text" autocomplete="username" @keyup.enter="submitAuth()" />
              </label>
              <label class="plugin-modal-field">
                <span>密码</span>
                <input v-model="authForm.password" class="input" type="password" :autocomplete="auth.configured ? 'current-password' : 'new-password'" @keyup.enter="submitAuth()" />
              </label>
              <label v-if="auth.configured" class="auth-remember">
                <input v-model="authForm.remember" type="checkbox" />
                <span>记住密码</span>
              </label>
              <div v-if="authMessage" class="alert warning">{{ authMessage }}</div>
            </div>
            <footer class="auth-modal-foot">
              <button class="button primary" type="button" :disabled="authSaving" @click="submitAuth()">
                {{ authSaving ? "处理中" : (auth.configured ? "登录" : "保存并登录") }}
              </button>
            </footer>
          </section>
        </div>

        <div v-if="auth.checked && auth.authenticated" class="layout">
        <aside class="sidebar">
          <div class="sidebar-brand">
            <img src="/assets/logo/logo.svg" alt="" />
            <span>
              <strong>Flowpan</strong>
              <small>媒体资源管理</small>
            </span>
          </div>
          <div class="nav-group">
            <button
              class="nav-item"
              :class="{ active: activeNav === 'dashboard' }"
              type="button"
              @click="setActiveNav('dashboard')"
            >
              <span class="nav-main"><span class="nav-icon dashboard"></span><span class="nav-label">仪表盘</span></span>
            </button>
${transferNavTemplate}
${organizeNavTemplate}
            <button
              class="nav-item"
              :class="{ active: activeNav === 'strm' }"
              type="button"
              @click="setActiveNav('strm')"
            >
              <span class="nav-main"><span class="nav-icon strm"></span><span class="nav-label">STRM配置</span></span>
            </button>
${filesNavTemplate}
${audiobookNavTemplate}
${fuseNavTemplate}
${embyNavTemplate}
            <button
              class="nav-item"
              :class="{ active: activeNav === 'plugin' }"
              type="button"
              @click="setActiveNav('plugin')"
            >
              <span class="nav-main"><span class="nav-icon plugin"></span><span class="nav-label">辅助插件</span></span>
            </button>
          </div>
          <div class="sidebar-status">
            <span class="sidebar-status-dot"></span>
            <span><strong>服务运行正常</strong><small>Flowpan 工作台</small></span>
          </div>
        </aside>

        <main class="main" :class="{ 'logs-main': activeNav === 'logs' }">
          <div class="topbar">
            <div class="topbar-breadcrumb"><span>工作台</span><i>/</i><strong>{{ activePanelTitle }}</strong></div>
            <div class="topbar-actions">
              <button class="topbar-button" type="button" @click="openLogViewer()">日志</button>
            <div ref="userMenuBox" class="topbar-user" @click.stop>
              <button class="topbar-user-trigger" :class="{ active: userMenuOpen }" type="button" @click="toggleUserMenu()">
                <span class="topbar-user-avatar">{{ (auth.username || "A").slice(0, 1).toUpperCase() }}</span>
                <span>{{ auth.username || "admin" }}</span>
              </button>
              <div v-if="userMenuOpen" class="topbar-user-menu" :class="{ 'test-open': networkTestOpen }">
                <button class="topbar-user-profile" type="button" @click="openAuthSettingsFromUserMenu()">
                  <span class="topbar-user-avatar large">{{ (auth.username || "A").slice(0, 1).toUpperCase() }}</span>
                  <span>
                    <small>管理员</small>
                    <strong>{{ auth.username || "admin" }}</strong>
                  </span>
                </button>
                <div class="topbar-user-divider"></div>
                <button class="topbar-user-item" type="button" @click="openAccountFromUserMenu()">
                  <span>账号中心</span>
                </button>
                <button class="topbar-user-item" type="button" @click="openCoreFromUserMenu()">
                  <span>系统设置</span>
                </button>
                <div ref="networkTestBox" class="topbar-test topbar-user-test" @click.stop>
                  <button class="topbar-user-item" :class="{ active: networkTestOpen }" type="button" @click="toggleNetworkTestMenu()"><span>测试</span></button>
                  <div v-if="networkTestOpen" class="topbar-menu network-test-menu">
                    <label class="ai-test-field">
                      <span>AI识别输入</span>
                      <input v-model.trim="aiRecognitionInput" type="text" placeholder="西虹市首富" />
                    </label>
                    <div class="test-menu-actions">
                      <button class="button primary network-test-run" type="button" :disabled="networkTesting" @click="runNetworkTest()">
                        {{ networkTesting ? "测试中" : "网络测试" }}
                      </button>
                      <button class="button primary network-test-run" type="button" :disabled="aiRecognitionTesting" @click="runAIRecognitionTest()">
                        {{ aiRecognitionTesting ? "识别中" : "AI识别测试" }}
                      </button>
                      <button class="button primary network-test-run" type="button" :disabled="interactionTesting" @click="runInteractionTest()">
                        {{ interactionTesting ? "发送中" : "交互测试" }}
                      </button>
                    </div>
                    <div v-if="networkTestError" class="alert warning network-test-error">{{ networkTestError }}</div>
                    <div v-if="aiRecognitionError" class="alert warning network-test-error">{{ aiRecognitionError }}</div>
                    <div v-if="interactionTestError" class="alert warning network-test-error">{{ interactionTestError }}</div>
                    <div v-if="networkTestResults.length" class="network-test-list">
                      <div
                        v-for="item in networkTestResults"
                        :key="item.key"
                        class="network-test-row ai-test-message-row"
                        :class="{ ok: item.reachable, failed: !item.reachable }"
                      >
                        <span>{{ item.name }} · {{ item.proxy ? "代理" : "直连" }}</span>
                        <strong>{{ networkLatencyText(item) }}</strong>
                      </div>
                    </div>
                    <div v-if="networkTestResults.length" class="network-test-foot">
                      <span>整轮耗时 {{ networkTestDurationMS }}ms</span>
                      <span v-if="networkTestAt">{{ networkTestAt }}</span>
                    </div>
                    <div v-if="interactionTestResults && interactionTestResults.length" class="network-test-list">
                      <div
                        v-for="item in interactionTestResults"
                        :key="item.channel"
                        class="network-test-row ai-test-message-row"
                        :class="{ ok: item.ok, failed: !item.ok && !item.skipped }"
                      >
                        <span>{{ item.name }}</span>
                        <small>{{ item.skipped ? '跳过：' + item.message : item.message }}</small>
                      </div>
                    </div>
                    <div v-if="interactionTestResults && interactionTestResults.length" class="network-test-foot">
                      <span>交互测试</span>
                      <span v-if="interactionTestAt">{{ interactionTestAt }}</span>
                    </div>
                    <div v-if="aiRecognitionResult" class="ai-test-result">
                      <div
                        v-if="aiRecognitionResult.ai && aiRecognitionProviderText(aiRecognitionResult.ai)"
                        class="network-test-row ai-test-message-row"
                        :class="{ ok: aiRecognitionResult.ai.reachable, failed: !aiRecognitionResult.ai.reachable }"
                      >
                        <span>AI</span>
                        <small>{{ aiRecognitionProviderText(aiRecognitionResult.ai) }}</small>
                      </div>
                      <div
                        v-if="aiRecognitionResult.ai && aiRecognitionResult.ai.message"
                        class="network-test-row"
                        :class="{ failed: true }"
                      >
                        <span>AI</span>
                        <small>{{ aiRecognitionResult.ai.message }}</small>
                      </div>
                      <div v-if="aiRecognitionResult.ai && aiRecognitionResult.ai.result && (aiRecognitionResult.ai.result.name || aiRecognitionResult.ai.result.reason)" class="ai-test-detail ai-test-ai-detail">
                        <strong>{{ aiRecognitionResult.ai.result.name }}</strong>
                        <small>{{ aiRecognitionMeta(aiRecognitionResult.ai.result) }}</small>
                        <small v-if="aiRecognitionResult.ai.result.reason">{{ aiRecognitionResult.ai.result.reason }}</small>
                        <code>{{ aiRecognitionRawText(aiRecognitionResult.ai.result) }}</code>
                      </div>
                      <div
                        class="network-test-row ai-test-message-row"
                        :class="{ ok: aiRecognitionResult.tmdb && aiRecognitionResult.tmdb.reachable, failed: !aiRecognitionResult.tmdb || !aiRecognitionResult.tmdb.reachable }"
                      >
                        <span>TMDB</span>
                        <small>{{ aiRecognitionResult.tmdb && aiRecognitionResult.tmdb.message ? aiRecognitionResult.tmdb.message : tmdbRecognitionMeta(aiRecognitionResult.tmdb && aiRecognitionResult.tmdb.result) }}</small>
                      </div>
                      <div v-if="aiRecognitionResult.tmdb && aiRecognitionResult.tmdb.result && aiRecognitionResult.tmdb.result.title" class="ai-test-detail ai-test-media">
                        <img v-if="aiRecognitionResult.tmdb.poster_url" class="ai-test-poster" :src="aiRecognitionResult.tmdb.poster_url" alt="封面" />
                        <span class="ai-test-copy">
                          <strong>{{ aiRecognitionResult.tmdb.result.title }}</strong>
                          <small>{{ tmdbRecognitionMeta(aiRecognitionResult.tmdb.result) }}</small>
                        </span>
                      </div>
                      <div class="network-test-foot">
                        <span>总耗时 {{ aiRecognitionResult.duration_ms || 0 }}ms</span>
                        <span v-if="aiRecognitionAt">{{ aiRecognitionAt }}</span>
                      </div>
                    </div>
                  </div>
                </div>
                <div class="topbar-user-divider"></div>
                <button class="topbar-user-item" type="button" :disabled="restartSubmitting" @click="restartFromUserMenu()">
                  <span>{{ restartSubmitting ? "重启中" : "重启" }}</span>
                </button>
                <div class="topbar-user-divider"></div>
                <button class="topbar-user-logout" type="button" @click="logoutFromUserMenu()">退出登录</button>
              </div>
            </div>
            </div>
          </div>
          <div v-if="activeNav !== 'dashboard' && activeNav !== 'logs'" class="workspace-head" :class="'workspace-head-' + activeNav">
            <div>
              <h1>{{ activePanelTitle }}</h1>
              <p v-if="activePanelDescription">{{ activePanelDescription }}</p>
            </div>
            <div v-if="activeNav === 'plugin'" class="workspace-head-actions">
              <plugin-market :request-json="requestJSON" @changed="$refs.pluginCatalog && $refs.pluginCatalog.load()"></plugin-market>
            </div>
            <div v-if="activeNav === 'transfer'" class="workspace-head-actions">
              <button class="button" type="button" :disabled="isTransferBusy('tasks') || isTransferBusy('stats')" @click="loadTransferPage()">
                {{ isTransferBusy('tasks') || isTransferBusy('stats') ? "刷新中" : "刷新" }}
              </button>
            </div>
          </div>
          <section v-if="activePanelError" class="config-panel module-error-panel">
            <div class="module-error-card">
              <strong>{{ activePanelTitle }}页面异常</strong>
              <p>{{ activePanelError }}</p>
              <div class="module-error-actions">
                <button class="button primary" type="button" @click="retryActivePanel()">重试</button>
                <button class="button" type="button" @click="setActiveNav('dashboard')">返回仪表盘</button>
              </div>
            </div>
          </section>

          <section v-else-if="activeNav === 'dashboard'" class="dashboard-panel"><plugin-contributions :request-json="requestJSON" point="dashboard"></plugin-contributions>
            <div class="dashboard-head">
              <div>
                <h2>仪表盘</h2>
                <p>本地 STRM、系统状态和 API 调用概览</p>
              </div>
              <button class="button primary" type="button" :disabled="dashboard.loading" @click="loadDashboard({ refreshSpace: false, refreshEmby: true, refreshStrm: true })">
                {{ dashboard.loading ? "刷新中" : "刷新" }}
              </button>
            </div>

            <div class="dashboard-scroll-body">
            <div class="dashboard-grid">
              <article class="dashboard-card">
                <span>STRM 文件</span>
                <strong>{{ dashboardStats.strm.files || 0 }}</strong>
                <small>{{ dashboardPathText }}</small>
              </article>
              <article class="dashboard-card">
                <span>字幕文件</span>
                <strong>{{ dashboardStats.strm.subtitles || 0 }}</strong>
                <small>srt / ass / ssa / vtt / sub / idx</small>
              </article>
              <article class="dashboard-card dashboard-card-clickable" @click="openApiBreakdownModal()" title="点击查看账号 API 调用明细">
                <div class="dashboard-card-head">
                  <span>账号 API 调用</span>
                  <span class="dashboard-card-badge">明细</span>
                </div>
                <strong>{{ dashboardStats.api_calls.total || 0 }}</strong>
                <small>点击查看调用明细</small>
              </article>
              <article class="dashboard-card">
                <span>CPU</span>
                <strong>{{ formatDashboardPercent(dashboardStats.system.cpu && dashboardStats.system.cpu.percent) }}</strong>
                <small>当前系统使用率</small>
              </article>
              <article class="dashboard-card">
                <span>内存</span>
                <strong>{{ formatDashboardPercent(dashboardStats.system.memory && dashboardStats.system.memory.percent) }}</strong>
                <small>{{ (dashboardStats.system.memory && dashboardStats.system.memory.used) || "--" }} / {{ (dashboardStats.system.memory && dashboardStats.system.memory.total) || "--" }}</small>
              </article>
              <article class="dashboard-card">
                <span>存储</span>
                <strong>{{ formatDashboardPercent(dashboardStats.system.storage && dashboardStats.system.storage.percent) }}</strong>
                <small>{{ (dashboardStats.system.storage && dashboardStats.system.storage.used) || "--" }} / {{ (dashboardStats.system.storage && dashboardStats.system.storage.total) || "--" }}</small>
              </article>
              <article class="dashboard-card network-speed">
                <span>网络实时速度</span>
                <strong>↓ {{ (dashboardStats.system.network && dashboardStats.system.network.receive_speed) || "--" }}</strong>
                <small>↑ {{ (dashboardStats.system.network && dashboardStats.system.network.transmit_speed) || "--" }}</small>
              </article>
              <article class="dashboard-card dashboard-card-clickable dashboard-fuse-card" :data-state="dashboardFuseStatus.tone" role="button" tabindex="0" aria-label="打开 FUSE 挂载配置" aria-live="polite" @click="setActiveNav('fuse')" @keydown.enter.prevent="setActiveNav('fuse')" @keydown.space.prevent="setActiveNav('fuse')">
                <span>FUSE 挂载</span>
                <strong>{{ dashboardFuseStatus.label }}</strong>
                <small v-if="dashboardFuse && (dashboardFuse.enabled || dashboardFuse.mounted)">{{ dashboardFuse.pan_path || '/' }} → {{ dashboardFuse.mountpoint || '--' }}{{ dashboardFuse.mounted ? (dashboardFuse.writable ? ' · 读写' : ' · 只读') : '' }}</small>
                <small v-else>按需读取云盘文件</small>
                <small v-if="dashboardFuse && dashboardFuse.error" class="dashboard-fuse-error">{{ dashboardFuse.error }}</small>
              </article>
            </div>



${embyDashboardTemplate}

            <div v-if="dashboardErrors.length" class="dashboard-note">
              <div v-for="item in dashboardErrors" :key="item">{{ item }}</div>
            </div>
            </div>
          </section>

          <section v-else-if="activeNav === 'core'" class="config-panel transfer-panel core-settings-panel">
            <div class="transfer-layout core-settings-layout">
              <article class="transfer-card organize-ai-card core-ai-entry-card">
                <button class="core-config-button ai" type="button" @click="openAIConfigModal()">
                  <span class="core-config-dot active"></span>
                  <span class="core-config-copy">
                    <strong>AI 设置</strong>
                    <small>{{ aiForm.openai_model || "点击配置模型、API 和备用 AI" }}</small>
                  </span>
                  <span class="core-config-emblem">AI</span>
                </button>
                <div v-if="aiConfigModal" class="modal-mask core-config-mask" @click.self="closeAIConfigModal()">
                  <article class="dir-modal core-config-modal ai-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>AI 设置</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeAIConfigModal()">×</button>
                    </div>


                <section class="ai-settings-section">
                  <div class="ai-section-head">
                    <div>
                      <strong>LLM 连接</strong>
                      <small>主模型配置会同时用于整理 AI 和智能助手。</small>
                    </div>
                  </div>
                  <div class="transfer-form-grid organize-form-grid organize-form-grid-2 ai-form-grid">
                    <label class="plugin-modal-field">
                      <span>服务商</span>
                      <select v-model="aiForm.provider" class="input" @change="onAIProviderChanged()">
                        <option v-if="aiProvidersLoading" value="">加载中...</option>
                        <option v-for="provider in aiProviders" :key="'ai-provider-' + provider.id" :value="provider.id">{{ provider.name }}</option>
                        <option v-if="!aiProviders.length" value="custom">自定义 API</option>
                      </select>
                    </label>
                    <label class="plugin-modal-field">
                      <span>模型</span>
                      <div class="ai-model-picker">
                        <select class="input" :value="aiModelSelectValue()" @change="onAIModelSelectChanged($event.target.value)">
                          <option value="">请选择模型</option>
                          <option v-for="model in aiModelOptions()" :key="'ai-model-' + model.id" :value="model.id">{{ aiModelOptionLabel(model) }}</option>
                          <option value="__custom__">自定义模型 ID...</option>
                        </select>
                        <button class="button secondary" type="button" :disabled="aiModelsLoading" @click="refreshAIModels(true)">{{ aiModelsLoading ? "获取中" : "获取模型" }}</button>
                      </div>
                      <input v-if="aiModelCustomMode || aiModelSelectValue() === '__custom__'" v-model.trim="aiForm.openai_model" class="input ai-model-custom-input" placeholder="输入自定义模型 ID" />
                      <small v-if="aiModelRefreshMessage" class="field-hint">{{ aiModelRefreshMessage }}</small>
                    </label>
                    <label class="plugin-modal-field">
                      <span>Base URL 预设</span>
                      <select v-model="aiForm.base_url_preset" class="input" @change="onAIBaseURLPresetChanged()">
                        <option value="">自定义</option>
                        <option v-for="preset in aiBaseURLPresets()" :key="'ai-base-preset-' + preset.id" :value="preset.id">{{ preset.label }}</option>
                      </select>
                    </label>
                    <label class="plugin-modal-field">
                      <span>接口协议</span>
                      <select v-model="aiForm.openai_wire_api" class="input">
                        <option value="chat_completions">OpenAI 兼容 / Chat Completions</option>
                        <option value="responses">OpenAI Responses</option>
                      </select>
                    </label>
                    <label class="plugin-modal-field">
                      <span>Base URL</span>
                      <input v-model.trim="aiForm.openai_base_url" class="input" placeholder="https://api.deepseek.com" @blur="onAIBaseURLChanged()" />
                    </label>
                    <label class="plugin-modal-field">
                      <span>API Key</span>
                      <input v-model.trim="aiForm.openai_api_key" class="input" type="password" autocomplete="new-password" />
                    </label>
                    <label class="plugin-modal-field ai-proxy-field">
                      <span>系统代理</span>
                      <label class="checkbox-row">
                        <input type="checkbox" v-model="aiForm.openai_use_proxy" />
                        <span>使用系统代理</span>
                      </label>
                      <small class="field-hint">开启后，获取模型、测试调用和实际 AI 请求都会使用高级设置中的 HTTP 代理。</small>
                    </label>
                    <label class="plugin-modal-field">
                      <span>思考等级</span>
                      <select v-model="aiForm.openai_reasoning_effort" class="input">
                        <option value="">自动</option>
                        <option value="minimal">关闭 / minimal</option>
                        <option value="low">低</option>
                        <option value="medium">中</option>
                        <option value="high">高</option>
                        <option value="xhigh">极高</option>
                      </select>
                    </label>
                    <label class="plugin-modal-field">
                      <span>失败冷却(秒)</span>
                      <input v-model.number="aiForm.cooldown_seconds" class="input" type="number" min="1" step="1" />
                    </label>
                  </div>
                </section>

                <section class="ai-settings-section">
                  <div class="ai-section-head">
                    <div>
                      <strong>运行参数</strong>
                      <small>控制上下文、温度、超时和工具调用预算。</small>
                    </div>
                  </div>
                  <div class="transfer-form-grid organize-form-grid organize-form-grid-2 ai-form-grid">
                    <label class="plugin-modal-field">
                      <span>最大上下文(tokens)</span>
                    </label>
                    <label class="plugin-modal-field">
                      <span>温度</span>
                    </label>
                    <label class="plugin-modal-field">
                      <span>请求超时(ms)</span>
                      <input v-model.number="aiForm.timeout_ms" class="input" type="number" min="3000" step="1000" />
                    </label>
                    <label class="plugin-modal-field">
                      <span>总结超时(ms)</span>
                      <input v-model.number="aiForm.summary_timeout_ms" class="input" type="number" min="3000" step="1000" />
                    </label>
                    <label class="plugin-modal-field">
                      <span>最大迭代</span>
                    </label>
                    <label class="plugin-modal-field">
                      <span>最大工具数</span>
                    </label>
                    <label class="plugin-modal-field">
                      <span>工具超时(秒)</span>
                    </label>
                  </div>
                </section>

                <section class="ai-settings-section">
                  <div class="ai-section-head">
                    <div>
                      <strong>备用模型</strong>
                      <small>主模型失败后按顺序切换，适合放不同服务商或不同线路。</small>
                    </div>
                    <button class="button secondary" type="button" @click="addAIFallback()">新增备用</button>
                  </div>
                  <div v-if="aiForm.fallbacks && aiForm.fallbacks.length" class="ai-fallback-list">
                    <div v-for="(fallback, index) in aiForm.fallbacks" :key="'ai-fallback-' + index" class="ai-fallback-row transfer-form-grid organize-form-grid organize-form-grid-2">
                      <label class="plugin-modal-field">
                        <span>名称</span>
                        <input v-model.trim="fallback.name" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>模型</span>
                        <input v-model.trim="fallback.model" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>Base URL</span>
                        <input v-model.trim="fallback.base_url" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>API Key</span>
                        <input v-model.trim="fallback.api_key" class="input" type="password" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>接口协议</span>
                        <select v-model="fallback.wire_api" class="input">
                          <option value="chat_completions">Chat Completions</option>
                          <option value="responses">Responses</option>
                        </select>
                      </label>
                      <label class="plugin-modal-field">
                        <span>推理强度</span>
                        <select v-model="fallback.reasoning_effort" class="input">
                          <option value="">默认</option>
                          <option value="minimal">minimal</option>
                          <option value="low">low</option>
                          <option value="medium">medium</option>
                          <option value="high">high</option>
                          <option value="xhigh">xhigh</option>
                        </select>
                      </label>
                      <button class="button danger ai-fallback-remove" type="button" @click="removeAIFallback(index)">删除备用</button>
                    </div>
                  </div>
                </section>
            <div class="dir-actions">
                  <button class="button" type="button" @click="closeAIConfigModal()">取消</button>
                  <button class="button primary" type="button" :disabled="coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save'))" @click="saveAIConfigFromModal()">
                    {{ coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save')) ? "保存中" : "确认" }}
                  </button>
                </div>
                  </article>
                </div>
              </article>

${interactionCoreTemplate}

              <article class="transfer-card core-emby-card core-config-entry-card">
                <button class="core-config-button emby" type="button" @click="openEmbyConfigModal()">
                  <span class="core-config-dot" :class="{ active: embyForm.enabled }"></span>
                  <span class="core-config-copy">
                    <strong>Emby配置</strong>
                    <small>{{ embyForm.target_url || "点击配置 Emby 地址、API Key 和看板数量" }}</small>
                  </span>
                  <span class="core-config-emblem">Emby</span>
                </button>
                <div v-if="embyConfigModal" class="modal-mask core-config-mask" @click.self="closeEmbyConfigModal()">
                  <article class="dir-modal core-config-modal emby-dashboard-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>Emby 地址、API Key 与看板数量</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeEmbyConfigModal()">×</button>
                    </div>
                    <div class="transfer-form-grid organize-form-grid organize-form-grid-2">
                      <label class="plugin-modal-field">
                        <span>Emby 地址</span>
                        <input v-model.trim="embyForm.target_url" class="input" type="text" placeholder="http://127.0.0.1:8096" autocomplete="off" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>API Key</span>
                        <input v-model.trim="embyForm.api_key" class="input" type="text" placeholder="可选" autocomplete="off" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>最近播放数量</span>
                        <input v-model.number="embyForm.recent_watched_limit" class="input" type="number" min="1" max="64" step="1" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>最近入库数量</span>
                        <input v-model.number="embyForm.recently_added_limit" class="input" type="number" min="1" max="64" step="1" />
                      </label>
                    </div>
                    <div class="account-alert">保存后会刷新 Emby 看板缓存；数量范围 1-64。</div>
                    <div class="dir-actions">
                      <button class="button" type="button" @click="closeEmbyConfigModal()">取消</button>
                      <button class="button primary" type="button" :disabled="embySaving" @click="saveEmbyConfigFromModal()">
                        {{ embySaving ? "保存中" : "确认" }}
                      </button>
                    </div>
                  </article>
                </div>
              </article>

${fntvCoreTemplate}

              <article class="transfer-card core-proxy-card core-config-entry-card">
                <button class="core-config-button proxy" type="button" @click="openProxyConfigModal()">
                  <span class="core-config-dot" :class="{ active: form.HTTP_PROXY }"></span>
                  <span class="core-config-copy">
                    <strong>网络代理</strong>
                    <small>{{ form.HTTP_PROXY || "点击配置 HTTP 代理" }}</small>
                  </span>
                  <span class="core-config-emblem">代理</span>
                </button>
                <div v-if="proxyConfigModal" class="modal-mask core-config-mask" @click.self="closeProxyConfigModal()">
                  <article class="dir-modal core-config-modal proxy-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>网络代理</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeProxyConfigModal()">×</button>
                    </div>
                    <div class="transfer-form-grid organize-form-grid">
                      <label class="plugin-modal-field">
                        <span>HTTP代理</span>
                        <input id="http-proxy" v-model.trim="form.HTTP_PROXY" class="input" type="text" placeholder="http://127.0.0.1:7890" autocomplete="off" />
                      </label>
                    </div>
                    <div v-if="proxyProbeStatus" class="alert" :class="proxyProbeOK ? 'success' : 'warning'">{{ proxyProbeStatus }}</div>
                    <div class="dir-actions proxy-config-actions">
                      <button class="button primary" type="button" :disabled="proxyChecking" @click="probeHTTPProxy()">
                        {{ proxyChecking ? "检测中" : "延迟检测" }}
                      </button>
                      <button class="button warning" type="button" @click="resetConfig()">重置配置</button>
                      <button class="button" type="button" @click="closeProxyConfigModal()">取消</button>
                      <button class="button primary" type="button" :disabled="coreSaving || saving" @click="saveProxyConfigFromModal()">
                        {{ coreSaving || saving ? "保存中" : "确认" }}
                      </button>
                    </div>
                  </article>
                </div>
              </article>

	              <article class="transfer-card core-update-card">
                <div class="transfer-card-head compact">
                  <strong>系统更新</strong>
                  <button class="button secondary" type="button" @click="loadUpdateStatus()">刷新状态</button>
                </div>
                <div class="update-status-grid">
                  <div>
                    <span>当前版本</span>
                    <strong>{{ (updateStatus && updateStatus.current_version) || "--" }}</strong>
                  </div>
                  <div>
                    <span>运行环境</span>
                    <strong>{{ updateStatus && updateStatus.docker ? "Docker" : "本机" }}</strong>
                  </div>
                  <div>
                    <span>更新目录</span>
                    <small>{{ (updateStatus && updateStatus.update_dir) || "--" }}</small>
                  </div>
                </div>
                <div class="update-upload-row">
                  <label class="button secondary update-file-button">
                    选择更新包
                    <input type="file" accept=".zip,application/zip" @change="handleUpdatePackageChange" />
                  </label>
                  <button class="button primary" type="button" :disabled="updateInstalling || !updatePackageFile" @click="installUpdatePackage()">
                    {{ updateInstalling ? "安装中" : "安装更新" }}
                  </button>
                </div>
                <div v-if="updateMessage" class="alert" :class="updateMessage.indexOf('失败') >= 0 || updateMessage.indexOf('错误') >= 0 ? 'warning' : 'success'">{{ updateMessage }}</div>
                <small class="core-update-note">仅更新程序与前端文件；config、logs、media 数据目录会被保护。更新成功后需要重启容器。</small>
              </article>

              <article class="transfer-card organize-rule-card core-config-entry-card">
                <button class="core-config-button naming" type="button" @click="openNamingRulesModal()">
                  <span class="core-config-dot active"></span>
                  <span class="core-config-copy">
                    <strong>命名规则</strong>
                    <small>电影、剧集模板 / 后缀 / 词语替换</small>
                  </span>
                  <span class="core-config-emblem">规则</span>
                </button>
                <div v-if="namingRulesModal" class="modal-mask core-config-mask" @click.self="closeNamingRulesModal()">
                  <article class="dir-modal core-config-modal naming-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>命名规则</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeNamingRulesModal()">×</button>
                    </div>
                    <div class="transfer-form-grid organize-form-grid organize-form-grid-2">
                      <label class="plugin-modal-field">
                        <span>电影目录模板</span>
                        <input v-model.trim="organizeForm.movie_dir_rule" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>电影文件模板</span>
                        <input v-model.trim="organizeForm.movie_file_rule" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>剧集目录模板</span>
                        <input v-model.trim="organizeForm.tv_dir_rule" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>季目录模板</span>
                        <input v-model.trim="organizeForm.tv_season_dir_rule" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>剧集文件模板</span>
                        <input v-model.trim="organizeForm.tv_file_rule" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>自定义正则</span>
                        <input v-model.trim="organizeForm.custom_regex" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>媒体后缀</span>
                        <input v-model.trim="organizeForm.media_exts" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>附属后缀</span>
                        <input v-model.trim="organizeForm.sidecar_exts" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>最小视频大小(MB)</span>
                        <input v-model.number="organizeForm.min_video_size_mb" class="input" type="number" min="0" step="1" placeholder="0 不过滤" />
                      </label>
                    </div>
                    <label class="plugin-modal-field organize-wide-field">
                      <span>词语替换</span>
                      <textarea v-model="organizeForm.custom_words" class="input transfer-textarea organize-small-textarea" spellcheck="false"></textarea>
                    </label>
                    <div class="dir-actions">
                      <button class="button" type="button" @click="closeNamingRulesModal()">取消</button>
                      <button class="button primary" type="button" :disabled="coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save'))" @click="saveNamingRulesFromModal()">
                        {{ coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save')) ? "保存中" : "确认" }}
                      </button>
                    </div>
                  </article>
                </div>
              </article>

              <article class="transfer-card organize-ai-card core-config-entry-card">
                <button class="core-config-button tmdb" type="button" @click="openTMDBConfigModal()">
                  <span class="core-config-dot active"></span>
                  <span class="core-config-copy">
                    <strong>TMDB</strong>
                    <small>域名、语言、图片域名和 API Key</small>
                  </span>
                  <span class="core-config-emblem">TMDB</span>
                </button>
                <div v-if="tmdbConfigModal" class="modal-mask core-config-mask" @click.self="closeTMDBConfigModal()">
                  <article class="dir-modal core-config-modal tmdb-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>TMDB</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeTMDBConfigModal()">×</button>
                    </div>
                    <div class="transfer-form-grid organize-form-grid organize-form-grid-2">
                      <label class="plugin-modal-field">
                        <span>TMDB 域名</span>
                        <input v-model.trim="organizeForm.tmdb_domain" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>TMDB 语言</span>
                        <input v-model.trim="organizeForm.tmdb_language" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>图片域名</span>
                        <input v-model.trim="organizeForm.tmdb_image_domain" class="input" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>TMDB API Key</span>
                        <input v-model.trim="organizeForm.tmdb_api_key" class="input" type="password" />
                      </label>
                    </div>
                    <div class="dir-actions">
                      <button class="button" type="button" @click="closeTMDBConfigModal()">取消</button>
                      <button class="button primary" type="button" :disabled="coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save'))" @click="saveTMDBConfigFromModal()">
                        {{ coreSaving || aiSaving || saving || (isOrganizeBusy && isOrganizeBusy('save')) ? "保存中" : "确认" }}
                      </button>
                    </div>
                  </article>
                </div>
              </article>
            </div>
          </section>

          <section v-else-if="activeNav === 'strm'" class="config-panel strm-panel">
            <div class="transfer-layout">
                <article class="transfer-card strm-config-card">
                  <div class="transfer-card-head compact">
                    <div>
                      <strong>115 STRM</strong>
                      <small>全量同步、事件增量和附属文件下载</small>
                    </div>
                    <div class="segmented">
                      <button class="segment" :class="{ active: strmForm.enabled }" type="button" @click="strmForm.enabled = true">启用</button>
                      <button class="segment" :class="{ active: !strmForm.enabled }" type="button" @click="strmForm.enabled = false">禁用</button>
                    </div>
                  </div>

                  <div class="strm-config-grid">
                    <div class="strm-config-main">
                      <label class="strm-field">
                        <span>本地输出目录</span>
                        <div class="strm-field-paired">
                          <input id="strm-local-path" v-model.trim="strmForm.local_path" class="input" type="text" autocomplete="off" />
                          <button class="button soft-blue-button" type="button" @click="openLocalDirPicker()">选择目录</button>
                        </div>
                      </label>

                      <label class="strm-field">
                        <span>115网盘目录</span>
                        <div class="strm-field-paired">
                          <input id="strm-pan-path" v-model.trim="strmForm.pan_path" class="input" type="text" autocomplete="off" />
                          <button class="button soft-blue-button" type="button" @click="openCloudDirPicker()">选择目录</button>
                        </div>
                      </label>

                      <div class="strm-field strm-media-ext-field" :class="{ expanded: strmMediaExtExpanded }">
                        <button
                          class="strm-media-ext-toggle"
                          type="button"
                          :aria-expanded="strmMediaExtExpanded"
                          @click="strmMediaExtExpanded = !strmMediaExtExpanded; strmExtOpen = false"
                        >
                          <span>媒体后缀</span>
                          <small>{{ selectedMediaExts.length }}项</small>
                        </button>
                        <div class="strm-media-ext-content">
                          <div ref="strmExtBox" class="multi-select">
                            <div class="multi-select-head" @click="strmExtOpen = true">
                            <button
                              v-for="ext in selectedMediaExts"
                              :key="ext"
                              class="tag"
                              type="button"
                              @click.stop="removeMediaExt(ext)"
                            >
                              {{ ext }} <span>×</span>
                            </button>
                            <input
                              id="strm-ext-search"
                              v-model.trim="strmExtSearch"
                              class="multi-search"
                              type="text"
                              placeholder="输入后回车新增"
                              @focus="strmExtOpen = true"
                              @keydown.enter.prevent="addMediaExtFromSearch"
                            />
                          </div>
                            <div v-if="strmExtOpen" class="multi-options">
                              <button
                                v-for="ext in filteredMediaExtOptions"
                                :key="ext"
                                class="multi-option"
                                type="button"
                                @click="toggleMediaExt(ext)"
                              >
                                <span class="checkbox" :class="{ checked: isMediaExtSelected(ext) }"></span>
                                {{ ext }}
                              </button>
                            </div>
                          </div>
                        </div>
                      </div>

                      <div class="strm-field">
                        <span>内网播放地址</span>
                        <div v-if="strmForm.url_prefix" class="account-alert">内网固定：{{ strmURLExample }}</div>
                        <div v-else class="account-alert warning">未配置内网地址，请通过局域网 IP 打开并保存。</div>
                      </div>

                      <label class="strm-field">
                        <span>MoviePilot通知地址</span>
                        <input :value="strmForm.event_notify_url" class="input" type="text" readonly />
                      </label>

                      <label class="strm-field">
                        <span>事件通知密钥</span>
                        <div class="strm-field-paired">
                          <input v-model.trim="strmForm.event_notify_token" class="input" type="text" autocomplete="off" />
                          <button class="button soft-blue-button" type="button" @click="generateStrmEventNotifyToken()">生成密钥</button>
                        </div>
                        <small class="footer-note">与 MoviePilot 的 Flowpan事件通知插件保持一致。</small>
                      </label>
                    </div>

                    <div class="strm-config-side">
                      <div class="strm-field settings-control-row">
                        <span>附属文件下载</span>
                        <div class="segmented wide strm-segmented-full">
                          <button class="segment" :class="{ active: strmForm.download_subtitles }" type="button" @click="strmForm.download_subtitles = !strmForm.download_subtitles">字幕</button>
                          <button class="segment" :class="{ active: strmForm.download_metadata }" type="button" @click="strmForm.download_metadata = !strmForm.download_metadata">元数据</button>
                          <button class="segment" :class="{ active: strmForm.download_images }" type="button" @click="strmForm.download_images = !strmForm.download_images">图片</button>
                        </div>
                        <div class="footer-note">字幕、元数据、图片跟随媒体文件同步。</div>
                      </div>

                      <label class="strm-field">
                        <span>STRM请求间隔</span>
                        <div class="with-unit">
                          <input id="strm-request-interval" v-model.number="strmForm.request_interval" class="input" type="number" min="0.1" step="0.1" />
                          <span>秒</span>
                        </div>
                      </label>

                      <label class="strm-field">
                        <span>事件增量间隔</span>
                        <select id="strm-incremental-interval" v-model.number="strmForm.incremental_interval_minutes" class="select">
                          <option :value="0">关闭</option>
                          <option :value="20">20分钟</option>
                          <option :value="40">40分钟</option>
                          <option :value="60">60分钟</option>
                        </select>
                      </label>

                      <div class="strm-field settings-control-row">
                        <span>播放地址格式</span>
                        <div class="segmented wide strm-segmented-full">
                          <button class="segment" :class="{ active: strmForm.url_format === 'pickname' }" type="button" @click="strmForm.url_format = 'pickname'">/d带文件名</button>
                          <button class="segment" :class="{ active: strmForm.url_format === 'pickcode' }" type="button" @click="strmForm.url_format = 'pickcode'">/d纯直链</button>
                          <button class="segment" :class="{ active: strmForm.url_format === 'query' }" type="button" @click="strmForm.url_format = 'query'">query参数</button>
                        </div>
                      </div>

                      <div class="strm-field settings-control-row">
                        <span>目录切换清理</span>
                        <button class="setting-switch" :class="{ active: strmForm.clean_on_pan_path_change }" type="button" role="switch" :aria-checked="strmForm.clean_on_pan_path_change" aria-label="目录切换清理" @click="strmForm.clean_on_pan_path_change = !strmForm.clean_on_pan_path_change">
                          <span class="setting-switch-track" aria-hidden="true"></span>
                          <span>{{ strmForm.clean_on_pan_path_change ? '开启' : '关闭' }}</span>
                        </button>
                      </div>
                    </div>
                  </div>

                  <div v-if="strmResult" class="plugin-transfer-summary">
                    <template v-if="'events' in strmResult">
                      <span>事件 {{ strmResult.events || 0 }}</span>
                      <span>目录同步 {{ strmResult.directories || 0 }}</span>
                      <span>STRM 写入 {{ strmResult.generated || 0 }}</span>
                      <span>复用 {{ strmResult.reused || 0 }}</span>
                      <span>下载 {{ strmResult.downloaded || 0 }}</span>
                      <span>清理 {{ strmResult.removed || 0 }}</span>
                      <span>失败 {{ strmResult.failed || 0 }}</span>
                    </template>
                    <template v-else>
                      <span>共 {{ strmResult.total }}</span>
                      <span>STRM 写入 {{ strmResult.generated }}</span>
                      <span>复用 {{ strmResult.reused || 0 }}</span>
                      <span>跳过 {{ strmResult.skipped }}</span>
                      <span>失败 {{ strmResult.failed }}</span>
                      <span>清理 {{ strmResult.removed || 0 }}</span>
                    </template>
                  </div>

                  <div v-if="currentStrmProgress('115')" class="plugin-transfer-summary">
                    <span>&#23454;&#26102;&#36827;&#24230;</span>
                    <span>{{ currentStrmProgress('115').label }}</span>
                    <span>{{ currentStrmProgress('115').message }}</span>
                    <span v-if="currentStrmProgress('115').updated_at">{{ currentStrmProgress('115').updated_at }}</span>
                  </div>

                  <div class="transfer-action-bar">
                    <div class="transfer-action-primary">
                      <button class="button primary" type="button" :disabled="strmSaving" @click="saveStrmConfig()">
                        {{ strmSaving ? "保存中" : "保存配置" }}
                      </button>
                      <button class="button success" type="button" :disabled="strmSaving || strmGenerating || isStrmTaskRunning('115_generate')" @click="generateStrm()">
                        {{ strmGenerating || isStrmTaskRunning('115_generate') ? "同步中" : "同步115 STRM" }}
                      </button>
                      <button class="button success" type="button" :disabled="strmIncrementing || isStrmTaskRunning('115_incremental')" @click="runStrmIncremental()">
                        {{ strmIncrementing || isStrmTaskRunning('115_incremental') ? "同步中" : "事件增量" }}
                      </button>
                    </div>
                  </div>
                </article>
            </div>
          </section>


${transferSectionTemplate}
${filesSectionTemplate}
${audiobookSectionTemplate}
${fuseSectionTemplate}




${organizeSectionTemplate}





${embySectionTemplate}

${sub115PoolSectionTemplate}

${pluginSectionTemplate}

          <section v-else-if="activeNav === 'logs'" class="logs-frame-panel">
            <iframe class="logs-frame" src="/logs.html?v=ponytail-sse-1" title="日志"></iframe>
          </section>
        </main>
${audiobookPlayerTemplate}

        <div v-if="notice" class="toast-stack" aria-live="polite">
          <div class="toast-card" :class="noticeType">
            <span class="toast-icon" aria-hidden="true">{{ noticeType === 'success' ? '✓' : '!' }}</span>
            <span class="toast-text">{{ notice }}</span>
          </div>
        </div>

        <div v-if="apiBreakdownModal" class="modal-mask" @click.self="closeApiBreakdownModal()">
          <article class="dir-modal core-config-modal api-breakdown-modal" role="dialog" aria-modal="true" aria-labelledby="api-breakdown-title">
            <div class="dir-modal-head">
              <div>
                <strong id="api-breakdown-title">账号 API 调用明细</strong>
                <small v-if="apiCallBreakdownRows.length">
                  <span class="api-breakdown-desktop">共 {{ apiCallBreakdownRows.length }} 个端点记录 · 累计 {{ dashboardStats.api_calls.total || 0 }} 次请求</span>
                  <span class="api-breakdown-mobile">按功能汇总 · 累计 {{ dashboardStats.api_calls.total || 0 }} 次请求</span>
                </small>
                <small v-else>暂无调用记录</small>
              </div>
              <button class="modal-close" type="button" aria-label="关闭调用明细" @click="closeApiBreakdownModal()">×</button>
            </div>
            <div class="api-breakdown-modal-body">
              <div v-if="!apiCallBreakdownRows.length" class="empty-state dir-empty-state">
                暂无调用记录。
              </div>
              <template v-else>
              <div class="api-breakdown-list api-breakdown-desktop">
                <div class="api-breakdown-row" v-for="item in apiCallBreakdownRows" :key="item.key">
                  <div class="api-breakdown-detail">
                    <code class="api-breakdown-endpoint">{{ item.path }}</code>
                    <span v-if="item.account" class="api-breakdown-account" :title="item.account">{{ item.account }}</span>
                  </div>
                  <strong>{{ item.count }} 次</strong>
                </div>
              </div>
              <div class="api-breakdown-list api-breakdown-mobile">
                <div class="api-breakdown-row" v-for="item in apiCallFunctionRows" :key="item.key">
                  <div class="api-breakdown-detail">
                    <span class="api-breakdown-function">{{ item.label }}</span>
                    <span v-if="item.account" class="api-breakdown-account" :title="item.account">{{ item.account }}</span>
                  </div>
                  <strong>{{ item.count }} 次</strong>
                </div>
              </div>
              </template>
            </div>
            <div class="dir-actions api-breakdown-modal-actions">
              <button class="button primary" type="button" @click="closeApiBreakdownModal()">关闭</button>
            </div>
          </article>
        </div>

        <div v-if="restartConfirmVisible" class="modal-mask" @click.self="restartConfirmVisible = false">
          <section class="confirm-dialog">
            <div class="confirm-dialog-head">
              <strong>&#30830;&#35748;&#37325;&#21551;</strong>
              <button class="modal-close" type="button" :disabled="restartSubmitting" @click="restartConfirmVisible = false">&times;</button>
            </div>
            <p>&#37325;&#21551; Flowpan &#20250;&#35753;&#39029;&#38754;&#30701;&#26242;&#26029;&#24320;&#65292;&#26381;&#21153;&#24674;&#22797;&#21518;&#20250;&#33258;&#21160;&#21047;&#26032;&#29366;&#24577;&#12290;</p>
            <div class="confirm-dialog-actions">
              <button class="button secondary" type="button" :disabled="restartSubmitting" @click="restartConfirmVisible = false">&#21462;&#28040;</button>
              <button class="button primary" type="button" :disabled="restartSubmitting" @click="confirmRestartApplication()">
                <span v-if="restartSubmitting">&#37325;&#21551;&#20013;</span>
                <span v-else>&#30830;&#35748;&#37325;&#21551;</span>
              </button>
            </div>
          </section>
        </div>

        <div v-if="authSettingsModal" class="modal-mask" @click.self="closeAuthSettingsModal()">
          <section class="dir-modal auth-settings-modal">
            <div class="dir-modal-head">
              <div>
                <strong>登录鉴权</strong>
              </div>
              <button class="modal-close" type="button" :disabled="authSaving" @click="closeAuthSettingsModal()">×</button>
            </div>
            <div class="transfer-form-grid organize-form-grid organize-form-grid-2">
              <label class="plugin-modal-field">
                <span>账号</span>
                <input v-model.trim="authForm.newUsername" class="input" autocomplete="username" />
              </label>
              <label class="plugin-modal-field">
                <span>当前密码</span>
                <input v-model="authForm.currentPassword" class="input" type="password" autocomplete="current-password" />
              </label>
              <label class="plugin-modal-field">
                <span>新密码</span>
                <input v-model="authForm.newPassword" class="input" type="password" autocomplete="new-password" placeholder="留空则不修改密码" />
              </label>
            </div>
            <div class="dir-actions">
              <button class="button secondary" type="button" :disabled="authSaving" @click="closeAuthSettingsModal()">取消</button>
              <button class="button primary" type="button" :disabled="authSaving" @click="saveAuthSettingsFromModal()">
                {{ authSaving ? "保存中" : "保存账号密码" }}
              </button>
            </div>
          </section>
        </div>

        <div v-if="accountLoginActive" class="modal-mask" @click.self="closeAccountLogin">
          <section class="account-login-sheet" :class="{ 'account-picker-sheet': accountPickerActive, 'account-pool-empty-sheet': !accountPickerActive && accountProvider === 'sub115Pool' && !sub115PoolAccounts.length }">
            <div class="account-login-head">
              <div v-if="accountPickerActive">
                <strong>添加账号</strong>
                <small>选择账号类型</small>
              </div>
              <div v-else>
                <span v-if="accountProvider !== 'sub115Pool' || sub115PoolAccounts.length" class="account-login-status" :class="{ live: accountProviderStatusText === '已配置' }">{{ accountProviderStatusText }}</span>
                <strong>{{ accountProviderTitle }}</strong>
                <small v-if="accountProvider !== 'sub115Pool' || sub115PoolAccounts.length">{{ accountProviderSummary }}</small>
              </div>
              <div class="account-login-head-actions">
                <button v-if="!accountPickerActive" class="topbar-button" type="button" @click="backAccountPicker()">返回</button>
                <button class="modal-close" type="button" @click="closeAccountLogin">×</button>
              </div>
            </div>

            <template v-if="accountPickerActive">
              <div class="account-provider-grid">
                <button
                  class="account-provider-card"
                  :class="{ active: accountProvider === '115' }"
                  type="button"
                  @click="openAccountProvider('115')"
                >
                  <span class="account-provider-icon">115</span>
                  <span class="account-provider-tag" v-if="hasLoginInfo">已配置</span>
                  <strong>115 网盘</strong>
                  <small>扫码登录 / OpenAPI</small>
                </button>
                <button
                  class="account-provider-card"
                  :class="{ active: accountProvider === 'sub115Pool' }"
                  type="button"
                  @click="openAccountProvider('sub115Pool')"
                >
                  <span class="account-provider-icon">号池</span>
                  <span class="account-provider-tag" v-if="hasSub115PoolInfo">已配置</span>
                  <strong>115 号池</strong>
                  <small>号池小号隔离登录</small>
                </button>
              </div>
            </template>

            <template v-else-if="accountProvider === '115'">
              <div class="account-login-controls">
                <label class="provider-settings-field" for="account-device-type">
                  <span class="provider-settings-label">登录设备</span>
                  <select id="account-device-type" v-model="form.DEVICE_TYPE" class="select">
                    <option v-for="item in deviceOptions" :key="item.value" :value="item.value">
                      {{ item.label }} - {{ item.value }}
                    </option>
                  </select>
                </label>
                <label class="provider-settings-field" for="m115-app-id">
                  <span class="provider-settings-label">115开放平台AppID</span>
                  <input id="m115-app-id" v-model.number="form.M115_APP_ID" class="input" type="number" min="1" step="1" />
                </label>
                <div class="provider-settings-field">
                  <span class="provider-settings-label">OPENAPI</span>
                  <div class="segmented">
                    <button class="segment" :class="{ active: form.USE_OPEN_API }" type="button" @click="setOpenApiPreference(true)">启用</button>
                    <button class="segment" :class="{ active: !form.USE_OPEN_API }" type="button" @click="setOpenApiPreference(false)">禁用</button>
                  </div>
                </div>
              </div>

              <div class="external-api-panel">
                <div class="external-api-header">
                  <div>
                    <strong>外部 API</strong>
                    <small>给其他项目调用 115 文件能力，独立于 MP 插件密钥。</small>
                  </div>
                  <div class="segmented external-api-switch">
                    <button class="segment" :class="{ active: form.EXTERNAL_API_ENABLED }" type="button" @click="form.EXTERNAL_API_ENABLED = true">启用</button>
                    <button class="segment" :class="{ active: !form.EXTERNAL_API_ENABLED }" type="button" @click="form.EXTERNAL_API_ENABLED = false">禁用</button>
                  </div>
                </div>
                <label class="provider-settings-field external-api-token" for="external-api-token">
                  <span class="provider-settings-label">Token</span>
                  <div class="provider-settings-paired external-api-token-row">
                    <input id="external-api-token" v-model.trim="form.EXTERNAL_API_TOKEN" class="input" type="text" placeholder="建议生成随机 Token" autocomplete="off" />
                    <button class="button soft-blue-button" type="button" @click="generateExternalAPIToken()">生成</button>
                  </div>
                </label>
                <div class="provider-settings-field">
                  <span class="provider-settings-label">权限</span>
                  <div class="external-api-scopes">
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('read') }" type="button" @click="toggleExternalAPIScope('read')">读取</button>
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('write') }" type="button" @click="toggleExternalAPIScope('write')">写入</button>
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('upload') }" type="button" @click="toggleExternalAPIScope('upload')">上传</button>
                    <button class="external-api-scope danger" :class="{ active: isExternalAPIScopeSelected('delete') }" type="button" @click="toggleExternalAPIScope('delete')">删除</button>
                  </div>
                </div>
              </div>

              <div class="account-login-main">
                <div class="qr-box account-login-frame">
                  <div v-if="!qrToken && qrStatus === '等待生成二维码'" class="empty-state">等待生成二维码。</div>
                  <img v-else-if="qrImage" :src="qrImage" alt="115 扫码登录二维码" />
                  <div v-else-if="qrContent" ref="qrMount" class="qr-render"></div>
                  <div v-else class="empty-state">未返回二维码内容。</div>
                </div>
                <div class="account-login-live">
                  <div class="account-login-live-title">{{ qrStatus }}</div>
                  <div class="account-login-live-hint">手机 App 确认后自动写入。</div>
                  <div class="button-row account-login-actions">
                    <button class="button primary" type="button" :disabled="qrLoading || qrBinding" @click="startQRCodeLogin()">
                      {{ qrLoading ? "生成中" : (qrToken ? "重新生成" : "生成二维码") }}
                    </button>
                    <button class="button success" type="button" :disabled="checking" @click="checkAvailability(true)">
                      {{ checking ? "检测中" : "检测可用性" }}
                    </button>
                    <button class="button primary" type="button" :disabled="saving" @click="saveConfig()">
                      {{ saving ? "保存中" : "保存配置" }}
                    </button>
                    <button class="button warning" type="button" @click="resetConfig()">重置配置</button>
                  </div>
                </div>
              </div>
            </template>

            <template v-else-if="accountProvider === 'sub115Pool'">
              <div v-if="sub115PoolAccounts.length" class="account-login-controls">
                <label class="provider-settings-field" for="sub115-pool-account">
                  <span class="provider-settings-label">号池小号</span>
                  <select id="sub115-pool-account" v-model="sub115PoolLoginAccountId" class="select">
                    <option v-for="account in sub115PoolAccounts" :key="account.id" :value="account.id">
                      {{ account.name }}{{ account.cookie_configured ? "（已登录）" : "（未登录）" }}
                    </option>
                  </select>
                </label>
                <label v-if="sub115PoolSelectedAccount" class="provider-settings-field" for="sub115-pool-device">
                  <span class="provider-settings-label">登录设备</span>
                  <select id="sub115-pool-device" v-model="sub115PoolSelectedAccount.device" class="select">
                    <option v-for="item in deviceOptions" :key="item.value" :value="item.value">
                      {{ item.label }} - {{ item.value }}
                    </option>
                  </select>
                </label>
                <label v-if="sub115PoolSelectedAccount" class="provider-settings-field" for="sub115-pool-receive">
                  <span class="provider-settings-label">接收目录</span>
                  <input id="sub115-pool-receive" v-model.trim="sub115PoolSelectedAccount.receive_path" class="input" type="text" autocomplete="off" />
                </label>
              </div>

              <div v-if="!sub115PoolAccounts.length" class="sub115-pool-empty" role="status">
                <p>还没有号池小号，请先添加。</p>
                <button class="button primary" type="button" @click="addSub115PoolAccount()">+ 小号</button>
              </div>
              <div v-else class="account-login-main">
                <div class="qr-box account-login-frame">
                  <div v-if="!sub115PoolQrToken && sub115PoolQrStatus === '等待生成二维码'" class="empty-state">等待生成二维码。</div>
                  <img v-else-if="sub115PoolQrImage" :src="sub115PoolQrImage" alt="115 号池扫码登录二维码" />
                  <div v-else-if="sub115PoolQrContent" ref="sub115PoolQrMount" class="qr-render"></div>
                  <div v-else class="empty-state">未返回二维码内容。</div>
                </div>
                <div class="account-login-live">
                  <div class="account-login-live-title">{{ sub115PoolQrStatus }}</div>
                  <div class="account-login-live-hint">{{ sub115PoolSummary }}</div>
                  <div class="button-row account-login-actions">
                    <button class="button" type="button" @click="addSub115PoolAccount()">+ 小号</button>
                    <button class="button primary" type="button" :disabled="sub115PoolQrLoading || sub115PoolQrBinding || !sub115PoolSelectedAccount" @click="startSub115PoolQRCodeLogin(sub115PoolSelectedAccount)">
                      {{ sub115PoolQrLoading ? "生成中" : (sub115PoolQrToken ? "重新生成" : "生成二维码") }}
                    </button>
                    <button class="button success" type="button" :disabled="sub115PoolChecking === (sub115PoolSelectedAccount && sub115PoolSelectedAccount.id) || !sub115PoolSelectedAccount" @click="checkSub115PoolAccount(sub115PoolSelectedAccount)">
                      {{ sub115PoolChecking === (sub115PoolSelectedAccount && sub115PoolSelectedAccount.id) ? "检测中" : "检测可用性" }}
                    </button>
                    <button class="button danger" type="button" :disabled="sub115PoolSaving || sub115PoolDeleting || sub115PoolQrLoading || sub115PoolQrBinding || sub115PoolQrPolling || !!sub115PoolChecking || !sub115PoolSelectedAccount" @click="requestDeleteSub115PoolAccount(sub115PoolSelectedAccount)">删除小号</button>
                    <button class="button primary" type="button" :disabled="sub115PoolSaving" @click="saveSub115PoolConfig()">
                      {{ sub115PoolSaving ? "保存中" : "保存号池" }}
                    </button>
                  </div>
                </div>
              </div>
            </template>
          </section>
        </div>

        <plugin-window v-if="sub115PoolDeleteTarget" title="删除小号" compact @close="cancelDeleteSub115PoolAccount()">
          <p>确认删除 {{ sub115PoolDeleteTarget.name }}？</p>
          <p class="ph-hint">移除该小号的本地登录配置和关联绑定。</p>
          <p v-if="sub115PoolDeleteError" class="ph-error" role="alert">{{ sub115PoolDeleteError }}</p>
          <template #footer>
            <span></span>
            <div class="px-actions">
              <button class="ph-button" type="button" :disabled="sub115PoolDeleting" @click="cancelDeleteSub115PoolAccount()">取消</button>
              <button class="ph-button ph-danger-text" type="button" :disabled="sub115PoolDeleting" @click="deleteSub115PoolAccount()">{{ sub115PoolDeleting ? "删除中" : "确认删除" }}</button>
            </div>
          </template>
        </plugin-window>

        <div v-if="dirPicker.visible" class="modal-mask" :class="{ 'files-target-mask': dirPicker.scope === 'files', 'files-local-picker-mask': dirPicker.scope === 'filesLocal' }" @click.self="closeDirPicker">
          <section class="dir-modal" :class="{ 'files-target-picker': dirPicker.scope === 'files' }" role="dialog" aria-modal="true" aria-labelledby="dir-picker-title" @keydown="dirPicker.scope === 'files' && filesPickerKey($event)" @keydown.esc.stop.prevent="dirPickerNameDialog.visible ? cancelDirPickerNameDialog() : closeDirPicker()">
            <header class="dir-modal-head">
              <strong id="dir-picker-title">{{ dirPicker.title }}</strong>
            <label v-if="dirPicker.scope === 'files' && (dirPicker.filesLocalTarget || dirPicker.filesTargetAccounts)" class="files-target-account"><select class="select" aria-label="目标位置" :value="dirPicker.filesAccount" :disabled="dirPicker.actionLoading" @change="filesChangeLocalTargetAccount($event.target.value)"><option value="local">本机目录</option><option v-for="account in filesAccounts" :key="account.id" :value="account.id">{{ account.name }}</option></select></label>
              <button class="modal-close" type="button" aria-label="关闭" :disabled="dirPicker.actionLoading" @click="closeDirPicker">×</button>
            </header>
            <div v-if="dirPicker.scope === 'files'" class="files-target-navigation">
              <nav class="files-target-crumbs" aria-label="目标目录路径"><template v-for="(crumb, index) in filesPickerCrumbs" :key="crumb.id"><span v-if="index" class="files-target-separator" aria-hidden="true">/</span><button type="button" :title="crumb.path || '根目录'" :aria-label="index === 0 ? '根目录' : crumb.name" :aria-current="index === filesPickerCrumbs.length - 1 ? 'page' : null" :disabled="dirPicker.loading || dirPicker.actionLoading || index === filesPickerCrumbs.length - 1" @click="filesOpenPickerCrumb(crumb)"><span v-if="index === 0" aria-hidden="true">⌂</span><template v-else>{{ crumb.name }}</template></button></template></nav>
              <button class="button" type="button" title="刷新" aria-label="刷新" :disabled="dirPicker.loading || dirPicker.actionLoading" @click="refreshDirPicker()"><span class="dir-action-symbol plugin-action-icon refresh" aria-hidden="true"></span><span class="dir-action-label">刷新</span></button>
            </div>
            <div v-if="dirPicker.scope !== 'files'" class="dir-current">{{ dirPicker.current || "根目录" }}</div>
            <div v-if="dirPicker.scope === 'files' && !dirPicker.filesLocalTarget && filesRecent.length" class="files-target-recent"><span>最近使用</span><button v-for="recent in filesRecent" :key="recent.id_text" class="button ghost" :disabled="filesTargetBlocked(recent)" @click="filesOpenRecent(recent)">{{ recent.name }}</button></div>
            <div v-if="dirPicker.error" class="alert warning">{{ dirPicker.error }}</div>
            <div v-if="dirPicker.scope !== 'files'" class="dir-actions dir-picker-actions">
              <button class="button primary" type="button" title="上级目录" aria-label="上级目录" :disabled="!dirPicker.parent || dirPicker.loading || dirPicker.actionLoading" @click="loadDirPicker(dirPicker.parent, { cid: dirPicker.parentId })"><span class="dir-action-symbol" aria-hidden="true">↑</span><span class="dir-action-label">上级目录</span></button>
              <button class="button" type="button" title="根目录" aria-label="根目录" :disabled="dirPicker.loading" @click="loadDirPickerRoot()"><span class="dir-action-symbol" aria-hidden="true">⌂</span><span class="dir-action-label">根目录</span></button>
              <button class="button" type="button" title="刷新" aria-label="刷新" :disabled="dirPicker.loading" @click="refreshDirPicker()"><span class="dir-action-symbol plugin-action-icon refresh" aria-hidden="true"></span><span class="dir-action-label">刷新</span></button>
              <button v-if="dirPicker.scope !== 'files'" class="button" type="button" title="新建文件夹" aria-label="新建文件夹" :disabled="!dirPickerCanCreateFolder()" @click="createDirPickerFolder()"><span class="dir-action-symbol" aria-hidden="true">+</span><span class="dir-action-label">新建文件夹</span></button>
              <button v-if="dirPicker.scope !== 'files'" class="button success" type="button" :disabled="!dirPicker.current || dirPicker.loading" @click="useDirPickerCurrent()">使用当前目录</button>
            </div>
            <div class="dir-list">
              <div
                v-for="item in dirPicker.items"
                :key="(item.id_text || item.id || item.path) + ':' + item.name"
                class="dir-item"
                :class="{ 'dir-file-item': item.is_dir === false }"
              >
                <button class="dir-enter" type="button" :disabled="item.is_dir === false || (dirPicker.scope === 'files' && (dirPicker.actionLoading || (!dirPicker.filesLocalTarget && filesClipboard?.items.some(x => x.type === 'dir' && x.file_id_text === item.id_text))))" @click="item.is_dir !== false && loadDirPicker(item.path, { cid: item.id_text || item.id, parentCid: item.parent_id_text || item.parent_id })">
                  <span class="dir-kind">{{ dirPickerItemKind(item) }}</span>
                  <span class="dir-name">{{ item.name }}</span>
                  <small class="dir-meta">
                    <template v-for="part in dirPickerItemMeta(item)" :key="part"><span>{{ part }}</span></template>
                  </small>
                </button>
                <div class="dir-item-actions">
                  <button v-if="dirPicker.scope !== 'files'" class="dir-rename" type="button" :disabled="!dirPickerCanRenameItem(item)" @click="renameDirPickerItem(item)">改名</button>
                  <button v-if="item.is_dir !== false && dirPicker.scope !== 'files'" class="dir-pick" type="button" @click="useDirPickerPath(item.path, item)">选择</button>
                </div>
              </div>
              <div v-if="!dirPicker.loading && !dirPicker.items.length" class="empty-state dir-empty-state">当前目录为空。</div>
              <div v-if="dirPicker.loading" class="empty-state dir-empty-state">读取中...</div>
              <button v-if="dirPicker.scope === 'files' && dirPicker.filesOffset < dirPicker.filesTotal" class="button ghost files-target-more" :disabled="dirPicker.loading || dirPicker.actionLoading" @click="filesLoadPicker(dirPicker.current, {cid: dirPicker.currentId, append: true})">加载更多</button>
            </div>
            <footer v-if="dirPicker.scope === 'files'" class="files-target-footer"><span>已选 {{ dirPicker.filesOrigin === 'local' ? dirPicker.filesLocalPaths.length : (filesClipboard?.items.length || 0) }} 项</span><button class="button ghost" :disabled="dirPicker.actionLoading" @click="closeDirPicker">取消</button><button class="button primary" :disabled="filesTargetBlocked()" @click="useDirPickerCurrent()">{{ dirPicker.actionLoading ? '处理中' : (dirPicker.filesLocalTarget ? (dirPicker.filesLocalAction === 'move' ? '移动到这里' : '复制到这里') : (filesClipboard?.action === 'copy' ? '复制到这里' : '移动到这里')) }}</button></footer>
            <div v-if="dirPickerNameDialog.visible" class="dir-name-dialog-backdrop" @click.self="cancelDirPickerNameDialog">
              <form novalidate class="dir-name-dialog" role="dialog" aria-modal="true" aria-labelledby="dir-picker-name-title" @submit.prevent="submitDirPickerNameDialog">
                <header class="dir-name-dialog-head">
                  <strong id="dir-picker-name-title">{{ dirPickerNameDialog.title }}</strong>
                  <button class="modal-close" type="button" aria-label="关闭" :disabled="dirPicker.actionLoading" @click="cancelDirPickerNameDialog">×</button>
                </header>
                <label class="plugin-modal-field">
                  <span>名称</span>
                  <input
                    v-model.trim="dirPickerNameDialog.name"
                    class="input"
                    type="text"
                    autocomplete="off"
                    data-dir-picker-name-input
                    placeholder="请输入名称"
                  />
                </label>
                <div v-if="dirPickerNameDialog.error" class="alert warning dir-name-dialog-error">{{ dirPickerNameDialog.error }}</div>
                <div class="dir-name-dialog-actions">
                  <button class="button transfer-secondary-button" type="button" :disabled="dirPicker.actionLoading" @click="cancelDirPickerNameDialog">取消</button>
                  <button class="button primary" type="submit" :disabled="dirPicker.actionLoading">{{ dirPicker.actionLoading ? "处理中" : "确认" }}</button>
                </div>
              </form>
            </div>
          </section>
        </div>
        </div>
      </div>
    `,
  });

  if (window.FlowpanPluginFramework && window.FlowpanPluginFramework.Icon && typeof flowpanApp.component === "function") {
    flowpanApp.component("plugin-icon", window.FlowpanPluginFramework.Icon);
    flowpanApp.component("plugin-workspace", window.FlowpanPluginFramework.Workspace);
    flowpanApp.component("plugin-result", window.FlowpanPluginFramework.ResultView);
    flowpanApp.component("plugin-jobs", window.FlowpanPluginExtensions.Jobs);
    flowpanApp.component("plugin-logs", window.FlowpanPluginExtensions.Logs);
  }

  flowpanApp.config.errorHandler = (error, instance) => {
    const name = inferModuleName(instance);
    if (rootVm && typeof rootVm.captureModuleError === "function") {
      rootVm.captureModuleError(name, error, { quiet: true });
      return;
    }
    reportModuleError(name, error);
  };

  window.addEventListener("error", (event) => {
    if (rootVm && typeof rootVm.captureModuleError === "function") {
      rootVm.captureModuleError("app", event.error || event.message, { quiet: true });
    }
  });

  window.addEventListener("unhandledrejection", (event) => {
    if (rootVm && typeof rootVm.captureModuleError === "function") {
      rootVm.captureModuleError("app", event.reason || "未处理的异步异常", { quiet: true });
    }
  });

  try {
    rootVm = flowpanApp.mount("#app");
  } catch (error) {
    reportModuleError("app", error);
    renderFatalError(error);
  }
})();
