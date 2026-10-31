(function () {
  const { responseOK, readLocalJSON, writeLocalJSON, readPluginCardEnabled, writePluginCardEnabled } = window.FlowpanPanelUtils;
  const panel = window.FlowpanPluginPanel || {};
  const baseData = panel.data;
  const baseComputed = panel.computed || {};
  const baseMethods = panel.methods || {};
  const folderCleanStorageKey = "flowpan.plugin.115folderclean.items";

  function normalizeFolderCleanAccount(account) {
    const text = String(account || "").trim();
    if (text === "sub115") {
      return "sub115";
    }
    if (text.indexOf("pool:") === 0 && text.length > 5) {
      return text;
    }
    return "main";
  }

  function folderCleanPoolAccountID(account) {
    const normalized = normalizeFolderCleanAccount(account);
    return normalized.indexOf("pool:") === 0 ? normalized.slice(5) : "";
  }

  function normalizeFolderCleanItems(items) {
    if (!Array.isArray(items)) {
      return [];
    }
    const result = [];
    const seen = new Set();
    items.forEach((item) => {
      const account = normalizeFolderCleanAccount(item && item.account);
      const path = String((item && item.path) || "").trim();
      if (!path || path === "/") {
        return;
      }
      const key = `${account}\n${path}`;
      if (seen.has(key)) {
        return;
      }
      seen.add(key);
      result.push({
        account,
        path,
        cid: String((item && item.cid) || (item && item.id) || "").trim(),
      });
    });
    return result;
  }

  function savedFolderCleanItems() {
    return normalizeFolderCleanItems(readLocalJSON(folderCleanStorageKey, []));
  }

  function saveFolderCleanItems(items) {
    writeLocalJSON(folderCleanStorageKey, normalizeFolderCleanItems(items));
  }
  window.FlowpanPluginSaveFolderCleanItems = saveFolderCleanItems;


  panel.data = function () {
    return {
      ...(baseData ? baseData.call(this) : {}),
      pluginToolBusy: {},
      pluginRegistry: { summary: {}, plugins: [] },
      pluginRegistryHealth: null,
      pluginRegistryTasks: { tasks: [], running: {} },
      pluginRegistryFilter: "all",
      pluginRegistryLoading: false,
      pluginRegistryError: "",
      plugin115FolderCleanEnabled: readPluginCardEnabled("115folderclean", true),
      plugin115FolderCleanItems: savedFolderCleanItems(),
      plugin115FolderCleanDraftItems: [],
      plugin115FolderCleanConfigOpen: false,
      plugin115FolderCleanResult: null,
      plugin115FolderCleanError: "",
      pluginStrmURLResult: null,
      pluginOrphanResult: null,
      pluginOrphanError: "",
      pluginOrphanSelectedKeys: [],
      pluginOrphanPreviewOpen: false,
      pluginOrphanDeleteConfirmOpen: false,
      pluginOrphanDeleteConfirmKeys: [],
    };
  };

  panel.computed = {
    ...baseComputed,
    pluginRegistrySummary() {
      return (this.pluginRegistry && this.pluginRegistry.summary) || {};
    },
    pluginRegistryPlugins() {
      const plugins = this.pluginRegistry && Array.isArray(this.pluginRegistry.plugins) ? this.pluginRegistry.plugins : [];
      return plugins.slice().sort((a, b) => {
        const order = Number(a.order || 0) - Number(b.order || 0);
        if (order) {
          return order;
        }
        const category = String(a.category || "").localeCompare(String(b.category || ""), "zh-Hans-CN");
        if (category) {
          return category;
        }
        return String(a.name || a.id || "").localeCompare(String(b.name || b.id || ""), "zh-Hans-CN");
      });
    },
    pluginRegistryVisiblePlugins() {
      const filter = String(this.pluginRegistryFilter || "all");
      return this.pluginRegistryPlugins.filter((plugin) => {
        if (filter === "enabled") {
          return !!plugin.enabled;
        }
        if (filter === "scheduled") {
          return !!(plugin.schedule && plugin.schedule.enabled);
        }
        if (filter === "needs_config") {
          return plugin.status && plugin.status.state === "needs_config";
        }
        return true;
      });
    },
    pluginOrphanTotalCount() {
      const result = this.pluginOrphanResult || {};
      return (Array.isArray(result.orphan_files) ? result.orphan_files.length : 0) +
        (Array.isArray(result.orphan_dirs) ? result.orphan_dirs.length : 0);
    },
    pluginOrphanAllDirsSelected() {
      const items = this.pluginOrphanResult && Array.isArray(this.pluginOrphanResult.orphan_dirs) ? this.pluginOrphanResult.orphan_dirs : [];
      return items.length > 0 && items.every((item) => this.pluginOrphanSelectedKeys.includes(item.key));
    },
    pluginOrphanAllFilesSelected() {
      const items = this.pluginOrphanResult && Array.isArray(this.pluginOrphanResult.orphan_files) ? this.pluginOrphanResult.orphan_files : [];
      return items.length > 0 && items.every((item) => this.pluginOrphanSelectedKeys.includes(item.key));
    },
  };

  panel.methods = {
    ...baseMethods,
    async loadPluginScheduleConfig() {
      if (baseMethods.loadPluginScheduleConfig) {
        await baseMethods.loadPluginScheduleConfig.call(this);
      }
      await this.loadPluginRegistry({ quiet: true });
      await this.loadPluginRegistryHealth({ quiet: true });
      await this.loadPluginRegistryTasks({ quiet: true });
      if (this.pluginPageID && !this.pluginPageInitialized) await this.initializePluginPage();
    },
    async loadPluginRegistry(options = {}) {
      this.pluginRegistryLoading = true;
      try {
        const payload = await this.requestJSON("/api/plugins/registry");
        const registry = responseOK(payload, "读取插件注册表失败");
        this.pluginRegistry = {
          summary: registry.summary || {},
          plugins: Array.isArray(registry.plugins) ? registry.plugins : [],
          version: registry.version || "",
          generated_at: registry.generated_at || "",
        };
        this.pluginRegistryError = "";
      } catch (error) {
        this.pluginRegistryError = error.message || "读取插件注册表失败";
        if (!options.quiet) {
          this.showNotice(this.pluginRegistryError, "warning");
        }
      } finally {
        this.pluginRegistryLoading = false;
      }
    },
    async savePluginScheduleConfig(...args) {
      if (!baseMethods.savePluginScheduleConfig) {
        return null;
      }
      const result = await baseMethods.savePluginScheduleConfig.apply(this, args);
      await this.loadPluginRegistry({ quiet: true });
      return result;
    },
    async loadPluginRegistryHealth(options = {}) {
      try {
        const payload = await this.requestJSON("/api/plugins/registry/health", { timeoutMs: 15000 });
        this.pluginRegistryHealth = responseOK(payload, "读取插件健康状态失败");
      } catch (error) {
        this.pluginRegistryHealth = null;
        if (!options.quiet) {
          this.showNotice(error.message || "读取插件健康状态失败", "warning");
        }
      }
    },
    async loadPluginRegistryTasks(options = {}) {
      try {
        const payload = await this.requestJSON("/api/plugins/registry/tasks", { timeoutMs: 15000 });
        this.pluginRegistryTasks = responseOK(payload, "读取插件任务失败") || { tasks: [], running: {} };
      } catch (error) {
        this.pluginRegistryTasks = { tasks: [], running: {} };
        if (!options.quiet) {
          this.showNotice(error.message || "读取插件任务失败", "warning");
        }
      }
    },
    pluginRegistryStatusClass(plugin) {
      const status = plugin && plugin.status ? plugin.status.state : "";
      return "state-" + (status || "unknown");
    },
    setPluginRegistryFilter(filter) {
      const allowed = ["all", "enabled", "scheduled", "needs_config"];
      this.pluginRegistryFilter = allowed.includes(filter) ? filter : "all";
    },
    pluginRegistryStatusLabel(plugin) {
      const status = plugin && plugin.status ? plugin.status : {};
      return status.label || (plugin && plugin.enabled ? "已启用" : "已停用");
    },
    pluginRegistryHookText(plugin) {
      const hooks = plugin && Array.isArray(plugin.hooks) ? plugin.hooks : [];
      const labels = {
        schedule: "定时",
        interaction: "交互",
        notification: "通知",
        manual: "手动",
        ui: "界面",
      };
      return hooks.map((item) => labels[item] || item).join(" / ");
    },
    pluginRegistryMetricText(plugin) {
      const metrics = plugin && Array.isArray(plugin.metrics) ? plugin.metrics : [];
      return metrics
        .filter((item) => item && item.label)
        .map((item) => `${item.label}：${item.value || "-"}`)
        .join(" · ");
    },
    pluginRegistryActions(plugin) {
      const actions = plugin && Array.isArray(plugin.actions) ? plugin.actions : [];
      return actions.filter((action) => action && (action.ui_action || action.registry_runnable)).slice(0, 3);
    },
    pluginRegistryActionIcon(action) {
      const kind = action && action.kind ? action.kind : "";
      if (kind === "config" || kind === "login") {
        return "gear";
      }
      if (kind === "probe") {
        return "list";
      }
      return "play";
    },
    isPluginRegistryActionDisabled(plugin, action) {
      if (!action) {
        return true;
      }
      if (action.requires_enabled && !(plugin && plugin.enabled)) {
        return true;
      }
      if (plugin && plugin.status && plugin.status.state === "needs_config" && !["config", "login"].includes(action.kind || "")) {
        return true;
      }
      if (action.busy_key && this.isPluginBusy(action.busy_key)) {
        return true;
      }
      if (this.isPluginRegistryBackendRunning(plugin, action)) {
        return true;
      }
      if (plugin && plugin.id === "strm-url" && action.id === "repair") {
        return !this.pluginStrmURLResult || Number(this.pluginStrmURLResult.remaining || 0) <= 0;
      }
      return false;
    },
    async runPluginRegistryAction(plugin, action) {
      if (!action || (!action.ui_action && !action.registry_runnable) || this.isPluginRegistryActionDisabled(plugin, action)) {
        return;
      }
      const method = this[action.ui_action];
      if (action.ui_action && typeof method !== "function" && !action.registry_runnable) {
        this.showNotice(`插件动作未接入：${action.label || action.id}`, "warning");
        return;
      }
      try {
        if (typeof method !== "function") {
          await this.runPluginRegistryBackendAction(plugin, action);
        } else if (plugin && plugin.id === "strm-url") {
          await method.call(this, action.id === "repair");
        } else {
          await method.call(this);
        }
        if (action.kind !== "config") {
          await this.loadPluginRegistry({ quiet: true });
          await this.loadPluginRegistryTasks({ quiet: true });
        }
      } catch (error) {
        this.showNotice(error.message || "插件动作执行失败", "warning");
      }
    },
    async runPluginRegistryBackendAction(plugin, action, payload = undefined) {
      const body = {
        plugin_id: plugin && plugin.id ? String(plugin.id) : "",
        action_id: action && action.id ? String(action.id) : "",
      };
      if (payload !== undefined) {
        body.payload = payload;
      }
      const response = await this.requestJSON("/api/plugins/registry/action", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        timeoutMs: 300000,
      });
      const data = responseOK(response, `${(action && action.label) || "插件动作"}失败`);
      this.showNotice(response.msg || `${(action && action.label) || "插件动作"}完成`, "success");
      return data;
    },
    isPluginRegistryBackendRunning(plugin, action) {
      const running = (this.pluginRegistryTasks && this.pluginRegistryTasks.running) || {};
      const pluginID = plugin && plugin.id ? String(plugin.id) : "";
      const actionID = action && action.id ? String(action.id) : "";
      return !!running[`${pluginID}:${actionID}`];
    },
    pluginRegistryHealthText() {
      const health = this.pluginRegistryHealth || null;
      if (!health) {
        return "";
      }
      const summary = health.summary || {};
      if (health.ok) {
        return `健康检查通过 ${summary.passed || 0}/${summary.total || 0}`;
      }
      return `健康检查失败 ${summary.failed || 0}`;
    },
    focusPluginRegistryCard(plugin) {
      const id = plugin && plugin.id ? String(plugin.id) : "";
      if (!id || !this.$el) {
        return;
      }
      const selector = `[data-plugin-id="${id.replace(/"/g, '\\"')}"]`;
      const element = this.$el.querySelector(selector);
      if (!element) {
        return;
      }
      element.scrollIntoView({ behavior: "smooth", block: "center" });
      element.classList.add("plugin-card-highlight");
      window.setTimeout(() => element.classList.remove("plugin-card-highlight"), 1400);
    },
    setPluginBusy(key, value) {
      this.pluginToolBusy = { ...this.pluginToolBusy, [key]: !!value };
    },
    isPluginBusy(key) {
      return !!this.pluginToolBusy[key];
    },
    pluginOrphanFormatSize(value) {
      const bytes = Number(value || 0);
      if (!Number.isFinite(bytes) || bytes <= 0) {
        return "0 B";
      }
      const units = ["B", "KB", "MB", "GB", "TB"];
      const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
      const size = bytes / Math.pow(1024, index);
      return `${size >= 10 || index === 0 ? size.toFixed(0) : size.toFixed(1)} ${units[index]}`;
    },
    openPluginOrphanPreview() {
      if (!this.pluginOrphanResult) {
        return;
      }
      this.pluginOrphanPreviewOpen = true;
    },
    closePluginOrphanPreview() {
      if (this.isPluginBusy("orphanDelete")) {
        return;
      }
      this.pluginOrphanPreviewOpen = false;
      if (this.pluginPageID === "local-orphan") this.backPluginList();
    },
    closePluginOrphanDeleteConfirm() {
      if (this.isPluginBusy("orphanDelete")) {
        return;
      }
      this.pluginOrphanDeleteConfirmOpen = false;
      this.pluginOrphanDeleteConfirmKeys = [];
    },
    async scanPluginOrphans() {
      this.setPluginBusy("orphanScan", true);
      this.pluginOrphanError = "";
      try {
        const payload = await this.requestJSON("/api/plugins/orphan/scan", { method: "POST", timeoutMs: 300000 });
        this.pluginOrphanResult = responseOK(payload, "孤儿检测失败");
        this.pluginOrphanSelectedKeys = [];
        this.pluginOrphanPreviewOpen = true;
        this.showNotice(`检测完成：发现 ${this.pluginOrphanTotalCount} 项本地孤儿。`, "success");
      } catch (error) {
        this.pluginOrphanError = error.message || "孤儿检测失败";
        this.showNotice(error.message || "孤儿检测失败", "warning");
      } finally {
        this.setPluginBusy("orphanScan", false);
      }
    },
    selectAllPluginOrphans(type) {
      const result = this.pluginOrphanResult || {};
      const items = type === "dirs" ? result.orphan_dirs : result.orphan_files;
      const keys = (Array.isArray(items) ? items : []).map((item) => item.key);
      const selected = new Set(this.pluginOrphanSelectedKeys);
      const allSelected = keys.length > 0 && keys.every((key) => selected.has(key));
      keys.forEach((key) => allSelected ? selected.delete(key) : selected.add(key));
      this.pluginOrphanSelectedKeys = Array.from(selected);
    },
    async deletePluginOrphans() {
      const keys = Array.from(new Set(this.pluginOrphanSelectedKeys));
      if (!keys.length || this.isPluginBusy("orphanDelete")) {
        return;
      }
      this.pluginOrphanDeleteConfirmKeys = keys;
      this.pluginOrphanDeleteConfirmOpen = true;
    },
    async confirmDeletePluginOrphans() {
      const keys = Array.from(new Set(this.pluginOrphanDeleteConfirmKeys));
      if (!keys.length || this.isPluginBusy("orphanDelete")) {
        return;
      }
      this.pluginOrphanDeleteConfirmOpen = false;
      this.setPluginBusy("orphanDelete", true);
      try {
        const payload = await this.requestJSON("/api/plugins/orphan/delete", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ keys }),
          timeoutMs: 300000,
        });
        const result = responseOK(payload, "孤儿删除失败");
        this.showNotice(payload.msg || "已删除所选孤儿媒体及其元数据。", Array.isArray(result.failed) && result.failed.length ? "warning" : "success");
        this.pluginOrphanPreviewOpen = false;
        await this.scanPluginOrphans();
      } catch (error) {
        this.showNotice(error.message || "孤儿删除失败", "warning");
      } finally {
        this.pluginOrphanDeleteConfirmKeys = [];
        this.setPluginBusy("orphanDelete", false);
      }
    },
    folderCleanAccountName(account) {
      const normalized = normalizeFolderCleanAccount(account);
      if (normalized === "sub115") {
        const legacy = (this.sub115PluginAccounts || []).find((item) => item.plugin_value === "sub115");
        return (legacy && legacy.name) || "小号";
      }
      const poolID = folderCleanPoolAccountID(normalized);
      if (poolID) {
        const item = (this.sub115PoolAccounts || []).find((accountItem) => accountItem.id === poolID);
        return (item && item.name) || "号池小号";
      }
      return "大号";
    },
    clone115FolderCleanItems(items) {
      return (Array.isArray(items) ? items : []).map((item) => ({
        account: normalizeFolderCleanAccount(item && item.account),
        path: String((item && item.path) || "").trim(),
        cid: String((item && item.cid) || (item && item.id) || "").trim(),
      }));
    },
    open115FolderCleanConfig() {
      this.plugin115FolderCleanDraftItems = this.clone115FolderCleanItems(this.plugin115FolderCleanItems);
      if (!this.plugin115FolderCleanDraftItems.length) {
        this.plugin115FolderCleanDraftItems = [{ account: "main", path: "", cid: "" }];
      }
      this.plugin115FolderCleanConfigOpen = true;
    },
    close115FolderCleanConfig() {
      this.plugin115FolderCleanConfigOpen = false;
      if (this.pluginPageID === "115-folder-clean") this.backPluginList();
    },
    add115FolderCleanItem(account) {
      this.plugin115FolderCleanDraftItems = [
        ...this.plugin115FolderCleanDraftItems,
        { account: normalizeFolderCleanAccount(account), path: "", cid: "" },
      ];
    },
    remove115FolderCleanItem(index) {
      this.plugin115FolderCleanDraftItems = this.plugin115FolderCleanDraftItems.filter((_, itemIndex) => itemIndex !== index);
    },
    reset115FolderCleanItem(index) {
      const items = this.clone115FolderCleanItems(this.plugin115FolderCleanDraftItems);
      if (items[index]) {
        items[index].account = normalizeFolderCleanAccount(items[index].account);
        items[index].path = "";
        items[index].cid = "";
      }
      this.plugin115FolderCleanDraftItems = items;
    },
    async save115FolderCleanConfig() {
      const items = normalizeFolderCleanItems(this.plugin115FolderCleanDraftItems);
      this.plugin115FolderCleanItems = items;
      this.plugin115FolderCleanDraftItems = this.clone115FolderCleanItems(items);
      saveFolderCleanItems(items);
      try {
        await this.savePluginScheduleConfig();
        this.plugin115FolderCleanConfigOpen = this.pluginPageID === "115-folder-clean";
        this.showNotice(items.length ? "115 文件夹清理配置已保存。" : "已清空 115 文件夹清理配置。", "success");
      } catch (error) {
        this.showNotice(error.message || "保存 115 文件夹清理配置失败", "warning");
      }
    },
    open115FolderCleanDirPicker(index) {
      const item = this.plugin115FolderCleanDraftItems[index];
      if (!item || typeof this.openDirPicker !== "function") {
        return;
      }
      const account = normalizeFolderCleanAccount(item.account);
      const poolID = folderCleanPoolAccountID(account);
      const type = poolID ? "sub115Pool" : (account === "sub115" ? "sub115" : "cloud");
      if (poolID) {
        this.dirPicker.accountId = poolID;
      }
      this.openDirPicker("plugin115FolderClean", type, "选择清理目录", String(index), item.path || "/");
    },
    apply115FolderCleanDir(index, targetPath, item) {
      const itemIndex = Number(index);
      if (!Number.isInteger(itemIndex) || itemIndex < 0 || !this.plugin115FolderCleanDraftItems[itemIndex]) {
        return;
      }
      const items = this.clone115FolderCleanItems(this.plugin115FolderCleanDraftItems);
      items[itemIndex].path = targetPath;
      items[itemIndex].cid = String((item && (item.id_text || item.id)) || "").trim();
      const normalized = normalizeFolderCleanAccount(items[itemIndex].account);
      if (normalized.indexOf("pool:") === 0) {
        // 号池目录缓存按 accountId 隔离，目录选择器本身会写入完整缓存。
      } else if (normalized === "sub115" && typeof this.cacheSub115DirCID === "function") {
        this.cacheSub115DirCID(targetPath, items[itemIndex].cid);
      } else if (typeof this.cacheCloudDirCID === "function") {
        this.cacheCloudDirCID(targetPath, items[itemIndex].cid);
      }
      this.plugin115FolderCleanDraftItems = items;
    },
    async clean115Folders() {
      if (!this.plugin115FolderCleanEnabled) {
        this.showNotice("请先启用 115 文件夹清理插件。", "warning");
        return;
      }
      const items = normalizeFolderCleanItems(this.plugin115FolderCleanItems);
      if (!items.length) {
        this.showNotice("请先配置需要清理的文件夹。", "warning");
        this.open115FolderCleanConfig();
        return;
      }
      this.setPluginBusy("folderClean", true);
      this.plugin115FolderCleanError = "";
      try {
        const payload = await this.requestJSON("/api/plugins/115/folder-clean", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ items }),
        });
        const result = responseOK(payload, "115 文件夹清理失败");
        this.plugin115FolderCleanResult = result;
        this.showNotice(payload.msg || "115 文件夹清理完成。", result.failed ? "warning" : "success");
      } catch (error) {
        this.plugin115FolderCleanError = error.message || "115 文件夹清理失败";
        this.showNotice(error.message || "115 文件夹清理失败", "warning");
      } finally {
        this.setPluginBusy("folderClean", false);
      }
    },
    pluginJSON(data) {
      if (!data) {
        return "暂无数据";
      }
      try {
        return JSON.stringify(data, null, 2);
      } catch (error) {
        return String(data);
      }
    },
    async inspectPluginStrmURLs(rewrite) {
      const key = rewrite ? "strmURLRepair" : "strmURLCheck";
      this.setPluginBusy(key, true);
      try {
        const payload = await this.requestJSON("/api/plugins/strm-url", {
          method: rewrite ? "POST" : "GET",
          timeoutMs: 120000,
        });
        const result = responseOK(payload, rewrite ? "STRM 地址修复失败" : "STRM 地址检测失败");
        this.pluginStrmURLResult = result;
        if (rewrite) {
          this.showNotice(`已修复 ${Number(result.updated || 0)} 个 STRM 地址。`, Number(result.failed || 0) ? "warning" : "success");
        } else if (Number(result.remaining || 0) > 0) {
          this.showNotice(`检测到 ${Number(result.remaining || 0)} 个异常 STRM 地址。`, "warning");
        } else {
          this.showNotice("STRM 地址检测正常。", "success");
        }
      } catch (error) {
        this.showNotice(error.message || (rewrite ? "STRM 地址修复失败" : "STRM 地址检测失败"), "warning");
      } finally {
        this.setPluginBusy(key, false);
      }
    },
          };

  window.FlowpanPluginPanel = panel;
})();
