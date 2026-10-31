(function () {
  const { responseOK, pagination } = window.FlowpanPanelUtils;

  window.FlowpanTransferPanel = {
    navTemplate: `
            <button
              class="nav-item"
              :class="{ active: activeNav === 'transfer' }"
              type="button"
              @click="setActiveNav('transfer')"
            >
              <span class="nav-main"><span class="nav-icon transfer"></span><span class="nav-label">转存下载</span></span>
            </button>`,
    data() {
      return {
        transferText: "",
        transferTargetPath: "/FlowpanTransfer",
        transferTargetCID: "",
        transferTargetCIDPath: "",
        transferRemoveRepeat: true,
        transferResult: null,
        transferRecordView: "tasks",
        transferTasks: [],
        transferTaskPage: 1,
        transferTaskTotal: 0,
        transferTaskPageSize: 10,
        transferStatsTasks: [],
        transferOfflineData: null,
        transferOfflineQuota: null,
        transferOfflineQuotaError: "",
        transferOfflinePage: 1,
        transferOfflinePageSize: 30,
        transferBusy: {},
        transferAutoOrganize: false,
      };
    },
    computed: {
      transferStats() {
        const source = this.transferStatsTasks.length ? this.transferStatsTasks : this.transferTasks;
        const now = new Date();
        const todayKey = [
          now.getFullYear(),
          String(now.getMonth() + 1).padStart(2, "0"),
          String(now.getDate()).padStart(2, "0"),
        ].join("-");
        const todayTasks = source.filter((task) => String((task && (task.created_at || task.updated_at)) || "").slice(0, 10) === todayKey);
        const submittedTasks = todayTasks.filter((task) => String((task && task.type) || "") !== "organize_115");
        const statusCount = (values) => submittedTasks.filter((task) => values.includes(String((task && task.status) || "").toLowerCase())).length;
        return {
          submitted: submittedTasks.length,
          running: statusCount(["running", "queued", "pending", "processing"]),
          success: statusCount(["success", "completed", "done"]),
          failed: statusCount(["failed", "error"]),
          organize: todayTasks.filter((task) => String((task && task.type) || "") === "organize_115" && ["running", "queued", "pending"].includes(String((task && task.status) || "").toLowerCase())).length,
        };
      },
    },
    methods: {
      setTransferBusy(key, value) {
        this.transferBusy = { ...this.transferBusy, [key]: !!value };
      },
      isTransferBusy(key) {
        return !!this.transferBusy[key];
      },
      transferTaskTotalPages() {
        return pagination.totalPages(this.transferTaskTotal, this.transferTaskPageSize);
      },
      transferTaskRangeText() {
        return pagination.rangeText(this.transferTaskTotal, this.transferTaskPage, this.transferTaskPageSize);
      },
      setTransferTaskPage(page) {
        return pagination.setPage(this, "transferTaskPage", page, this.transferTaskTotal, this.transferTaskPageSize, {
          hasData: this.transferTasks.length,
          load: this.loadTransferTasks,
        });
      },
      transferOfflineList() {
        return (this.transferOfflineData && this.transferOfflineData.list) || {};
      },
      transferOfflineQuotaSummary() {
        return (this.transferOfflineQuota && (this.transferOfflineQuota.summary || this.transferOfflineQuota.quota_summary)) || {};
      },
      transferOfflineQuotaText() {
        const summary = this.transferOfflineQuotaSummary();
        if (summary && summary.text) {
          return summary.text;
        }
        const valueText = (value) => {
          const number = Number(value);
          return Number.isFinite(number) ? String(number) : "";
        };
        const total = valueText(summary && summary.total);
        const used = valueText(summary && summary.used);
        const remaining = valueText(summary && summary.remaining);
        if (total) {
          return `剩余 ${remaining || 0} / ${total}，已用 ${used || 0}`;
        }
        if (remaining || used) {
          return `剩余 ${remaining || 0}，已用 ${used || 0}`;
        }
        return this.transferOfflineQuotaError || "未读取";
      },
      transferOfflineTasks() {
        const list = this.transferOfflineList();
        return Array.isArray(list.tasks) ? list.tasks : [];
      },
      transferOfflineTotal() {
        const list = this.transferOfflineList();
        return Number(list.total || this.transferOfflineTasks().length || 0);
      },
      transferOfflineTotalPages() {
        return pagination.totalPages(this.transferOfflineTotal(), this.transferOfflinePageSize);
      },
      transferOfflineRangeText() {
        return pagination.rangeText(this.transferOfflineTotal(), this.transferOfflinePage, this.transferOfflinePageSize);
      },
      setTransferOfflinePage(page) {
        return pagination.setPage(this, "transferOfflinePage", page, this.transferOfflineTotal(), this.transferOfflinePageSize, {
          hasData: this.transferOfflineTasks().length,
          load: this.loadTransferOfflineTasks,
        });
      },
      saveTransferSettings() {
        return this.saveTransferConfig({ quiet: true });
      },
      async loadTransferConfig(options = {}) {
        this.setTransferBusy("config", true);
        try {
          const payload = await this.requestJSON("/api/config/transfer");
          const data = responseOK(payload, "读取转存下载配置失败");
          this.transferTargetPath = data.target_path || "/FlowpanTransfer";
          this.transferRemoveRepeat = data.remove_repeat !== false;
          this.transferAutoOrganize = !!data.auto_organize;
          this.setTransferTargetCID(data.target_cid || "", this.transferTargetPath);
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取转存下载配置失败", "warning");
          }
        } finally {
          this.setTransferBusy("config", false);
        }
      },
      async saveTransferConfig(options = {}) {
        try {
          const payload = await this.requestJSON("/api/config/transfer", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              target_path: this.transferTargetPath,
              target_cid: this.transferTargetCID,
              remove_repeat: this.transferRemoveRepeat,
              auto_organize: this.transferAutoOrganize,
            }),
            timeoutMs: 15000,
          });
          const data = responseOK(payload, "保存转存下载配置失败");
          this.transferTargetPath = data.target_path || this.transferTargetPath || "/FlowpanTransfer";
          this.transferRemoveRepeat = data.remove_repeat !== false;
          this.transferAutoOrganize = !!data.auto_organize;
          this.setTransferTargetCID(data.target_cid || "", this.transferTargetPath);
          if (!options.quiet) {
            this.showNotice(payload.msg || "转存下载配置已保存", "success");
          }
          return data;
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "保存转存下载配置失败", "warning");
          }
          throw error;
        }
      },
      async saveTransferTargetPath() {
        const targetPath = this.normalizeTransferTargetPath(this.transferTargetPath);
        this.transferTargetPath = targetPath;
        const cachedCID = this.transferTargetCIDForPath(targetPath);
        if (cachedCID) {
          this.setTransferTargetCID(cachedCID, targetPath);
        } else if (this.transferTargetCIDPath && this.transferTargetCIDPath !== targetPath) {
          this.setTransferTargetCID("", targetPath);
        }
        await this.saveTransferConfig({ quiet: true });
      },
      normalizeTransferTargetPath(targetPath) {
        let value = String(targetPath || "").trim().replace(/\\/g, "/");
        value = value.replace(/\/+/g, "/");
        if (!value) {
          return "/FlowpanTransfer";
        }
        if (!value.startsWith("/")) {
          value = "/" + value;
        }
        return value === "/" ? "/" : value.replace(/\/+$/g, "");
      },
      transferTargetCIDForPath(targetPath) {
        const normalized = this.normalizeTransferTargetPath(targetPath);
        if (this.transferTargetCID && this.transferTargetCIDPath === normalized) {
          return this.transferTargetCID;
        }
        if (typeof this.dirPickerCachedData === "function") {
          const cached = this.dirPickerCachedData("cloud", normalized, { allowCIDOnly: true });
          const cachedCID = cached && (cached.current_id_text || (cached.current_id ? String(cached.current_id) : ""));
          if (cachedCID && cachedCID !== "0") {
            return String(cachedCID).trim();
          }
        }
        return "";
      },
      setTransferTargetCID(cid, targetPath) {
        const value = String(cid || "").trim();
        this.transferTargetCID = value && value !== "0" ? value : "";
        this.transferTargetCIDPath = this.transferTargetCID ? this.normalizeTransferTargetPath(targetPath || this.transferTargetPath) : "";
        if (this.transferTargetCID && typeof this.cacheCloudDirCID === "function") {
          this.cacheCloudDirCID(this.transferTargetCIDPath || this.transferTargetPath, this.transferTargetCID);
        }
      },
      transferTargetCIDText() {
        return this.transferTargetCID ? `cid115: ${this.transferTargetCID}` : "未绑定目录";
      },
      async loadTransferPage() {
        await this.loadTransferConfig({ quiet: true });
        await Promise.all([this.loadTransferTasks(), this.loadTransferStats({ quiet: true }), this.loadTransferOfflineQuota({ quiet: true })]);
      },
      focusTransferInput() {
        const input = this.$refs.transferTextInput;
        if (!input) return;
        input.scrollIntoView({ behavior: "smooth", block: "center" });
        input.focus();
      },
      clearTransferInput() {
        this.transferText = "";
        this.focusTransferInput();
      },
      openTransferTargetDirPicker() {
        this.openDirPicker("transfer", "cloud", "选择115目标目录", "transferTargetPath", this.transferTargetPath || "/");
      },
      async loadTransferTasks() {
        this.setTransferBusy("tasks", true);
        try {
          const data = responseOK(await this.requestJSON(`/api/plugins/115/link-transfer/tasks?page=${this.transferTaskPage}&limit=${this.transferTaskPageSize}`), "读取转存记录失败");
          this.transferTasks = Array.isArray(data.tasks) ? data.tasks : [];
          this.transferTaskTotal = Number(data.total || this.transferTasks.length || 0);
          this.transferTaskPage = Number(data.page || this.transferTaskPage || 1);
          this.transferTaskPageSize = Number(data.limit || this.transferTaskPageSize || 10);
        } catch (error) {
          this.showNotice(error.message || "读取转存记录失败", "warning");
        } finally {
          this.setTransferBusy("tasks", false);
        }
      },
      async loadTransferStats(options = {}) {
        this.setTransferBusy("stats", true);
        try {
          const data = responseOK(await this.requestJSON("/api/plugins/115/link-transfer/tasks?page=1&limit=200"), "读取转存统计失败");
          this.transferStatsTasks = Array.isArray(data.tasks) ? data.tasks : [];
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取转存统计失败", "warning");
          }
        } finally {
          this.setTransferBusy("stats", false);
        }
      },
      async loadTransferOfflineTasks(options = {}) {
        this.setTransferBusy("offline", true);
        try {
          this.transferOfflineData = responseOK(await this.requestJSON(`/api/plugins/115/offline/tasks?page=${this.transferOfflinePage}`), "读取离线任务失败");
          if (this.transferOfflineData.quota || this.transferOfflineData.quota_summary) {
            this.transferOfflineQuota = {
              quota: this.transferOfflineData.quota || {},
              summary: this.transferOfflineData.quota_summary || {},
            };
            this.transferOfflineQuotaError = "";
          }
          const list = this.transferOfflineList();
          this.transferOfflinePage = Number(list.page || this.transferOfflinePage || 1);
          this.transferOfflinePageSize = Number((list.raw && (list.raw.page_size || list.raw.page_row)) || this.transferOfflinePageSize || 30);
        } catch (error) {
          this.transferOfflineData = {
            error: error.message || "读取离线任务失败",
          };
          if (!options.quiet) {
            this.showNotice(error.message || "读取离线任务失败", "warning");
          }
        } finally {
          this.setTransferBusy("offline", false);
        }
      },
      async loadTransferOfflineQuota(options = {}) {
        this.setTransferBusy("offlineQuota", true);
        try {
          this.transferOfflineQuota = responseOK(await this.requestJSON("/api/plugins/115/offline/quota"), "读取离线配额失败");
          this.transferOfflineQuotaError = "";
        } catch (error) {
          this.transferOfflineQuotaError = error.message || "读取离线配额失败";
          if (!options.quiet) {
            this.showNotice(this.transferOfflineQuotaError, "warning");
          }
        } finally {
          this.setTransferBusy("offlineQuota", false);
        }
      },
      async deleteTransferTask(task) {
        const id = Number(task && task.id);
        if (!id) return;
        this.setTransferBusy(`taskDelete:${id}`, true);
        try {
          const payload = await this.requestJSON("/api/plugins/115/link-transfer/delete", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id }),
          });
          responseOK(payload, "删除转存记录失败");
          this.showNotice(payload.msg || "转存记录已删除", "success");
          await Promise.all([this.loadTransferTasks(), this.loadTransferStats({ quiet: true })]);
        } catch (error) {
          this.showNotice(error.message || "删除转存记录失败", "warning");
        } finally {
          this.setTransferBusy(`taskDelete:${id}`, false);
        }
      },
      async deleteTransferOfflineTask(task) {
        const infoHash = String((task && task.info_hash) || "").trim();
        if (!infoHash) {
          this.showNotice("离线任务缺少 info_hash", "warning");
          return;
        }
        this.setTransferBusy(`offlineDelete:${infoHash}`, true);
        try {
          const payload = await this.requestJSON("/api/plugins/115/offline/delete", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ info_hash: infoHash, delete_source: false }),
          });
          responseOK(payload, "删除离线任务失败");
          this.showNotice(payload.msg || "离线任务已删除", "success");
          await this.loadTransferOfflineTasks();
        } catch (error) {
          this.showNotice(error.message || "删除离线任务失败", "warning");
        } finally {
          this.setTransferBusy(`offlineDelete:${infoHash}`, false);
        }
      },
      async submitTransferLinks() {
        if (!String(this.transferText || "").trim()) {
          this.showNotice("请先粘贴 115 分享、磁力、ed2k 或 http/ftp 链接", "warning");
          return;
        }
        await this.saveTransferSettings();
        this.setTransferBusy("submit", true);
        try {
          const payload = await this.requestJSON("/api/plugins/115/link-transfer/submit", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              text: this.transferText,
              target_path: this.transferTargetPath,
              remove_repeat: this.transferRemoveRepeat,
              auto_organize: this.transferAutoOrganize,
            }),
          });
          const data = responseOK(payload, "提交失败");
          this.transferResult = data;
          this.transferText = "";
          this.showNotice(data.organize_queued ? "任务已提交，自动整理已转入后台" : (payload.msg || "任务已提交"), "success");
          this.transferTaskPage = 1;
          await Promise.all([this.loadTransferTasks(), this.loadTransferStats({ quiet: true })]);
          if (this.form && this.form.USE_OPEN_API) {
            this.transferOfflinePage = 1;
            await this.loadTransferOfflineTasks({ quiet: true });
          }
        } catch (error) {
          this.showNotice(error.message || "提交失败", "warning");
        } finally {
          this.setTransferBusy("submit", false);
        }
      },
      async clearTransferOfflineTasks(flag) {
        this.setTransferBusy("offlineClear", true);
        try {
          const payload = await this.requestJSON("/api/plugins/115/offline/clear", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ flag }),
          });
          responseOK(payload, "清理离线任务失败");
          this.showNotice(payload.msg || "离线任务已清理", "success");
          this.transferOfflinePage = 1;
          await this.loadTransferOfflineTasks();
        } catch (error) {
          this.showNotice(error.message || "清理离线任务失败", "warning");
        } finally {
          this.setTransferBusy("offlineClear", false);
        }
      },
      async clearTransferCompleted() {
        if (this.transferRecordView === "offline") {
          return this.clearTransferOfflineTasks(0);
        }
        this.setTransferBusy("taskClear", true);
        try {
          const payload = await this.requestJSON("/api/plugins/115/link-transfer/clear-completed", {
            method: "POST",
          });
          const data = responseOK(payload, "清理转存记录失败");
          this.showNotice(payload.msg || `已清理 ${data.deleted || 0} 条转存记录`, "success");
          this.transferTaskPage = 1;
          await Promise.all([this.loadTransferTasks(), this.loadTransferStats({ quiet: true })]);
        } catch (error) {
          this.showNotice(error.message || "清理转存记录失败", "warning");
        } finally {
          this.setTransferBusy("taskClear", false);
        }
      },
      transferStatusText(status) {
        const value = String(status || "");
        if (value === "success") return "成功";
        if (value === "failed") return "失败";
        if (value === "skipped") return "跳过";
        if (value === "running") return "运行中";
        return value || "-";
      },
      transferStatusClass(status) {
        const value = String(status || "").toLowerCase();
        if (["success", "completed", "done"].includes(value)) return "success";
        if (["failed", "error"].includes(value)) return "danger";
        if (["running", "queued", "pending", "processing"].includes(value)) return "running";
        return "muted";
      },
      transferTimeText(task) {
        const value = String((task && (task.updated_at || task.created_at)) || "").trim();
        if (!value) return "-";
        const now = new Date();
        const todayKey = [
          now.getFullYear(),
          String(now.getMonth() + 1).padStart(2, "0"),
          String(now.getDate()).padStart(2, "0"),
        ].join("-");
        if (value.slice(0, 10) === todayKey && value.length >= 19) return value.slice(11, 19);
        return value.length >= 16 ? value.slice(5, 16) : value;
      },
      transferTypeText(type) {
        const value = String(type || "");
        if (value === "share_115") return "115分享";
        if (value === "organize_115") return "自动整理";
        if (value === "offline") return "离线";
        return value || "-";
      },
      transferOfflineStatusText(task) {
        if (!task) return "-";
        return task.status_text || task.display_status || task.status || "-";
      },
      transferOfflineStatusClass(task) {
        const value = this.transferOfflineStatusText(task).toLowerCase();
        if (value.includes("成功") || value.includes("完成")) return "success";
        if (value.includes("失败") || value.includes("错误")) return "danger";
        if (value.includes("下载") || value.includes("运行")) return "running";
        return "muted";
      },
      transferOfflineTimeText(task) {
        const seconds = Number(task && task.add_time);
        if (!seconds) return "-";
        const date = new Date(seconds * 1000);
        if (Number.isNaN(date.getTime())) return "-";
        return date.toLocaleString();
      },
      setTransferRecordView(view) {
        this.transferRecordView = view === "offline" ? "offline" : "tasks";
        if (this.transferRecordView === "offline") {
          return this.loadTransferOfflineTasks();
        }
        return this.loadTransferTasks();
      },
    },
    sectionTemplate: `
          <section v-else-if="activeNav === 'transfer'" class="config-panel transfer-panel">
            <div class="transfer-layout">
              <article class="transfer-card transfer-submit-card">
                <div class="transfer-stat-strip">
                  <div class="transfer-stat-cell submitted">
                    <span class="transfer-stat-title"><i class="transfer-stat-dot"></i>今日提交</span>
                    <strong class="transfer-stat-num">{{ transferStats.submitted }}</strong>
                  </div>
                  <div class="transfer-stat-cell running">
                    <span class="transfer-stat-title"><i class="transfer-stat-dot"></i>执行中</span>
                    <strong class="transfer-stat-num">{{ transferStats.running }}</strong>
                  </div>
                  <div class="transfer-stat-cell success">
                    <span class="transfer-stat-title"><i class="transfer-stat-dot"></i>成功</span>
                    <strong class="transfer-stat-num">{{ transferStats.success }}</strong>
                  </div>
                  <div class="transfer-stat-cell danger">
                    <span class="transfer-stat-title"><i class="transfer-stat-dot"></i>失败</span>
                    <strong class="transfer-stat-num">{{ transferStats.failed }}</strong>
                  </div>
                  <div class="transfer-stat-cell organize">
                    <span class="transfer-stat-title"><i class="transfer-stat-dot"></i>自动整理队列</span>
                    <strong class="transfer-stat-num">{{ transferStats.organize }}</strong>
                  </div>
                </div>
                <div class="transfer-submit-body">
                  <label class="plugin-modal-field transfer-link-field">
                    <span>分享链接或下载地址</span>
                    <textarea ref="transferTextInput" v-model.trim="transferText" class="input plugin-textarea transfer-textarea" placeholder="每行一个 115 分享、磁力、ED2K 或 HTTP/FTP 链接；访问码可跟在链接后面"></textarea>
                    <small class="transfer-field-help">识别后自动选择转存或离线下载，成功任务可进入自动整理。</small>
                  </label>
                  <div class="transfer-submit-side">
                    <label class="plugin-modal-field">
                      <span>保存目录</span>
                      <span class="transfer-target-dir-control">
                        <span class="transfer-dir-row">
                          <input v-model.trim="transferTargetPath" class="input" placeholder="/FlowpanTransfer" @blur="saveTransferTargetPath()" @change="saveTransferTargetPath()" />
                          <button class="button transfer-secondary-button" type="button" @click="openTransferTargetDirPicker()">选择目录</button>
                        </span>
                        <small class="organize-dir-cid">{{ transferTargetCIDText() }}</small>
                      </span>
                    </label>
                    <div class="transfer-submit-actions">
                      <div class="transfer-quick-options">
                        <label class="transfer-mini-option">
                          <input v-model="transferRemoveRepeat" type="checkbox" @change="saveTransferSettings()" />
                          <span>跳过重复</span>
                        </label>
                        <label class="transfer-mini-option">
                          <input v-model="transferAutoOrganize" type="checkbox" @change="saveTransferSettings()" />
                          <span>自动整理</span>
                        </label>
                      </div>
                      <div class="transfer-action-primary">
                        <button class="button transfer-secondary-button" type="button" :disabled="!transferText" @click="clearTransferInput()">清空</button>
                        <button class="button primary" type="button" :disabled="isTransferBusy('submit')" @click="submitTransferLinks()">
                          {{ isTransferBusy('submit') ? "处理中" : "开始处理" }}
                        </button>
                      </div>
                    </div>
                  </div>
                </div>
                <div v-if="transferResult" class="plugin-transfer-summary">
                  <span>成功 {{ transferResult.success || 0 }}</span>
                  <span>失败 {{ transferResult.failed || 0 }}</span>
                  <span>跳过 {{ transferResult.skipped || 0 }}</span>
                  <span v-if="transferResult.organize_queued">后台整理已排队</span>
                  <span v-if="transferResult.organize">整理移动 {{ transferResult.organize.moved || 0 }}</span>
                  <span v-if="transferResult.organize_error">整理失败 {{ transferResult.organize_error }}</span>
                </div>
              </article>

              <article class="transfer-card transfer-record-card">
                <div class="transfer-card-head transfer-record-head">
                  <div>
                    <strong>任务记录</strong>
                    <small>{{ transferRecordView === "tasks" ? ("共 " + transferTaskTotal + " 条") : ("共 " + transferOfflineTotal() + " 条") }}</small>
                  </div>
                  <div class="transfer-record-tools">
                    <div class="transfer-offline-quota" :class="{ muted: transferOfflineQuotaError }">
                      <span>离线配额</span>
                      <strong>{{ isTransferBusy('offlineQuota') ? "读取中" : transferOfflineQuotaText() }}</strong>
                    </div>
                    <div class="transfer-record-tabs">
                      <button
                        class="button transfer-tab-button"
                        :class="{ active: transferRecordView === 'tasks' }"
                        type="button"
                        @click="setTransferRecordView('tasks')"
                      >
                        转存记录
                      </button>
                      <button
                        class="button transfer-tab-button"
                        :class="{ active: transferRecordView === 'offline' }"
                        type="button"
                        @click="setTransferRecordView('offline')"
                      >
                        离线任务
                      </button>
                    </div>
                    <button class="button transfer-secondary-button" type="button" :disabled="isTransferBusy('taskClear') || isTransferBusy('offlineClear')" @click="clearTransferCompleted()">清理已完成</button>
                  </div>
                </div>

                <template v-if="transferRecordView === 'tasks'">
                  <div class="plugin-transfer-table-wrap">
                    <table class="plugin-transfer-table">
                      <colgroup>
                        <col class="transfer-col-time" />
                        <col class="transfer-col-type" />
                        <col class="transfer-col-status" />
                        <col />
                        <col class="transfer-col-action" />
                      </colgroup>
                      <thead>
                        <tr>
                          <th>时间</th>
                          <th>类型</th>
                          <th>状态</th>
                          <th>名称 / 信息</th>
                          <th>操作</th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-if="!transferTasks.length">
                          <td class="transfer-empty-cell" colspan="5">暂无记录</td>
                        </tr>
                        <tr v-for="task in transferTasks" :key="task.id">
                          <td data-label="时间">{{ transferTimeText(task) }}</td>
                          <td data-label="类型">{{ transferTypeText(task.type) }}</td>
                          <td data-label="状态"><span class="transfer-status-pill" :class="transferStatusClass(task.status)">{{ transferStatusText(task.status) }}</span></td>
                          <td data-label="名称 / 信息">
                            <strong>{{ task.share_name || task.message || task.raw_link }}</strong>
                            <small v-if="task.share_name && task.message">{{ task.message }}</small>
                          </td>
                          <td data-label="操作">
                            <button
                              class="button transfer-row-action danger"
                              type="button"
                              :disabled="isTransferBusy('taskDelete:' + task.id)"
                              @click="deleteTransferTask(task)"
                            >
                              {{ isTransferBusy('taskDelete:' + task.id) ? "删除中" : "删除" }}
                            </button>
                          </td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                  <div v-if="transferTaskTotal" class="transfer-pager">
                    <span>{{ transferTaskRangeText() }}</span>
                    <div>
                      <button class="button" type="button" :disabled="transferTaskPage <= 1 || isTransferBusy('tasks')" @click="setTransferTaskPage(transferTaskPage - 1)">上一页</button>
                      <strong>{{ transferTaskPage }} / {{ transferTaskTotalPages() }}</strong>
                      <button class="button" type="button" :disabled="transferTaskPage >= transferTaskTotalPages() || isTransferBusy('tasks')" @click="setTransferTaskPage(transferTaskPage + 1)">下一页</button>
                    </div>
                  </div>
                </template>

                <template v-else>
                  <div v-if="transferOfflineData && transferOfflineData.error" class="alert warning">{{ transferOfflineData.error }}</div>
                  <div v-else class="plugin-transfer-table-wrap">
                    <table class="plugin-transfer-table">
                      <colgroup>
                        <col class="transfer-col-time" />
                        <col class="transfer-col-type" />
                        <col class="transfer-col-status" />
                        <col />
                        <col class="transfer-col-action" />
                      </colgroup>
                      <thead>
                        <tr>
                          <th>时间</th>
                          <th>进度</th>
                          <th>状态</th>
                          <th>名称 / Hash</th>
                          <th>操作</th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-if="!transferOfflineTasks().length">
                          <td class="transfer-empty-cell" colspan="5">暂无离线任务</td>
                        </tr>
                        <tr v-for="task in transferOfflineTasks()" :key="task.info_hash || task.name">
                          <td data-label="时间">{{ transferOfflineTimeText(task) }}</td>
                          <td data-label="进度">{{ task.percent || "-" }}</td>
                          <td data-label="状态"><span class="transfer-status-pill" :class="transferOfflineStatusClass(task)">{{ transferOfflineStatusText(task) }}</span></td>
                          <td data-label="名称 / Hash">
                            <strong>{{ task.name || task.info_hash }}</strong>
                            <small v-if="task.info_hash">{{ task.info_hash }}</small>
                          </td>
                          <td data-label="操作">
                            <button
                              class="button transfer-row-action danger"
                              type="button"
                              :disabled="!task.info_hash || isTransferBusy('offlineDelete:' + task.info_hash)"
                              @click="deleteTransferOfflineTask(task)"
                            >
                              {{ isTransferBusy('offlineDelete:' + task.info_hash) ? "删除中" : "删除" }}
                            </button>
                          </td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                  <div v-if="transferOfflineTotal()" class="transfer-pager">
                    <span>{{ transferOfflineRangeText() }}</span>
                    <div>
                      <button class="button" type="button" :disabled="transferOfflinePage <= 1 || isTransferBusy('offline')" @click="setTransferOfflinePage(transferOfflinePage - 1)">上一页</button>
                      <strong>{{ transferOfflinePage }} / {{ transferOfflineTotalPages() }}</strong>
                      <button class="button" type="button" :disabled="transferOfflinePage >= transferOfflineTotalPages() || isTransferBusy('offline')" @click="setTransferOfflinePage(transferOfflinePage + 1)">下一页</button>
                    </div>
                  </div>
                </template>
              </article>
            </div>
          </section>`,
  };
})();
