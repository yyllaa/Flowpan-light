(function () {
  const { readLocalState, writeLocalState, readPluginCardEnabled, writePluginCardEnabled } = window.FlowpanPanelUtils;

  function normalizeDays(value) {
    const number = Number(value);
    if (!Number.isFinite(number) || number < 0) {
      return 0;
    }
    return Math.floor(number);
  }

  function savedRecycleEnabled() {
    return readPluginCardEnabled("115recycle", false);
  }

  function savedRecycleDays() {
    return normalizeDays(readLocalState("flowpan.plugin.115recycle.days", "0"));
  }

  function normalizeRecycleAccounts(value) {
    const raw = Array.isArray(value) ? value : String(value || "main").split(",");
    const accounts = [];
    raw.forEach((item) => {
      const text = String(item || "").trim();
      const account = text === "sub115" ? "sub115" : (text.indexOf("pool:") === 0 && text.length > 5 ? text : "main");
      if (!accounts.includes(account)) {
        accounts.push(account);
      }
    });
    return accounts.length ? accounts : ["main"];
  }

  function savedRecycleAccounts() {
    try {
      return normalizeRecycleAccounts(
        readLocalState("flowpan.plugin.115recycle.accounts", "") ||
          readLocalState("flowpan.plugin.115recycle.account", "")
      );
    } catch (error) {
      return ["main"];
    }
  }

  function normalizeScheduleCron(value, fallback) {
    const text = String(value || "").trim();
    return /^\S+\s+\S+\s+\S+\s+\S+\s+\S+\s+\S+$/.test(text) ? text : fallback;
  }

  function scheduleCronInput(value, fallback) {
    const text = String(value || "").trim();
    return text || fallback;
  }

  function normalizeWallpaperSource(value) {
    const source = String(value || "").trim().toLowerCase();
    return source === "tmdb" || source === "bing" ? source : "rotate";
  }

  function normalizeWallpaperInterval(value) {
    const seconds = Number(value);
    if (!Number.isFinite(seconds) || seconds <= 0) {
      return 60;
    }
    return Math.max(30, Math.min(3600, Math.floor(seconds)));
  }

  const pluginToolCards = `
              <article role="button" tabindex="0" @click="openPluginPage('115-folder-clean')" @keydown.enter.prevent="openPluginPage('115-folder-clean')" @keydown.space.prevent="openPluginPage('115-folder-clean')" class="plugin-card" data-plugin-id="115-folder-clean">
                <div class="plugin-card-banner">
                <span class="plugin-live-dot"></span>
                <div class="plugin-card-titlebar">
                  <strong><span></span>115文件夹清理</strong>
                  <div class="plugin-card-state">
                    <em>{{ plugin115FolderCleanEnabled ? "已启用" : "已停用" }}</em>
                    
                  </div>
                </div>
                <div class="plugin-card-overview"><p class="plugin-card-desc">只清理配置目录里的文件，保留目录本身，支持多个目录。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="folder"></plugin-icon></span></div>
                </div>
                <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
              </article>




              <article role="button" tabindex="0" @click="openPluginPage('local-orphan')" @keydown.enter.prevent="openPluginPage('local-orphan')" @keydown.space.prevent="openPluginPage('local-orphan')" class="plugin-card plugin-orphan-card" data-plugin-id="local-orphan">
                <div class="plugin-card-banner">
                <span class="plugin-live-dot"></span>
                <div class="plugin-card-titlebar">
                  <strong><span></span>本地孤儿检测</strong>
                  <div class="plugin-card-state">
                    <em>{{ !pluginOrphanResult ? "待检测" : "已检测" }}</em>
                  </div>
                </div>
                <div class="plugin-card-overview"><p class="plugin-card-desc">基于最近一次 STRM 同步索引，对比本地文件，不访问 115。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="scan"></plugin-icon></span></div>
                </div>
                <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
              </article>
`;

  const pluginToolModals = `<div v-if="pluginOrphanDeleteConfirmOpen" class="modal-mask plugin-orphan-confirm-mask" @click.self="closePluginOrphanDeleteConfirm()">
              <section class="confirm-dialog plugin-orphan-confirm-dialog">
                <div class="confirm-dialog-head">
                  <strong>确认删除孤儿媒体</strong>
                  <button class="modal-close" type="button" @click="closePluginOrphanDeleteConfirm()">×</button>
                </div>
                <p>确定删除已选择的 {{ pluginOrphanDeleteConfirmKeys.length }} 项本地孤儿媒体及其元数据吗？</p>
                <p class="plugin-orphan-confirm-warning">此操作不可撤销，只处理本地文件和对应元数据，不会删除 115 网盘内容。</p>
                <div class="confirm-dialog-actions">
                  <button class="button secondary" type="button" @click="closePluginOrphanDeleteConfirm()">取消</button>
                  <button class="button danger" type="button" @click="confirmDeletePluginOrphans()">确认删除</button>
                </div>
              </section>
            </div>`;


  window.FlowpanPluginPanel = {
    data() {
      const recycleDays = savedRecycleDays();
      const recycleAccounts = savedRecycleAccounts();
      return {
        pluginPageID: "",
        pluginWorkspaceTab: "config",
        pluginWorkspaceSaving: false,
        pluginWorkspaceSnapshot: null,
        pluginWorkspaceError: "",
        pluginWindowTitle: "",
        pluginPageInitialized: false,
        pluginLegacyPageIDs: ["re0", "115-recycle", "sub115-pool-rules", "login-wallpaper", "115-folder-clean", "local-orphan"],
        plugin115RecycleEnabled: savedRecycleEnabled(),
        plugin115RecycleConfigOpen: false,
        plugin115RecycleDays: recycleDays,
        plugin115RecycleDraftDays: recycleDays,
        plugin115RecycleAccounts: recycleAccounts,
        plugin115RecycleDraftAccounts: recycleAccounts.slice(),
        plugin115RecycleMainPassword: "",
        plugin115RecycleSubPassword: "",
        plugin115RecycleDraftMainPassword: "",
        plugin115RecycleDraftSubPassword: "",
        plugin115RecycleScheduleEnabled: false,
        plugin115RecycleScheduleCron: "0 30 3 * * *",
        plugin115RecycleDraftScheduleEnabled: false,
        plugin115RecycleDraftScheduleCron: "0 30 3 * * *",
        plugin115RecycleCleaning: false,
        plugin115RecycleResult: null,
        plugin115SignConfigOpen: false,
        plugin115SignEnabled: readPluginCardEnabled("115sign", false),
        plugin115SignScheduleEnabled: false,
        plugin115SignScheduleCron: "0 0 8 * * *",
        plugin115SignAccounts: ["main"],
        plugin115SignDraftScheduleEnabled: false,
        plugin115SignDraftScheduleCron: "0 0 8 * * *",
        plugin115SignDraftAccounts: ["main"],
        plugin115Signing: {},
        pluginSub115PoolRulesOpen: false,
        plugin115FolderCleanEnabled: readPluginCardEnabled("115folderclean", false),
        pluginWallpaperEnabled: readPluginCardEnabled("wallpaper", false),
        pluginWallpaperSource: "rotate",
        pluginWallpaperIntervalSeconds: 60,
        pluginWallpaperConfigOpen: false,
        pluginWallpaperDraftEnabled: readPluginCardEnabled("wallpaper", false),
        pluginWallpaperDraftSource: "rotate",
        pluginWallpaperDraftIntervalSeconds: 60,
      };
    },
    computed: {
      pluginWorkspaceInfo() {
        const description = {"115-folder-clean": "只清理配置目录里的文件，保留目录本身，支持多个目录。", "local-orphan": "基于最近一次 STRM 同步索引，对比本地文件，不访问 115。", "115-recycle": "清理 115 回收站，支持大号/小号勾选和定时执行。", "sub115-pool-rules": "配置 Emby 用户与 115 小号池的绑定规则；小号登录仍在账号页维护。", "login-wallpaper": "轮换 TMDB 与 Bing 登录壁纸；TMDB/Bing 请求统一走核心 HTTP 代理。"};
        const status = {"115-folder-clean":this.plugin115FolderCleanEnabled?"已启用":"已停用","115-recycle":this.plugin115RecycleEnabled?"已启用":"已停用","login-wallpaper":this.pluginWallpaperEnabled?"已启用":"已停用","sub115-pool-rules":this.sub115PoolRules.length?this.sub115PoolRules.length+" 个绑定":"未配置","local-orphan":this.pluginOrphanResult?"已检测":"待检测"};
        return {description:description[this.pluginPageID],status:status[this.pluginPageID]};
      },
      pluginWorkspaceTabs() { return [...(this.pluginPageID==='local-orphan'?[]:[{id:"config",label:"配置"}]),{id:"details",label:"详情"},{id:"records",label:"运行记录"}]; },
      pluginWorkspaceResult() {
        if(this.pluginPageID==='115-recycle' && this.plugin115RecycleResult) return this.plugin115RecycleResult;
        const r=this.plugin115FolderCleanResult;
        if(this.pluginPageID==='115-folder-clean' && r) return {message:'上次结果：删除 '+(r.deleted||0)+' 项，跳过 '+(r.skipped||0)+' 个目录，失败 '+(r.failed||0)+' 个目录',failed:!!r.failed,items:(r.items||[]).map(item=>({label:this.folderCleanAccountName(item.account)+' · '+item.path,message:[item.deleted?'已清理 '+(item.deleted_count||0)+' 项':item.skipped?'已跳过':'失败',item.error].filter(Boolean).join('\n'),failed:!!item.error}))};
        if(this.pluginPageID==='local-orphan' && this.pluginOrphanResult) { const result=this.pluginOrphanResult; return {message:'扫描结果：'+this.pluginOrphanTotalCount+' 项 · '+this.pluginOrphanFormatSize(result.orphan_size),items:[{label:'同步时间',message:result.synced_at||'未知'},{label:'可清理元数据',message:(result.metadata_files||0)+' 个 · '+this.pluginOrphanFormatSize(result.metadata_size)}]}; }
        return this.pluginWorkspaceSnapshot?.result || null;
      },
    },
    methods: {
      async loadPluginWorkspaceSnapshot() {
        const id=this.pluginPageID;
        try { const p=await this.requestJSON('/api/plugins/v1/'+encodeURIComponent(id)); if(id!==this.pluginPageID)return; if(p.code!==200)throw Error(p.msg); this.pluginWorkspaceSnapshot=p.data; } catch(e) { if(id===this.pluginPageID)this.pluginWorkspaceError=e.message; }
      },
      async setPluginWorkspaceTab(tab) { this.pluginWorkspaceTab=tab; if(tab==='details')await this.loadPluginWorkspaceSnapshot(); },
      async savePluginWorkspace() {
        if(this.pluginWorkspaceSaving)return;
        const method={'115-recycle':'save115RecycleConfig','115-folder-clean':'save115FolderCleanConfig','login-wallpaper':'saveWallpaperConfig','sub115-pool-rules':'saveSub115PoolRulesPlugin'}[this.pluginPageID];
        if(!method)return;this.pluginWorkspaceSaving=true;
        try { await this[method](); } finally {this.pluginWorkspaceSaving=false;}
      },

      async openPluginPage(value) {
        const id = typeof value === "string" ? value : (value && value.id) || "";
        this.pluginPageID = id;
        this.pluginWorkspaceTab = id === "local-orphan" ? "details" : "config";
        this.pluginWorkspaceSnapshot = null; this.pluginWorkspaceError = "";
        this.pluginWindowTitle = (value && value.name) || ({ re0: "RE0", "115-recycle": "115回收站清理", "sub115-pool-rules": "115小号池规则", "login-wallpaper": "登录壁纸", "115-folder-clean": "115文件夹清理", "local-orphan": "本地孤儿检测" })[id] || "插件";
        this.pluginPageInitialized = false;
        await this.initializePluginPage();
        if (this.pluginLegacyPageIDs.includes(id) && id !== "re0") await this.loadPluginWorkspaceSnapshot();
      },
      async initializePluginPage() {
        this.pluginPageInitialized = true;
        const open = { "115-recycle": "open115RecycleConfig", "sub115-pool-rules": "openSub115PoolRulesPlugin", "login-wallpaper": "openWallpaperConfig", "115-folder-clean": "open115FolderCleanConfig" }[this.pluginPageID];
        if (open && this[open]) await this[open]();
      },
      backPluginList() {
        this.plugin115RecycleConfigOpen = false; this.plugin115FolderCleanConfigOpen = false;
        this.pluginSub115PoolRulesOpen = false; this.pluginWallpaperConfigOpen = false;
        this.pluginOrphanPreviewOpen = false; this.pluginOrphanDeleteConfirmOpen = false;
        this.pluginOrphanDeleteConfirmKeys = [];
        if (this.$refs.pluginCatalog) void this.$refs.pluginCatalog.load();
        if (this.pluginPageID === "re0" && this.$refs.pluginRE0Catalog) void this.$refs.pluginRE0Catalog.refresh().catch(() => {});
        return this.openPluginPage("");
      },
      async loadPluginScheduleConfig() {
        const payload = await this.requestJSON("/api/plugins/115/schedule");
        if (payload.code !== 200 || !payload.data) {
          throw new Error(payload.msg || "读取插件定时配置失败");
        }
        this.applyPluginScheduleConfig(payload.data);
      },
      applyPluginScheduleConfig(data) {
        const recycle = data.recycle || {};
        const sign = data.sign || {};
        const cards = data.cards || {};
        this.plugin115RecycleScheduleEnabled = !!recycle.enabled;
        this.plugin115RecycleScheduleCron = normalizeScheduleCron(recycle.cron, "0 30 3 * * *");
        this.plugin115RecycleDays = normalizeDays(recycle.days);
        this.plugin115RecycleAccounts = normalizeRecycleAccounts(recycle.accounts);
        this.plugin115RecycleMainPassword = String(recycle.main_password || "");
        this.plugin115RecycleSubPassword = String(recycle.sub_password || "");
        this.plugin115SignScheduleEnabled = !!sign.enabled;
        this.plugin115SignScheduleCron = normalizeScheduleCron(sign.cron, "0 0 8 * * *");
        this.plugin115SignAccounts = normalizeRecycleAccounts(sign.accounts);
        if (data.cards) {
          this.plugin115RecycleEnabled = !!cards.recycle;
          this.plugin115SignEnabled = !!cards.sign;
          this.plugin115FolderCleanEnabled = !!cards.folder_clean;
          if (Object.prototype.hasOwnProperty.call(cards, "wallpaper")) {
            this.pluginWallpaperEnabled = !!cards.wallpaper;
          }
          writePluginCardEnabled("115recycle", this.plugin115RecycleEnabled);
          writePluginCardEnabled("115sign", this.plugin115SignEnabled);
          writePluginCardEnabled("115folderclean", this.plugin115FolderCleanEnabled);
          writePluginCardEnabled("wallpaper", this.pluginWallpaperEnabled);
        }
        if (data.wallpaper) {
          const wallpaper = data.wallpaper || {};
          this.pluginWallpaperEnabled = !!wallpaper.enabled;
          this.pluginWallpaperSource = normalizeWallpaperSource(wallpaper.source);
          this.pluginWallpaperIntervalSeconds = normalizeWallpaperInterval(wallpaper.interval_seconds);
          writePluginCardEnabled("wallpaper", this.pluginWallpaperEnabled);
          if (this.restartAuthWallpaperRotation) {
            this.restartAuthWallpaperRotation();
          }
        }
        if (Array.isArray(data.folder_clean)) {
          this.plugin115FolderCleanItems = this.clone115FolderCleanItems
            ? this.clone115FolderCleanItems(data.folder_clean)
            : data.folder_clean;
          if (typeof window.FlowpanPluginSaveFolderCleanItems === "function") {
            window.FlowpanPluginSaveFolderCleanItems(this.plugin115FolderCleanItems);
          }
        }
      },
      async savePluginScheduleConfig() {
        const payload = await this.requestJSON("/api/plugins/115/schedule", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            recycle: {
              enabled: this.plugin115RecycleScheduleEnabled,
              cron: this.plugin115RecycleScheduleCron,
              days: this.plugin115RecycleDays,
              accounts: this.plugin115RecycleAccounts,
              main_password: this.plugin115RecycleMainPassword,
              sub_password: this.plugin115RecycleSubPassword,
            },
            sign: {
              enabled: this.plugin115SignScheduleEnabled,
              cron: this.plugin115SignScheduleCron,
              accounts: this.plugin115SignAccounts,
            },
            cards: {
              recycle: !!this.plugin115RecycleEnabled,
              sign: !!this.plugin115SignEnabled,
              folder_clean: !!this.plugin115FolderCleanEnabled,
              wallpaper: !!this.pluginWallpaperEnabled,
            },
            wallpaper: {
              enabled: !!this.pluginWallpaperEnabled,
              source: normalizeWallpaperSource(this.pluginWallpaperSource),
              interval_seconds: normalizeWallpaperInterval(this.pluginWallpaperIntervalSeconds),
            },
            folder_clean: this.plugin115FolderCleanItems || [],
          }),
          timeoutMs: 15000,
        });
        if (payload.code !== 200 || !payload.data) {
          throw new Error(payload.msg || "保存插件定时配置失败");
        }
        this.applyPluginScheduleConfig(payload.data);
      },
      togglePluginCardEnabled(prop, key) {
        this[prop] = !this[prop];
        writePluginCardEnabled(key, this[prop]);
        if (this.savePluginScheduleConfig) {
          return this.savePluginScheduleConfig().catch((error) => {
            this.showNotice(error.message || "保存插件配置失败", "warning");
          });
        }
        return Promise.resolve();
      },
      toggle115RecycleEnabled() {
        return this.togglePluginCardEnabled("plugin115RecycleEnabled", "115recycle");
      },
      toggle115SignEnabled() {
        return this.togglePluginCardEnabled("plugin115SignEnabled", "115sign");
      },
      openWallpaperConfig() {
        this.pluginWallpaperDraftEnabled = !!this.pluginWallpaperEnabled;
        this.pluginWallpaperDraftSource = normalizeWallpaperSource(this.pluginWallpaperSource);
        this.pluginWallpaperDraftIntervalSeconds = normalizeWallpaperInterval(this.pluginWallpaperIntervalSeconds);
        this.pluginWallpaperConfigOpen = true;
      },
      closeWallpaperConfig() {
        this.pluginWallpaperConfigOpen = false;
        if (this.pluginPageID === "login-wallpaper") this.backPluginList();
      },
      async saveWallpaperConfig() {
        this.pluginWallpaperEnabled = !!this.pluginWallpaperDraftEnabled;
        this.pluginWallpaperSource = normalizeWallpaperSource(this.pluginWallpaperDraftSource);
        this.pluginWallpaperIntervalSeconds = normalizeWallpaperInterval(this.pluginWallpaperDraftIntervalSeconds);
        writePluginCardEnabled("wallpaper", this.pluginWallpaperEnabled);
        try {
          await this.savePluginScheduleConfig();
          this.pluginWallpaperConfigOpen = this.pluginPageID === "login-wallpaper";
          this.refreshAuthBackground();
          if (this.restartAuthWallpaperRotation) {
            this.restartAuthWallpaperRotation();
          }
          this.showNotice("壁纸插件配置已保存。", "success");
        } catch (error) {
          this.showNotice(error.message || "保存壁纸插件配置失败", "warning");
        }
      },
      open115RecycleConfig() {
        this.plugin115RecycleDraftDays = this.plugin115RecycleDays;
        this.plugin115RecycleDraftAccounts = normalizeRecycleAccounts(this.plugin115RecycleAccounts).slice();
        this.plugin115RecycleDraftMainPassword = this.plugin115RecycleMainPassword;
        this.plugin115RecycleDraftSubPassword = this.plugin115RecycleSubPassword;
        this.plugin115RecycleDraftScheduleEnabled = this.plugin115RecycleScheduleEnabled;
        this.plugin115RecycleDraftScheduleCron = this.plugin115RecycleScheduleCron;
        this.plugin115RecycleConfigOpen = true;
      },
      close115RecycleConfig() {
        this.plugin115RecycleConfigOpen = false;
        if (this.pluginPageID === "115-recycle") this.backPluginList();
      },
      async save115RecycleConfig() {
        const days = normalizeDays(this.plugin115RecycleDraftDays);
        const accounts = normalizeRecycleAccounts(this.plugin115RecycleDraftAccounts);
        const previousCron = this.plugin115RecycleScheduleCron;
        this.plugin115RecycleDays = days;
        this.plugin115RecycleDraftDays = days;
        this.plugin115RecycleAccounts = accounts;
        this.plugin115RecycleDraftAccounts = accounts.slice();
        this.plugin115RecycleMainPassword = this.plugin115RecycleDraftMainPassword || "";
        this.plugin115RecycleSubPassword = this.plugin115RecycleDraftSubPassword || "";
        this.plugin115RecycleScheduleEnabled = !!this.plugin115RecycleDraftScheduleEnabled;
        this.plugin115RecycleScheduleCron = scheduleCronInput(this.plugin115RecycleDraftScheduleCron, "0 30 3 * * *");
        try {
          writeLocalState("flowpan.plugin.115recycle.days", String(days));
          writeLocalState("flowpan.plugin.115recycle.accounts", accounts.join(","));
          writeLocalState("flowpan.plugin.115recycle.account", accounts[0]);
        } catch (error) {
          // ignore localStorage errors
        }
        try {
          await this.savePluginScheduleConfig();
          this.plugin115RecycleConfigOpen = this.pluginPageID === "115-recycle";
          this.showNotice("115 回收站清理配置已保存。", "success");
        } catch (error) {
          this.plugin115RecycleScheduleCron = previousCron;
          this.showNotice(error.message || "保存回收站配置失败", "warning");
        }
      },
      async clean115Recycle() {
        if (!this.plugin115RecycleEnabled) {
          this.showNotice("请先启用 115 回收站清理插件。", "warning");
          return;
        }
        const days = normalizeDays(this.plugin115RecycleDays);
        const accounts = normalizeRecycleAccounts(this.plugin115RecycleAccounts);
        this.plugin115RecycleCleaning = true;
        this.plugin115RecycleResult = null;
        try {
          const payload = await this.requestJSON("/api/plugins/115/recycle/clean", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              days,
              main_password: this.plugin115RecycleMainPassword || "",
              sub_password: this.plugin115RecycleSubPassword || "",
              passwords: {
                main: this.plugin115RecycleMainPassword || "",
                sub115: this.plugin115RecycleSubPassword || "",
              },
              account: accounts[0],
              accounts,
              confirm: "清空回收站",
            }),
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "清理回收站失败");
          }
          this.plugin115RecycleResult = { message: payload.msg || "回收站清理完成。", failed: false };
          this.showNotice(payload.msg || "回收站清理完成。", "success");
        } catch (error) {
          this.plugin115RecycleResult = { message: error.message || "清理回收站失败", failed: true };
          this.showNotice(error.message || "清理回收站失败", "warning");
        } finally {
          this.plugin115RecycleCleaning = false;
        }
      },
      async sign115Account(account) {
        if (!this.plugin115SignEnabled) {
          this.showNotice("请先启用 115 签到插件。", "warning");
          return;
        }
        account = normalizeRecycleAccounts([account])[0] || "main";
        if (this.plugin115Signing[account]) {
          return;
        }
        this.plugin115Signing[account] = true;
        try {
          const payload = await this.requestJSON("/api/plugins/115/sign", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ account }),
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "签到失败");
          }
          this.showNotice(payload.msg || "签到成功", "success");
        } catch (error) {
          this.showNotice(error.message || "签到失败", "warning");
        } finally {
          this.plugin115Signing[account] = false;
        }
      },
      is115SignRunning() {
        return Object.values(this.plugin115Signing || {}).some(Boolean);
      },
      async sign115ConfiguredAccounts() {
        if (!this.plugin115SignEnabled || this.is115SignRunning()) {
          return;
        }
        const accounts = normalizeRecycleAccounts(this.plugin115SignAccounts);
        for (const account of accounts) {
          await this.sign115Account(account);
        }
      },
      open115SignConfig() {
        this.plugin115SignDraftScheduleEnabled = this.plugin115SignScheduleEnabled;
        this.plugin115SignDraftScheduleCron = this.plugin115SignScheduleCron;
        this.plugin115SignDraftAccounts = normalizeRecycleAccounts(this.plugin115SignAccounts).slice();
        this.plugin115SignConfigOpen = true;
      },
      close115SignConfig() {
        this.plugin115SignConfigOpen = false;
      },
      async save115SignConfig() {
        const previousCron = this.plugin115SignScheduleCron;
        this.plugin115SignScheduleEnabled = !!this.plugin115SignDraftScheduleEnabled;
        this.plugin115SignScheduleCron = scheduleCronInput(this.plugin115SignDraftScheduleCron, "0 0 8 * * *");
        this.plugin115SignAccounts = normalizeRecycleAccounts(this.plugin115SignDraftAccounts);
        try {
          await this.savePluginScheduleConfig();
          this.plugin115SignConfigOpen = false;
          this.showNotice("115 签到定时配置已保存。", "success");
        } catch (error) {
          this.plugin115SignScheduleCron = previousCron;
          this.showNotice(error.message || "保存签到定时配置失败", "warning");
        }
      },
      async openSub115PoolRulesPlugin() {
        this.pluginSub115PoolRulesOpen = true;
        if (this.loadSub115PoolConfig) {
          await this.safeModuleTask("sub115Pool", () => this.loadSub115PoolConfig({ quiet: true }), { quiet: true });
        }
        if (this.loadSub115PoolEmbyUsers) {
          await this.safeModuleTask("sub115Pool", () => this.loadSub115PoolEmbyUsers({ quiet: true }), { quiet: true });
        }
      },
      closeSub115PoolRulesPlugin() {
        this.pluginSub115PoolRulesOpen = false;
        if (this.pluginPageID === "sub115-pool-rules") this.backPluginList();
      },
      async saveSub115PoolRulesPlugin() {
        if (!this.saveSub115PoolConfig) {
          return;
        }
        try {
          await this.saveSub115PoolConfig({ quiet: true });
          this.pluginSub115PoolRulesOpen = this.pluginPageID === "sub115-pool-rules";
          this.showNotice("115 小号池规则已保存。", "success");
        } catch (error) {
          this.showNotice(error.message || "保存 115 小号池规则失败", "warning");
        }
      },
    },
    sectionTemplate: `
          <section v-else-if="activeNav === 'plugin'" class="config-panel plugin-panel">
            
 <div class="plugin-card-grid plugin-card-grid-ops">
          <re0-plugin ref="pluginRE0Catalog" :request-json="requestJSON" @open="openPluginPage('re0')"></re0-plugin>
          <plugin-host-grid ref="pluginCatalog" :ready="auth.authenticated" :request-json="requestJSON" @open="openPluginPage($event)" @close="backPluginList()" @config-saved="loadPluginScheduleConfig()"></plugin-host-grid>
              <article role="button" tabindex="0" @click="openPluginPage('115-recycle')" @keydown.enter.prevent="openPluginPage('115-recycle')" @keydown.space.prevent="openPluginPage('115-recycle')" class="plugin-card" data-plugin-id="115-recycle">
                <div class="plugin-card-banner">
                <span class="plugin-live-dot"></span>
                <div class="plugin-card-titlebar">
                  <strong><span></span>115回收站清理</strong>
                  <div class="plugin-card-state">
                    <em>{{ plugin115RecycleEnabled ? "已启用" : "已停用" }}</em>
                    
                  </div>
                </div>

                <div class="plugin-card-overview"><p class="plugin-card-desc">清理 115 回收站，支持大号/小号勾选和定时执行。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="trash"></plugin-icon></span></div>
                </div>

                <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
              </article>



              <article role="button" tabindex="0" @click="openPluginPage('sub115-pool-rules')" @keydown.enter.prevent="openPluginPage('sub115-pool-rules')" @keydown.space.prevent="openPluginPage('sub115-pool-rules')" class="plugin-card" data-plugin-id="sub115-pool-rules">
                <div class="plugin-card-banner">
                <span class="plugin-live-dot"></span>
                <div class="plugin-card-titlebar">
                  <strong><span></span>115小号池规则</strong>
                  <div class="plugin-card-state">
                    <em>{{ sub115PoolRules.length ? (sub115PoolRules.length + " 个绑定") : "未配置" }}</em>
                  </div>
                </div>

                <div class="plugin-card-overview"><p class="plugin-card-desc">配置 Emby 用户与 115 小号池的绑定规则；小号登录仍在账号页维护。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="users"></plugin-icon></span></div>
                </div>

                <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
              </article>

              <article role="button" tabindex="0" @click="openPluginPage('login-wallpaper')" @keydown.enter.prevent="openPluginPage('login-wallpaper')" @keydown.space.prevent="openPluginPage('login-wallpaper')" class="plugin-card" data-plugin-id="login-wallpaper">
                <div class="plugin-card-banner">
                <span class="plugin-live-dot"></span>
                <div class="plugin-card-titlebar">
                  <strong><span></span>登录壁纸</strong>
                  <div class="plugin-card-state">
                    <em>{{ pluginWallpaperEnabled ? "已启用" : "已停用" }}</em>
                    
                  </div>
                </div>

                <div class="plugin-card-overview"><p class="plugin-card-desc">轮换 TMDB 与 Bing 登录壁纸；TMDB/Bing 请求统一走核心 HTTP 代理。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="image"></plugin-icon></span></div>
                </div>

                <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
              </article>
${pluginToolCards}




            </div>
            <plugin-window v-if="pluginPageID" :title="pluginWindowTitle" wide @close="backPluginList()">
              <re0-plugin v-if="pluginPageID==='re0'" page :request-json="requestJSON" @close="backPluginList()"></re0-plugin>
              <plugin-host-grid v-else-if="!pluginLegacyPageIDs.includes(pluginPageID)" :active-id="pluginPageID" :ready="auth.authenticated" :request-json="requestJSON" @close="backPluginList()" @config-saved="loadPluginScheduleConfig()"></plugin-host-grid>
              <plugin-workspace v-else :data-plugin-page="pluginPageID" :description="pluginWorkspaceInfo.description" :status="pluginWorkspaceInfo.status" :tabs="pluginWorkspaceTabs" :tab="pluginWorkspaceTab" :busy="pluginWorkspaceSaving" :save-visible="pluginWorkspaceTab==='config'" :save-disabled="pluginPageID==='sub115-pool-rules' && sub115PoolSaving" @update:tab="setPluginWorkspaceTab" @close="backPluginList()" @save="savePluginWorkspace">
                <template #actions><template v-if="pluginPageID==='115-folder-clean'">
                  
                  <button class="ph-button ph-primary" type="button" :disabled="!plugin115FolderCleanEnabled || isPluginBusy('folderClean') || !plugin115FolderCleanItems.length" @click="clean115Folders()">
                    <span class="plugin-action-icon play"><plugin-icon name="play"></plugin-icon></span>{{ isPluginBusy('folderClean') ? "运行中" : "立即运行" }}
                  </button>
                </template><template v-if="pluginPageID==='local-orphan'">
                  <button class="ph-button ph-primary" type="button" :disabled="isPluginBusy('orphanScan')" @click="scanPluginOrphans()">
                    <span class="plugin-action-icon inspect"><plugin-icon name="search"></plugin-icon></span>{{ isPluginBusy('orphanScan') ? "检测中" : "检测预览" }}
                  </button>
                  <button class="ph-button ph-primary" type="button" :disabled="!pluginOrphanResult" @click="pluginWorkspaceTab='details'; openPluginOrphanPreview()">
                    <span class="plugin-action-icon list"><plugin-icon name="list"></plugin-icon></span>查看结果
                  </button>
                </template><template v-if="pluginPageID==='115-recycle'">
                  
                  <button class="ph-button ph-primary" type="button" :disabled="plugin115RecycleCleaning || !plugin115RecycleEnabled" @click="clean115Recycle()">
                    <span class="plugin-action-icon play"><plugin-icon name="play"></plugin-icon></span>
                    {{ plugin115RecycleCleaning ? "运行中" : "立即运行" }}
                  </button>
                </template><template v-if="pluginPageID==='sub115-pool-rules'">
                  
                  <button class="ph-button ph-primary" type="button" :disabled="sub115PoolLoading" @click="loadSub115PoolConfig({ quiet: true })">
                    <span class="plugin-action-icon refresh"><plugin-icon name="refresh"></plugin-icon></span>
                    {{ sub115PoolLoading ? "刷新中" : "刷新状态" }}
                  </button>
                </template><template v-if="pluginPageID==='login-wallpaper'">
                  
                  <button class="ph-button ph-primary" type="button" :disabled="!pluginWallpaperEnabled" @click="refreshAuthBackground()">
                    <span class="plugin-action-icon play"><plugin-icon name="play"></plugin-icon></span>
                    立即换图
                  </button>
                </template></template>
                <p v-if="pluginWorkspaceError" class="ph-error" role="alert">{{ pluginWorkspaceError }}</p>
                <div v-show="pluginWorkspaceTab==='config'" class="ph-workspace-form">
                  <form v-if="pluginPageID==='115-recycle' && plugin115RecycleConfigOpen" class="plugin-dialog-form" novalidate @submit.prevent="savePluginWorkspace"><div class="ph-field ph-field-switch"><label>启用插件</label><button class="ph-switch" :class="{active:plugin115RecycleEnabled}" role="switch" :aria-checked="plugin115RecycleEnabled" aria-label="启用115回收站清理" type="button" @click="toggle115RecycleEnabled()"><i></i></button></div>
                  <label class="plugin-modal-field plugin-field-wide">
                    <span>清理账号</span>
                    <div class="plugin-account-checks">
                      <label class="plugin-check-option">
                        <input v-model="plugin115RecycleDraftAccounts" type="checkbox" value="main" />
                        <span>大号</span>
                      </label>
                      <label v-for="account in sub115PluginAccounts" :key="'recycle-' + account.id" class="plugin-check-option">
                        <input v-model="plugin115RecycleDraftAccounts" type="checkbox" :value="account.plugin_value" />
                        <span>{{ account.name }}</span>
                      </label>
                    </div>
                  </label>
                  <label class="plugin-modal-field">
                    <span>保留天数</span>
                    <input v-model.number="plugin115RecycleDraftDays" class="input" type="number" min="0" step="1" />
                  </label>
                  <label class="plugin-check-option">
                    <input v-model="plugin115RecycleDraftScheduleEnabled" type="checkbox" />
                    <span>启用定时清理</span>
                  </label>
                  <label class="plugin-modal-field plugin-field-wide" v-if="plugin115RecycleDraftScheduleEnabled">
                    <span>cron 规则</span>
                    <input v-model.trim="plugin115RecycleDraftScheduleCron" class="input" type="text" placeholder="0 30 3 * * *" />
                  </label>
                  <label class="plugin-modal-field" v-if="plugin115RecycleDraftAccounts.includes('main') && !form.USE_OPEN_API">
                    <span>大号安全密钥</span>
                    <input v-model.trim="plugin115RecycleDraftMainPassword" class="input" type="text" placeholder="默认 000000" autocomplete="off" />
                  </label>
                  <label class="plugin-modal-field" v-if="plugin115RecycleDraftAccounts.includes('sub115') || plugin115RecycleDraftAccounts.some((item) => String(item).indexOf('pool:') === 0)">
                    <span>小号/号池安全密钥</span>
                    <input v-model.trim="plugin115RecycleDraftSubPassword" class="input" type="text" placeholder="默认 000000" autocomplete="off" />
                  </label>
                </form>
                  <form v-if="pluginPageID==='115-folder-clean' && plugin115FolderCleanConfigOpen" novalidate @submit.prevent="savePluginWorkspace"><div class="ph-field ph-field-switch"><label>启用插件</label><button class="ph-switch" :class="{active:plugin115FolderCleanEnabled}" role="switch" :aria-checked="plugin115FolderCleanEnabled" aria-label="启用115文件夹清理" type="button" @click="togglePluginCardEnabled('plugin115FolderCleanEnabled','115folderclean')"><i></i></button></div>
                  <div class="plugin-folder-clean-toolbar">
                    <button class="button primary" type="button" @click="add115FolderCleanItem('main')">添加大号目录</button>
                    <button v-for="account in sub115PluginAccounts" :key="'folder-clean-add-' + account.id" class="button soft-blue-button" type="button" @click="add115FolderCleanItem(account.plugin_value)">添加{{ account.name }}目录</button>
                  </div>
                  <div class="plugin-folder-clean-list">
                    <div v-for="(item, index) in plugin115FolderCleanDraftItems" :key="index" class="plugin-folder-clean-row">
                      <label class="plugin-modal-field">
                        <span>账号</span>
                        <select v-model="item.account" class="input" @change="reset115FolderCleanItem(index)">
                          <option value="main">大号</option>
                          <option v-for="account in sub115PluginAccounts" :key="'folder-clean-option-' + account.id" :value="account.plugin_value">{{ account.name }}</option>
                        </select>
                      </label>
                      <label class="plugin-modal-field">
                        <span>文件夹</span>
                        <input v-model.trim="item.path" class="input" placeholder="/需要清理的文件夹" @input="item.cid = ''" />
                      </label>
                      <label class="plugin-modal-field">
                        <span>cid</span>
                        <input v-model.trim="item.cid" class="input" placeholder="选择目录后自动填充" />
                      </label>
                      <div class="plugin-folder-clean-actions">
                        <button class="button soft-blue-button" type="button" @click="open115FolderCleanDirPicker(index)">选择目录</button>
                        <button class="button danger" type="button" @click="remove115FolderCleanItem(index)">删除</button>
                      </div>
                    </div>
                  </div>
                  <p v-if="plugin115FolderCleanError" class="ph-error" role="alert">{{ plugin115FolderCleanError }}</p>
                  
                </form>
                  <form v-if="pluginPageID==='sub115-pool-rules' && pluginSub115PoolRulesOpen" novalidate @submit.prevent="savePluginWorkspace">
                  <div class="plugin-summary sub115-rules-note">
                    规则用于把 Emby 用户绑定到指定 115 小号；小号登录、Cookie 刷新请到账号页处理。
                  </div>

                  <section class="sub115-pool-section sub115-pool-rules-section">
                    <div class="sub115-pool-section-head">
                      <div class="sub115-rules-section-title">
                        <strong>Emby 绑定</strong>
                        <small>{{ sub115PoolEmbySummary }}</small>
                      </div>
                      <div class="button-row tight sub115-rules-toolbar">
                        <button class="button" type="button" :disabled="sub115PoolLoading" @click="loadSub115PoolConfig({ quiet: true })">刷新配置</button>
                        <button class="button" type="button" :disabled="sub115PoolEmbyLoading" @click="loadSub115PoolEmbyUsers({ quiet: false })">{{ sub115PoolEmbyLoading ? "侦测中" : "侦测 Emby 用户" }}</button>
                        <button class="button" type="button" @click="addSub115PoolRule()">+ 绑定</button>
                      </div>
                    </div>

                    <div v-if="!sub115PoolLoggedAccounts.length" class="sub115-rules-empty">
                      <strong>还没有已登录小号</strong>
                      <small>请先到账号页登录 115 小号池，然后回到这里配置规则。</small>
                      <button class="button" type="button" @click="closeSub115PoolRulesPlugin(); setActiveNav('sub115Pool')">去账号页登录</button>
                    </div>
                    <div v-else-if="!sub115PoolRules.length" class="sub115-rules-empty">
                      <strong>还没有 Emby 绑定</strong>
                      <small>点击右上角“+ 绑定”，把 Emby 用户绑定到指定 115 小号。</small>
                    </div>
                    <div v-else class="sub115-pool-bind-list">
                      <div class="sub115-pool-bind-table-head">
                        <span></span>
                        <span>Emby 用户</span>
                        <span></span>
                        <span>绑定小号</span>
                        <span></span>
                      </div>
                      <div v-for="(rule, index) in sub115PoolRules" :key="index" class="sub115-pool-bind-row">
                        <div class="sub115-pool-bind-index">#{{ index + 1 }}</div>
                        <label class="plugin-modal-field sub115-pool-field">
                          <span>Emby 用户</span>
                          <select v-if="sub115PoolActiveEmbyUsers.length" class="select" :value="rule.emby_user_id" @change="setSub115PoolRuleEmbyUser(rule, $event.target.value)">
                            <option value="">选择 Emby 用户</option>
                            <option v-for="user in sub115PoolActiveEmbyUsers" :key="user.id" :value="user.id">{{ user.name || user.id }}</option>
                          </select>
                          <input v-else v-model.trim="rule.emby_user_id" class="input" type="text" placeholder="Emby UserID" />
                        </label>
                        <span class="sub115-pool-bind-arrow">→</span>
                        <label class="plugin-modal-field sub115-pool-field">
                          <span>绑定小号</span>
                          <select v-model="rule.account_id" class="select">
                            <option v-for="account in sub115PoolLoggedAccounts" :key="account.id" :value="account.id">{{ account.name }}</option>
                          </select>
                        </label>
                        <button class="button danger sub115-pool-icon-button" type="button" title="删除绑定" :disabled="sub115PoolSaving" @click="deleteSub115PoolRule(index)">×</button>
                      </div>
                    </div>
                  </section>
                </form>
                  <form v-if="pluginPageID==='login-wallpaper' && pluginWallpaperConfigOpen" class="plugin-dialog-form" novalidate @submit.prevent="savePluginWorkspace">
                  <label class="plugin-check-option plugin-field-wide">
                    <input v-model="pluginWallpaperDraftEnabled" type="checkbox" />
                    <span>启用登录页壁纸</span>
                  </label>
                  <label class="plugin-modal-field">
                    <span>壁纸来源</span>
                    <select v-model="pluginWallpaperDraftSource" class="input">
                      <option value="rotate">TMDB / Bing 轮换</option>
                      <option value="tmdb">只用 TMDB</option>
                      <option value="bing">只用 Bing</option>
                    </select>
                  </label>
                  <label class="plugin-modal-field">
                    <span>轮换间隔（秒）</span>
                    <input v-model.number="pluginWallpaperDraftIntervalSeconds" class="input" type="number" min="30" max="3600" step="30" />
                  </label>
                  <div class="plugin-summary plugin-field-wide">
                    当前策略：{{ pluginWallpaperDraftSource === "tmdb" ? "TMDB" : (pluginWallpaperDraftSource === "bing" ? "Bing" : "TMDB 与 Bing 轮换") }}；
                    网络请求：走核心 HTTP 代理。
                  </div>
                </form>
                </div>
                <template v-if="pluginWorkspaceTab==='details'"><dl class="ph-meta"><div v-if="pluginWorkspaceSnapshot"><dt>版本</dt><dd>{{ pluginWorkspaceSnapshot.definition.version }}</dd></div><div><dt>状态</dt><dd>{{ pluginWorkspaceInfo.status }}</dd></div></dl><plugin-result :result="pluginWorkspaceResult"></plugin-result><div v-if="pluginPageID==='local-orphan' && pluginOrphanResult" class="ph-workspace-orphans">
                  
                  <div class="plugin-summary plugin-orphan-note">仅使用最近一次 STRM 同步索引。勾选后删除本地孤儿媒体，并删除与其匹配的元数据；不会访问或删除 115 网盘内容。</div>
                  <div v-if="!pluginOrphanTotalCount" class="plugin-orphan-empty">没有发现本地孤儿文件或文件夹。</div>
                  <div v-else class="plugin-orphan-groups">
                    <section v-if="pluginOrphanResult.orphan_dirs && pluginOrphanResult.orphan_dirs.length" class="plugin-orphan-group">
                      <div class="plugin-orphan-group-head"><strong>孤儿文件夹</strong><button class="button" type="button" @click="selectAllPluginOrphans('dirs')">{{ pluginOrphanAllDirsSelected ? "取消全选" : "全选" }}</button></div>
                      <label v-for="item in pluginOrphanResult.orphan_dirs" :key="item.key" class="plugin-orphan-item">
                        <input v-model="pluginOrphanSelectedKeys" type="checkbox" :value="item.key" />
                        <span class="plugin-orphan-item-main"><strong>{{ item.path }}</strong><small>{{ item.media_files || 0 }} 个媒体 · {{ pluginOrphanFormatSize(item.size) }} · 元数据 {{ (item.metadata || []).length }} 个</small></span>
                      </label>
                    </section>
                    <section v-if="pluginOrphanResult.orphan_files && pluginOrphanResult.orphan_files.length" class="plugin-orphan-group">
                      <div class="plugin-orphan-group-head"><strong>孤儿文件</strong><button class="button" type="button" @click="selectAllPluginOrphans('files')">{{ pluginOrphanAllFilesSelected ? "取消全选" : "全选" }}</button></div>
                      <label v-for="item in pluginOrphanResult.orphan_files" :key="item.key" class="plugin-orphan-item">
                        <input v-model="pluginOrphanSelectedKeys" type="checkbox" :value="item.key" />
                        <span class="plugin-orphan-item-main"><strong>{{ item.path }}</strong><small>{{ pluginOrphanFormatSize(item.size) }} · 元数据 {{ (item.metadata || []).length }} 个</small></span>
                      </label>
                    </section>
                  </div>
                </div></template>
                <plugin-jobs v-if="pluginWorkspaceTab==='records'" :plugin-id="pluginPageID" :request-json="requestJSON"></plugin-jobs>
                <template #footer-extra><button v-if="pluginPageID==='local-orphan' && pluginWorkspaceTab==='details' && pluginOrphanResult" class="ph-button ph-danger-text" type="button" :disabled="!pluginOrphanSelectedKeys.length || isPluginBusy('orphanDelete')" @click="deletePluginOrphans()">{{ isPluginBusy('orphanDelete')?'删除中':'删除所选' }} · {{ pluginOrphanSelectedKeys.length }}</button></template>
              </plugin-workspace>
              <div v-if="plugin115SignConfigOpen" class="modal-mask" @click.self="close115SignConfig()">
              <section class="plugin-rule-modal">
                <div class="plugin-rule-modal-head">
                  <strong>115签到定时配置</strong>
                  <button class="modal-close" type="button" @click="close115SignConfig()">×</button>
                </div>

                <div class="plugin-rule-modal-body">
                  <label class="plugin-modal-field">
                    <span>签到账号</span>
                    <div class="plugin-account-checks">
                      <label class="plugin-check-option">
                        <input v-model="plugin115SignDraftAccounts" type="checkbox" value="main" />
                        <span>大号</span>
                      </label>
                      <label v-for="account in sub115PluginAccounts" :key="'sign-' + account.id" class="plugin-check-option">
                        <input v-model="plugin115SignDraftAccounts" type="checkbox" :value="account.plugin_value" />
                        <span>{{ account.name }}</span>
                      </label>
                    </div>
                  </label>
                  <label class="plugin-check-option">
                    <input v-model="plugin115SignDraftScheduleEnabled" type="checkbox" />
                    <span>启用定时签到</span>
                  </label>
                  <label class="plugin-modal-field" v-if="plugin115SignDraftScheduleEnabled">
                    <span>cron 规则</span>
                    <input v-model.trim="plugin115SignDraftScheduleCron" class="input" type="text" placeholder="0 0 8 * * *" />
                  </label>
                </div>

                <div class="plugin-rule-modal-footer">
                  <button class="button" type="button" @click="close115SignConfig()">取消</button>
                  <button class="button primary" type="button" @click="save115SignConfig()">保存</button>
                </div>
              </section>
            </div>
              ${pluginToolModals}
            </plugin-window>
          </section>`,
  };
})();
