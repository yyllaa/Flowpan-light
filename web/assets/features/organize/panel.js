(function () {
  const { responseOK, normalizeAIStatus, readCachedAIStatus, cacheAIStatus, pagination } = window.FlowpanPanelUtils;
  const tidyUtils = window.FlowpanOrganizeTidyUtils;
  const organizeAIStatusKey = "flowpan.organize.gpt_status";
  const organizeAIStatusOptions = { allowed: ["disabled", "assist_use"], forceAsAssist: true };

  const defaultOrganizeForm = {
    source_path: "/FlowpanTransfer",
    source_cid: "",
    movie_path: "/电影",
    tv_path: "/剧集",
    existing_path: "/已存在",
    existing_cid: "",
    failed_path: "/整理失败",
    failed_cid: "",
    redundant_path: "/冗余数据",
    redundant_cid: "",
    media_exts: "mp4,mkv,avi,mov,wmv,flv,ts,iso,m2ts,rmvb,m4v",
    sidecar_exts: "srt,ass,ssa,sub,idx,sup,vtt,lrc,smi,sami,ttml,dfxp,stl,scc,mcc,cap,sbv,usf,rt,aqt,jss,mpl,mpl2,pjs,psb,mks",
    min_video_size_mb: 0,
    movie_dir_rule: "{{title}}{% if year %} ({{year}}){% endif %}",
    movie_file_rule: "{{title}}{% if year %} ({{year}}){% endif %}{% if part %}-{{part}}{% endif %}{% if videoFormat %} - {{videoFormat}}{% endif %}{{fileExt}}",
    tv_dir_rule: "{{title}}{% if year %} ({{year}}){% endif %}",
    tv_season_dir_rule: "Season {{season}}",
    tv_file_rule: "{{title}} - {{season_episode}}{% if part %}-{{part}}{% endif %}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}",
    category_rules: "",
    tidy_rules: "",
    tidy_no_record_action: "replace",
    custom_words: "",
    custom_regex: "",
    tmdb_domain: "api.tmdb.org",
    tmdb_image_domain: "https://image.tmdb.org",
    tmdb_api_key: "",
    tmdb_language: "zh-CN",
    gpt_status: readCachedAIStatus(organizeAIStatusKey, organizeAIStatusOptions),
    openai_base_url: "",
    openai_model: "",
    openai_api_key: "",
    openai_wire_api: "chat_completions",
    openai_reasoning_effort: "",
    openai_disable_response_storage: false,
  };

  function withoutLegacyOrganizeConfig(value) {
    const config = { ...(value || {}) };
    delete config.after_transfer;
    return config;
  }

  window.FlowpanOrganizePanel = {
    navTemplate: `
            <button
              class="nav-item"
              :class="{ active: activeNav === 'organize' }"
              type="button"
              @click="setActiveNav('organize')"
            >
              <span class="nav-main"><span class="nav-icon organize"></span><span class="nav-label">自动整理</span></span>
            </button>`,
    data() {
      return {
        organizeForm: { ...defaultOrganizeForm },
        organizeProvider: "115",
        organizeModule: "directory",
        organizeBusy: {},
        organizeResult: null,
        organizeLogs: [],
        organizeLogPage: 1,
        organizeLogPageSize: 10,
        organizeLogRetryEditor: { visible: false, id: 0, name: "" },
        organizeLogDiscardTarget: null,
        organizeTaskStatus: {},
        organizeStatusPollTimer: null,
        organizeTidyRules: tidyUtils ? tidyUtils.parse(defaultOrganizeForm.tidy_rules) : [],
        organizeTidyModeOptions: tidyUtils ? tidyUtils.modeOptions : [],
        organizeTidyMediaTypeOptions: tidyUtils ? tidyUtils.mediaTypeOptions : [],
        organizeTidyConditionFields: tidyUtils ? tidyUtils.conditionFields : [],
        organizeTidyEditIndex: -1,
        organizeTidyConditionEditor: { visible: false, target: null, field: "", value: "" },
        organizeCategoryDirTarget: null,
        organizeDirCids: {},
      };
    },
    methods: {
      organizeModuleTabs() {
        return [
          { key: "directory", label: "目录配置" },
          { key: "category", label: "分类策略" },
          { key: "tidy", label: "洗版策略" },
          { key: "logs", label: "整理日志" },
        ];
      },
      setOrganizeModule(module) {
        const next = this.organizeModuleTabs().some((tab) => tab.key === module) ? module : "directory";
        this.organizeModule = next;
        if (next === "logs") {
          this.loadOrganizeLogs({ quiet: true, resetPage: true });
          this.updateOrganizeLogPageSize();
        }
      },
      setOrganizeBusy(key, value) {
        this.organizeBusy = { ...this.organizeBusy, [key]: !!value };
      },
      isOrganizeBusy(key) {
        return !!this.organizeBusy[key];
      },
      setOrganizeAIStatus(value) {
        this.organizeForm.gpt_status = normalizeAIStatus(value, organizeAIStatusOptions);
        cacheAIStatus(organizeAIStatusKey, this.organizeForm.gpt_status, organizeAIStatusOptions);
      },
      setOrganizeProvider(provider) {
        this.organizeProvider = "115";
        this.organizeLogPage = 1;
        this.loadOrganizeLogs({ quiet: true, resetPage: true });
        this.refreshOrganizeStatus({ quiet: true });
      },
      openOrganizeDirPicker(field, title) {
        if (typeof this.openDirPicker !== "function") {
          return;
        }
        const startPath = (this.organizeForm && this.organizeForm[field]) || "/";        this.openDirPicker("organize", "cloud", title || "选择整理目录", field, startPath);
      },
      organizeDirectoryTargets() {
        const targets = [
          { field: "source_path", cidField: "source_cid", name: "待整理目录", fallback: "/FlowpanTransfer" },
          { field: "existing_path", cidField: "existing_cid", name: "已存在目录", fallback: "/已存在" },
          { field: "failed_path", cidField: "failed_cid", name: "失败目录", fallback: "/整理失败" },
          { field: "redundant_path", cidField: "redundant_cid", name: "冗余目录", fallback: "/冗余数据" },
        ];
        return targets.map((item) => ({
          ...item,
          path: (this.organizeForm && this.organizeForm[item.field]) || item.fallback,
          cid: this.organizeDirCID(item.field),
        }));
      },
      organizeDirCID(field) {
        return (this.organizeDirCids && this.organizeDirCids[field]) || "";
      },
      organizeDirCIDField(field) {
        return {
          source_path: "source_cid",
          movie_path: "",
          tv_path: "",
          existing_path: "existing_cid",
          failed_path: "failed_cid",
          redundant_path: "redundant_cid",
        }[field] || "";
      },
      organizeDirCIDText(field) {
        const cid = this.organizeDirCID(field);
        if (!cid) return "未绑定目录";
        return `cid115: ${cid}`;
      },
      setOrganizeDirCID(field, cid) {
        if (!field) {
          return;
        }
        const value = String(cid || "").trim();
        this.organizeDirCids = {
          ...(this.organizeDirCids || {}),
          [field]: value && value !== "0" ? value : "",
        };
        const cidField = this.organizeDirCIDField(field);
        if (cidField && this.organizeForm) {
          this.organizeForm[cidField] = value && value !== "0" ? value : "";
        }
        const path = String((this.organizeForm && this.organizeForm[field]) || "").trim();
        if (path && value && value !== "0") {
          if (typeof this.cacheCloudDirCID === "function") {
            this.cacheCloudDirCID(path, value);
          }
        }
      },
      loadOrganizeDirCidsFromForm() {
        [
          "source_path",
          "movie_path",
          "tv_path",
          "existing_path",
          "failed_path",
          "redundant_path",
        ].forEach((field) => {
          const cidField = this.organizeDirCIDField(field);
          const path = String((this.organizeForm && this.organizeForm[field]) || "").trim();
          const cid = cidField && this.organizeForm ? this.organizeForm[cidField] : "";
          if (cid) {
            this.setOrganizeDirCID(field, cid);
            return;
          }
          if (typeof this.dirPickerCachedData === "function" && typeof this.dirPickerDataCID === "function") {
            const pickerType = "cloud";
            const cached = this.dirPickerCachedData(pickerType, path, { allowCIDOnly: true });
            const cachedCID = this.dirPickerDataCID(cached);
            if (cachedCID) {
              this.setOrganizeDirCID(field, cachedCID);
              return;
            }
          }
          this.clearOrganizeDirCID(field);
        });
      },
      clearOrganizeDirCID(field) {
        this.setOrganizeDirCID(field, "");
      },
      async loadOrganizeConfig(options = {}) {
        this.setOrganizeBusy("load", true);
        try {
          this.organizeForm = withoutLegacyOrganizeConfig({
            ...defaultOrganizeForm,
            ...this.organizeForm,
            ...responseOK(await this.requestJSON("/api/organize/config"), "读取整理配置失败"),
          });
          this.organizeForm.gpt_status = normalizeAIStatus(this.organizeForm.gpt_status, organizeAIStatusOptions);
          cacheAIStatus(organizeAIStatusKey, this.organizeForm.gpt_status, organizeAIStatusOptions);
          this.loadOrganizeTidyRulesFromForm();
          this.loadOrganizeDirCidsFromForm();
          await this.loadOrganizeLogs({ quiet: true, resetPage: true });
          await this.refreshOrganizeStatus({ quiet: true });
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取整理配置失败", "warning");
          }
        } finally {
          this.setOrganizeBusy("load", false);
        }
      },
      applyOrganizeTaskStatus(status) {
        const provider = "115";
        const running = !!(status && status.running);
        const stopRequested = !!(status && status.stop_requested);
        this.organizeTaskStatus = { ...this.organizeTaskStatus, [provider]: status || { provider, running: false } };
        this.setOrganizeBusy(`run:${provider}`, running);
        this.setOrganizeBusy(`stop:${provider}`, running && stopRequested);
        this.scheduleOrganizeStatusPoll(running);
      },
      scheduleOrganizeStatusPoll(enabled) {
        if (this.organizeStatusPollTimer) {
          clearTimeout(this.organizeStatusPollTimer);
          this.organizeStatusPollTimer = null;
        }
        if (!enabled) {
          return;
        }
        this.organizeStatusPollTimer = setTimeout(() => {
          this.refreshOrganizeStatus({ quiet: true });
        }, 3000);
      },
      async refreshOrganizeStatus(options = {}) {
        const provider = "115";
        try {
          const status = responseOK(
            await this.requestJSON(`/api/organize/status?provider=${encodeURIComponent(provider)}`),
            "read organize status failed"
          );
          this.applyOrganizeTaskStatus(status);
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "read organize status failed", "warning");
          }
        }
      },
      async loadOrganizeLogs(options = {}) {
        this.setOrganizeBusy("logs", true);
        try {
          const provider = "115";
          const logs = responseOK(await this.requestJSON(`/api/organize/logs?limit=100&provider=${encodeURIComponent(provider)}`), "读取整理日志失败");
          this.organizeLogs = Array.isArray(logs) ? logs : [];
          this.organizeLogPage = pagination.clampPage(this.organizeLogPage, this.filteredOrganizeLogs().length, this.organizeLogPageSize);
          if (options.resetPage || this.organizeLogPage < 1) {
            this.organizeLogPage = 1;
          }
          this.updateOrganizeLogPageSize();
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取整理日志失败", "warning");
          }
        } finally {
          this.setOrganizeBusy("logs", false);
        }
      },
      isOrganizeRecognitionActionable(log) {
        return !!(log && (log.recognition_actionable || String(log.status || "") === "recognition_pending"));
      },
      openOrganizeLogRetry(log) {
        const id = Number(log && log.id);
        if (!id || !this.isOrganizeRecognitionActionable(log)) {
          return;
        }
        this.organizeLogRetryEditor = {
          visible: true,
          id,
          name: String(log.name || "").trim(),
        };
        this.$nextTick(() => {
          const input = this.$refs.organizeLogRetryName;
          if (input) {
            input.focus();
            input.select();
          }
        });
      },
      closeOrganizeLogRetry() {
        const id = Number(this.organizeLogRetryEditor && this.organizeLogRetryEditor.id);
        if (id && this.isOrganizeBusy(`logRetry:${id}`)) {
          return;
        }
        this.organizeLogRetryEditor = { visible: false, id: 0, name: "" };
      },
      async retryOrganizeLogRecognition() {
        const editor = this.organizeLogRetryEditor || {};
        const id = Number(editor.id);
        const name = String(editor.name || "").trim();
        const busyKey = `logRetry:${id}`;
        if (!id || this.isOrganizeBusy(busyKey)) {
          return;
        }
        if (!name) {
          this.showNotice("识别名称不能为空", "warning");
          return;
        }
        this.setOrganizeBusy(busyKey, true);
        try {
          const payload = await this.requestJSON("/api/organize/logs/retry", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id, name }),
          });
          responseOK(payload, "重新识别失败");
          this.organizeLogRetryEditor = { visible: false, id: 0, name: "" };
          this.showNotice(payload.msg || "重新识别完成", payload.data && payload.data.status === "recognition_pending" ? "warning" : "success");
          await this.loadOrganizeLogs({ quiet: true });
        } catch (error) {
          this.showNotice(error.message || "重新识别失败", "warning");
        } finally {
          this.setOrganizeBusy(busyKey, false);
        }
      },
      openOrganizeLogDiscard(log) {
        const id = Number(log && log.id);
        if (!id || !this.isOrganizeRecognitionActionable(log)) {
          return;
        }
        this.organizeLogDiscardTarget = { id, name: String(log.name || "").trim() };
      },
      closeOrganizeLogDiscard() {
        const id = Number(this.organizeLogDiscardTarget && this.organizeLogDiscardTarget.id);
        if (id && this.isOrganizeBusy(`logDiscard:${id}`)) {
          return;
        }
        this.organizeLogDiscardTarget = null;
      },
      async discardOrganizeLog() {
        const target = this.organizeLogDiscardTarget || {};
        const id = Number(target.id);
        const busyKey = `logDiscard:${id}`;
        if (!id || this.isOrganizeBusy(busyKey)) {
          return;
        }
        this.setOrganizeBusy(busyKey, true);
        try {
          const payload = await this.requestJSON("/api/organize/logs/discard", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id }),
          });
          responseOK(payload, "丢弃失败记录失败");
          this.organizeLogDiscardTarget = null;
          this.showNotice(payload.msg || "已移入识别失败目录", "success");
          await this.loadOrganizeLogs({ quiet: true });
        } catch (error) {
          this.showNotice(error.message || "丢弃失败记录失败", "warning");
        } finally {
          this.setOrganizeBusy(busyKey, false);
        }
      },
      async deleteOrganizeLog(log) {
        const id = Number(log && log.id);
        if (!id || this.isOrganizeBusy(`logDelete:${id}`)) {
          return;
        }
        this.setOrganizeBusy(`logDelete:${id}`, true);
        try {
          const payload = await this.requestJSON("/api/organize/logs/delete", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id }),
          });
          responseOK(payload, "删除整理日志失败");
          this.showNotice(payload.msg || "整理日志已删除", "success");
          await this.loadOrganizeLogs({ quiet: true });
        } catch (error) {
          this.showNotice(error.message || "删除整理日志失败", "warning");
        } finally {
          this.setOrganizeBusy(`logDelete:${id}`, false);
        }
      },
      organizeLogTotalPages() {
        return pagination.totalPages(this.filteredOrganizeLogs().length, this.organizeLogPageSize);
      },
      pagedOrganizeLogs() {
        return pagination.slice(this.filteredOrganizeLogs(), this.organizeLogPage, this.organizeLogPageSize);
      },
      filteredOrganizeLogs() {
        const provider = "115";
        return (this.organizeLogs || []).filter((log) => this.organizeLogProvider(log) === provider);
      },
      organizeLogProvider(log) {
        const provider = String(log && log.provider || "").trim().toLowerCase();
        return "115";
      },
      organizeLogPageRangeText() {
        return pagination.rangeText(this.filteredOrganizeLogs().length, this.organizeLogPage, this.organizeLogPageSize);
      },
      setOrganizeLogPage(page) {
        pagination.setPage(this, "organizeLogPage", page, this.filteredOrganizeLogs().length, this.organizeLogPageSize);
      },
      updateOrganizeLogPageSize() {
        if (this.activeNav !== "organize" || this.organizeModule !== "logs" || typeof this.$nextTick !== "function") {
          return;
        }
        this.$nextTick(() => {
          window.requestAnimationFrame(() => {
            const wrap = this.$el && this.$el.querySelector(".organize-logs-panel .organize-table-wrap");
            if (!wrap) {
              return;
            }
            const row = wrap.querySelector("tbody tr:not(:only-child), tbody tr");
            const head = wrap.querySelector("thead");
            if (!row || row.querySelector(".transfer-empty-cell")) {
              return;
            }
            const rowHeight = row.getBoundingClientRect().height || 58;
            const headHeight = head ? head.getBoundingClientRect().height : 42;
            const available = wrap.clientHeight - headHeight - 4;
            const nextSize = Math.max(1, Math.min(50, Math.floor(available / Math.max(rowHeight, 1))));
            if (Number.isFinite(nextSize) && nextSize !== this.organizeLogPageSize) {
              this.organizeLogPageSize = nextSize;
              this.organizeLogPage = pagination.clampPage(this.organizeLogPage, this.filteredOrganizeLogs().length, this.organizeLogPageSize);
            }
          });
        });
      },
      loadOrganizeTidyRulesFromForm() {
        this.organizeTidyRules = tidyUtils ? tidyUtils.parse(this.organizeForm.tidy_rules || "") : [];
      },
      syncOrganizeTidyRulesToForm() {
        if (!tidyUtils) {
          return;
        }
        this.organizeForm.tidy_rules = tidyUtils.stringify(this.organizeTidyRules);
      },
      organizeTidyOptionLabel(options, value, fallback) {
        const item = (options || []).find((option) => option.value === value);
        return item ? item.label : fallback;
      },
      organizeTidyModeLabel(value) {
        return this.organizeTidyOptionLabel(this.organizeTidyModeOptions, value, "替换");
      },
      organizeTidyMediaTypeLabel(value) {
        return this.organizeTidyOptionLabel(this.organizeTidyMediaTypeOptions, value, "全部");
      },
      organizeTidyConditionLabel(value) {
        return this.organizeTidyOptionLabel(this.organizeTidyConditionFields, value, value || "条件");
      },
      organizeTidyConditionText(condition) {
        if (!condition) {
          return "条件: -";
        }
        return `${this.organizeTidyConditionLabel(condition.field)}: ${condition.value || "-"}`;
      },
      editOrganizeTidyCondition(condition) {
        if (!condition) {
          return;
        }
        this.organizeTidyConditionEditor = {
          visible: true,
          target: condition,
          field: condition.field || (this.organizeTidyConditionFields[0] && this.organizeTidyConditionFields[0].value) || "",
          value: condition.value || "",
        };
      },
      closeOrganizeTidyConditionEditor() {
        this.organizeTidyConditionEditor = { visible: false, target: null, field: "", value: "" };
      },
      saveOrganizeTidyConditionEditor() {
        const editor = this.organizeTidyConditionEditor || {};
        if (editor.target) {
          editor.target.field = String(editor.field || "").trim();
          editor.target.value = String(editor.value || "").trim();
        }
        this.closeOrganizeTidyConditionEditor();
      },
      organizeTidyLevelSummary(level) {
        const conditions = (level && level.conditions) || [];
        if (!conditions.length) {
          return "无条件";
        }
        return conditions
          .map((condition) => `${this.organizeTidyConditionLabel(condition.field)}: ${condition.value || "-"}`)
          .join(" / ");
      },
      addOrganizeTidyRule() {
        this.organizeTidyRules.push({
          name: "新洗版策略",
          mode: "replace",
          media_type: "",
          category: "",
          scope: "",
          levels: [],
        });
      },
      openOrganizeTidyRule(index) {
        this.organizeTidyEditIndex = index;
      },
      closeOrganizeTidyRule() {
        this.organizeTidyEditIndex = -1;
      },
      organizeTidyActiveRule() {
        const index = Number(this.organizeTidyEditIndex);
        return index >= 0 && Array.isArray(this.organizeTidyRules) ? this.organizeTidyRules[index] : null;
      },
      organizeTidyRuleSubtitle(rule) {
        const items = [
          this.organizeTidyModeLabel(rule && rule.mode),
          this.organizeTidyMediaTypeLabel(rule && rule.media_type),
          rule && rule.category,
          rule && rule.scope,
        ].filter(Boolean);
        return items.length ? items.join(" · ") : "全部媒体";
      },
      async saveOrganizeTidyRuleModal() {
        if (await this.saveOrganizeConfig()) {
          this.closeOrganizeTidyRule();
        }
      },
      addOrganizeTidyLevel(rule) {
        if (!rule.levels) {
          rule.levels = [];
        }
        rule.levels.push({ conditions: [{ field: "resource_pix", value: "1080p" }] });
      },
      removeOrganizeTidyLevel(rule, index) {
        rule.levels.splice(index, 1);
      },
      moveOrganizeTidyLevel(rule, index, delta) {
        const next = index + delta;
        if (!rule.levels || next < 0 || next >= rule.levels.length) {
          return;
        }
        const [item] = rule.levels.splice(index, 1);
        rule.levels.splice(next, 0, item);
      },
      addOrganizeTidyCondition(level) {
        if (!level.conditions) {
          level.conditions = [];
        }
        level.conditions.push({ field: "resource_source", value: "" });
      },
      removeOrganizeTidyCondition(level, index) {
        level.conditions.splice(index, 1);
      },
      async saveOrganizeConfig(options = {}) {
        this.setOrganizeBusy("save", true);
        try {
          this.syncOrganizeTidyRulesToForm();
          const payload = await this.requestJSON("/api/organize/config", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(withoutLegacyOrganizeConfig(this.organizeForm)),
            timeoutMs: 15000,
          });
          this.organizeForm = withoutLegacyOrganizeConfig({
            ...defaultOrganizeForm,
            ...this.organizeForm,
            ...responseOK(payload, "保存整理配置失败"),
          });
          this.loadOrganizeTidyRulesFromForm();
          if (!options.quiet) {
            this.showNotice(payload.msg || "整理配置已保存", "success");
          }
          return true;
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "保存整理配置失败", "warning");
          }
          if (options.quiet) {
            throw error;
          }
        } finally {
          this.setOrganizeBusy("save", false);
        }
      },
      async runOrganize(provider) {
        const activeProvider = "115";
        const busyKey = `run:${activeProvider}`;
        this.setOrganizeBusy(busyKey, true);
        this.setOrganizeBusy(`stop:${activeProvider}`, false);
        try {
          this.syncOrganizeTidyRulesToForm();
          const endpoint = "/api/organize/run";
          const payload = await this.requestJSON(endpoint, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(withoutLegacyOrganizeConfig(this.organizeForm)),
          });
          this.organizeResult = responseOK(payload, "整理失败");
          await this.loadOrganizeLogs({ quiet: true, resetPage: true });
          await this.refreshOrganizeStatus({ quiet: true });
          this.showNotice(payload.msg || "整理完成", "success");
        } catch (error) {
          this.showNotice(error.message || "整理失败", "warning");
        } finally {
          await this.refreshOrganizeStatus({ quiet: true });
        }
      },
      async stopOrganize(provider) {
        const activeProvider = "115";
        const busyKey = `stop:${activeProvider}`;
        this.setOrganizeBusy(busyKey, true);
        try {
          const payload = await this.requestJSON("/api/organize/stop", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ provider: activeProvider }),
          });
          this.applyOrganizeTaskStatus(responseOK(payload, "stop organize failed"));
          this.showNotice(payload.msg || "已请求停止", "success");
        } catch (error) {
          this.showNotice(error.message || "停止整理失败", "warning");
          this.setOrganizeBusy(busyKey, false);
        }
      },
      organizeStatusText(status) {
        if (status === "moved") return "已移动";
        if (status === "redundant") return "冗余";
        if (status === "recognition_pending") return "待处理";
        if (status === "recognition_retried") return "已重试";
        if (status === "recognition_resolved") return "已解决";
        if (status === "recognition_discarded") return "已丢弃";
        if (status === "failed") return "失败";
        if (status === "skipped") return "跳过";
        return status || "-";
      },
      organizeLogDetail(log) {
        if (!log) return "";
        const episode = log.season_num ? `S${String(log.season_num).padStart(2, "0")}${log.episode_num ? `E${String(log.episode_num).padStart(2, "0")}` : ""}` : "";
        const message = this.isOrganizeRecognitionActionable(log) ? "" : log.message;
        return [log.category, episode, log.target_path, message].filter(Boolean).join(" · ");
      },
      organizeRecognitionFailureReason(log) {
        return String(log && log.message || "").trim() || "未提供失败原因";
      },
      openOrganizeCategoryDirPicker(target) {
        const provider = "115";
        this.organizeCategoryDirTarget = target ? { ...target, provider } : null;
        if (typeof this.openDirPicker === "function") {
          const startPath = (target && (target.path115 || target.path)) || "/";
          this.openDirPicker("organizeCategoryRules", "cloud", "选择115网盘目录", "category_rules", startPath);
        }
      },
      applyOrganizeCategoryDir(targetPath, item = {}) {
        const cid = String(item.id_text || item.id || "").trim();
        const target = this.organizeCategoryDirTarget;
        const provider = "115";
        if (!cid || cid === "0") {
          const label = "115 目录 cid";
          this.showNotice(`未获取到${label}，请选择具体目录`, "warning");
          return;
        }
        const current = String(this.organizeForm.category_rules || "");
        if (target && target.section && target.name) {
          const key = this.organizeCategoryCIDKey(provider);
          this.organizeForm.category_rules = this.upsertOrganizeCategoryCIDByTarget(current, target.section, target.name, cid, provider, targetPath);
          this.showNotice(`已写入 ${target.sectionText || target.section} / ${target.name} 的目录 ${key}=${cid}`, "success");
        } else {
          this.showNotice("请选择要绑定的分类", "warning");
        }
        this.organizeCategoryDirTarget = null;
      },
      organizeCategoryTargets() {
        const lines = String(this.organizeForm.category_rules || "").split("\n");
        const result = [];
        let section = "";
        for (let index = 0; index < lines.length; index += 1) {
          const line = lines[index] || "";
          const sectionMatch = /^(movie|tv):\s*$/.exec(line);
          if (sectionMatch) {
            section = sectionMatch[1];
            continue;
          }
          const categoryMatch = /^  ([^#\s][^:]*):\s*(?:\{\s*\})?\s*$/.exec(line);
          if (!categoryMatch || (section !== "movie" && section !== "tv")) {
            continue;
          }
          let cid = "";
          let cid115 = "";
          let path115 = "";
          const rules = [];
          for (let next = index + 1; next < lines.length; next += 1) {
            const nextLine = lines[next] || "";
            if (/^\S/.test(nextLine) || /^  [^#\s][^:]*:/.test(nextLine)) {
              break;
            }
            const cidMatch = /^    (cid|cid115|cid_115|cid139|cid_139|cid123|cid_123):\s*"?([^"#\s]+)"?/.exec(nextLine);
            if (cidMatch) {
              const key = String(cidMatch[1] || "").toLowerCase();
              if (key === "cid115" || key === "cid_115") {
                cid115 = cidMatch[2];
              } else if (key === "cid") {
                cid = cidMatch[2];
              }
              continue;
            }
            const pathMatch = /^    (path|path115|path_115|path139|path_139|path123|path_123):\s*"?([^"#]+)"?/.exec(nextLine);
            if (pathMatch) {
              const key = String(pathMatch[1] || "").toLowerCase();
              if (key === "path115" || key === "path_115") {
                path115 = pathMatch[2].trim();
              }
              continue;
            }
            const ruleMatch = /^    ([^#\s][^:]*):\s*"?([^"#]+)"?/.exec(nextLine);
            if (ruleMatch) {
              if (this.isOrganizeCategoryMetadataField(ruleMatch[1])) {
                continue;
              }
              rules.push(`${ruleMatch[1]}=${ruleMatch[2].trim()}`);
            }
          }
          const selectedCID = cid115 || cid;
          result.push({
            section,
            sectionText: section === "movie" ? "电影" : "剧集",
            name: categoryMatch[1].trim(),
            cid: selectedCID,
            cid115,
            genericCID: cid,
            path115,
            path: path115,
            ruleText: rules.length ? rules.join(" · ") : "兜底",
          });
        }
        return result;
      },
      organizeCategoryGroups() {
        const groups = [
          { section: "movie", title: "电影", items: [] },
          { section: "tv", title: "剧集", items: [] },
        ];
        const bySection = Object.fromEntries(groups.map((group) => [group.section, group]));
        for (const item of this.organizeCategoryTargets()) {
          if (bySection[item.section]) {
            bySection[item.section].items.push(item);
          }
        }
        return groups.filter((group) => group.items.length);
      },
      organizeCategoryRuleTags(target) {
        const text = String(target && target.ruleText || "").trim();
        if (!text || text === "兜底") {
          return ["兜底"];
        }
        return text
          .split(" · ")
          .map((item) => item.trim())
          .filter(Boolean);
      },
      organizeCategoryCIDText(target) {
        if (!target || !target.cid) {
          return "未绑定目录";
        }
        return `${this.organizeCategoryCIDKey()}: ${target.cid}`;
      },
      organizeCategoryCIDKey(provider) {
        return "cid115";
      },
      isOrganizeCategoryMetadataField(field) {
        const key = String(field || "").trim().toLowerCase();
        return ["cid", "cid115", "cid_115", "cid139", "cid_139", "cid123", "cid_123", "path", "path115", "path_115", "path139", "path_139", "path123", "path_123"].includes(key);
      },
      upsertOrganizeCategoryCIDByTarget(text, section, name, cid, provider, targetPath) {
        const lines = String(text || "").split("\n");
        const targetLine = this.findOrganizeCategoryLine(lines, section, name);
        if (targetLine < 0) {
          return this.appendOrganizeCategoryCID(lines, section, cid, name, provider, targetPath);
        }
        return this.upsertOrganizeCategoryCIDAtLine(lines, targetLine, cid, provider, targetPath);
      },
      upsertOrganizeCategoryCIDAtLine(lines, targetLine, cid, provider, targetPath) {
        lines[targetLine] = (lines[targetLine] || "").replace(/:\s*\{\s*\}\s*$/, ":");
        let insertAt = targetLine + 1;
        const key = this.organizeCategoryCIDKey(provider);
        const matchCIDLine = /^    (cid|cid115|cid_115):/;
        const pathValue = String(targetPath || "").trim();
        let cidUpdated = false;
        let pathUpdated = false;
        let metadataInsertAt = targetLine + 1;
        for (; insertAt < lines.length; insertAt += 1) {
          const line = lines[insertAt] || "";
          if (/^\S/.test(line) || /^  [^#\s][^:]*:/.test(line)) {
            break;
          }
          if (matchCIDLine.test(line)) {
            lines[insertAt] = `    ${key}: "${cid}"`;
            cidUpdated = true;
            metadataInsertAt = insertAt + 1;
            continue;
          }
          if (/^    (path|path115|path_115):/.test(line)) {
            if (pathValue) {
              lines[insertAt] = `    path115: "${pathValue}"`;
              pathUpdated = true;
            }
            continue;
          }
        }
        const insertLines = [];
        if (!cidUpdated) {
          insertLines.push(`    ${key}: "${cid}"`);
        }
        if (pathValue && !pathUpdated) {
          insertLines.push(`    path115: "${pathValue}"`);
        }
        if (insertLines.length) {
          lines.splice(metadataInsertAt, 0, ...insertLines);
        }
        return lines.join("\n");
      },
      findOrganizeCategoryLine(lines, section, name) {
        let currentSection = "";
        for (let index = 0; index < lines.length; index += 1) {
          const line = lines[index] || "";
          const sectionMatch = /^(movie|tv):\s*$/.exec(line);
          if (sectionMatch) {
            currentSection = sectionMatch[1];
            continue;
          }
          if (currentSection !== section) {
            continue;
          }
          const categoryMatch = /^  ([^#\s][^:]*):\s*(?:\{\s*\})?\s*$/.exec(line);
          if (categoryMatch && categoryMatch[1].trim() === String(name || "").trim()) {
            return index;
          }
        }
        return -1;
      },
      appendOrganizeCategoryCID(lines, section, cid, fallbackName, provider, targetPath) {
        const name = String(fallbackName || "新分类").split(/[\\/]/).filter(Boolean).pop() || "新分类";
        const key = this.organizeCategoryCIDKey(provider);
        const pathValue = String(targetPath || "").trim();
        let sectionLine = lines.findIndex((line) => line.trim() === `${section}:`);
        if (sectionLine < 0) {
          if (lines.length && lines[lines.length - 1].trim() !== "") {
            lines.push("");
          }
          lines.push(`${section}:`);
          sectionLine = lines.length - 1;
        }
        let insertAt = sectionLine + 1;
        for (; insertAt < lines.length; insertAt += 1) {
          const line = lines[insertAt] || "";
          if (/^\S/.test(line) || /^  [^#\s][^:]*:/.test(line)) break;
        }
        const block = [`  ${name}:`, `    ${key}: "${cid}"`];
        if (pathValue) {
          block.push(`    path115: "${pathValue}"`);
        }
        lines.splice(insertAt, 0, ...block);
        return lines.join("\n");
      },
    },
    sectionTemplate: `
          <section v-else-if="activeNav === 'organize'" class="config-panel transfer-panel organize-panel" :class="{ 'organize-logs-panel': organizeModule === 'logs', 'organize-tidy-panel': organizeModule === 'tidy' }">
            <div class="transfer-layout organize-layout">
              <div class="transfer-card organize-module-card">
                <div class="transfer-card-head organize-module-head">
                  <div class="organize-module-tabs" role="tablist" aria-label="自动整理模块">
                    <button
                      v-for="tab in organizeModuleTabs()"
                      :key="tab.key"
                      class="button"
                      type="button"
                      :class="{ active: organizeModule === tab.key }"
                      @click="setOrganizeModule(tab.key)"
                    >{{ tab.label }}</button>
                  </div>
                  <div class="organize-head-controls">
                    <button class="button soft-blue-button" type="button" :disabled="isOrganizeBusy('load')" @click="loadOrganizeConfig()">
                      {{ isOrganizeBusy('load') ? "刷新中" : "刷新" }}
                    </button>
                  </div>
                </div>
              </div>

              <article v-if="organizeModule === 'directory'" class="transfer-card transfer-submit-card organize-directory-card">
                <div class="transfer-card-head organize-head-actions">
                  <div class="organize-inline-config organize-head-ai">
                    <span>整理 AI 模式</span>
                    <div class="organize-segmented organize-ai-mode" role="group" aria-label="整理 AI 模式">
                      <button class="button" type="button" :class="{ active: organizeForm.gpt_status === 'disabled' }" @click="setOrganizeAIStatus('disabled')">关闭</button>
                      <button class="button" type="button" :class="{ active: organizeForm.gpt_status === 'assist_use' }" @click="setOrganizeAIStatus('assist_use')">辅助</button>
                    </div>
                  </div>
                </div>
                <div class="organize-category-group-grid organize-directory-grid">
                  <div
                    v-for="target in organizeDirectoryTargets()"
                    :key="target.field"
                    class="organize-category-target organize-directory-target"
                  >
                    <div>
                      <strong>{{ target.name }}</strong>
                      <small>{{ target.path }}</small>
                      <small>{{ organizeDirCIDText(target.field) }}</small>
                    </div>
                    <button class="button soft-blue-button" type="button" @click="openOrganizeDirPicker(target.field, '选择' + target.name)">选择目录</button>
                  </div>
                </div>
                <div class="plugin-inline-actions">
                  <button class="button primary" type="button" :disabled="isOrganizeBusy('save')" @click="saveOrganizeConfig()">
                    {{ isOrganizeBusy('save') ? "保存中" : "保存配置" }}
                  </button>
                  <button class="button success" type="button" :disabled="isOrganizeBusy('run:' + organizeProvider)" @click="runOrganize(organizeProvider)">
                    {{ isOrganizeBusy('run:' + organizeProvider) ? "整理中" : "立即整理" }}
                  </button>
                  <button
                    v-if="isOrganizeBusy('run:' + organizeProvider)"
                    class="button danger"
                    type="button"
                    :disabled="isOrganizeBusy('stop:' + organizeProvider)"
                    @click="stopOrganize(organizeProvider)"
                  >
                    {{ isOrganizeBusy('stop:' + organizeProvider) ? "停止中" : "停止" }}
                  </button>
                </div>
                <div v-if="organizeResult" class="plugin-transfer-summary">
                  <span>扫描 {{ organizeResult.scanned || 0 }}</span>
                  <span>移动 {{ organizeResult.moved || 0 }}</span>
                  <span>冗余 {{ organizeResult.redundant || 0 }}</span>
                  <span>跳过 {{ organizeResult.skipped || 0 }}</span>
                  <span>失败 {{ organizeResult.failed || 0 }}</span>
                </div>
              </article>

              <article v-if="organizeModule === 'category'" class="transfer-card organize-category-card">
                <div class="transfer-card-head compact">
                  <strong>分类策略</strong>
                  <button class="button primary" type="button" :disabled="isOrganizeBusy('save')" @click="saveOrganizeConfig()">
                    {{ isOrganizeBusy('save') ? "保存中" : "保存配置" }}
                  </button>
                </div>
                <div class="organize-category-targets">
                  <div
                    v-for="group in organizeCategoryGroups()"
                    :key="group.section"
                    class="organize-category-group"
                  >
                    <div class="organize-category-group-title">
                      <strong>{{ group.title }}</strong>
                      <span>{{ group.items.length }} 项</span>
                    </div>
                    <div class="organize-category-group-grid">
                      <div
                        v-for="target in group.items"
                        :key="target.section + ':' + target.name"
                        class="organize-category-target"
                        :class="{ bound: target.cid }"
                      >
                        <div class="organize-category-target-main">
                          <div class="organize-category-target-title">
                            <strong>{{ target.name }}</strong>
                            <small>{{ organizeCategoryCIDText(target) }}</small>
                          </div>
                          <div class="organize-category-tags">
                            <span
                              v-for="tag in organizeCategoryRuleTags(target)"
                              :key="target.section + ':' + target.name + ':' + tag"
                              class="organize-category-tag"
                            >{{ tag }}</span>
                          </div>
                        </div>
                        <button class="button soft-blue-button" type="button" @click="openOrganizeCategoryDirPicker(target)">选择目录</button>
                      </div>
                    </div>
                  </div>
                  <div v-if="!organizeCategoryGroups().length" class="empty-state">暂无二级分类策略</div>
                </div>
              </article>

              <article v-if="organizeModule === 'tidy'" class="transfer-card organize-tidy-card">
                <div class="transfer-card-head compact">
                  <strong>洗版策略</strong>
                  <div class="plugin-inline-actions">
                    <button class="button primary" type="button" :disabled="isOrganizeBusy('save')" @click="saveOrganizeConfig()">
                      {{ isOrganizeBusy('save') ? "保存中" : "保存" }}
                    </button>
                    <button class="button soft-blue-button" type="button" @click="addOrganizeTidyRule()">+ 策略</button>
                  </div>
                </div>
                <div class="organize-tidy-options">
                  <span>无历史记录</span>
                  <div class="organize-segmented" role="group" aria-label="无历史记录处理">
                    <button class="button" type="button" :class="{ active: organizeForm.tidy_no_record_action !== 'skip' }" @click="organizeForm.tidy_no_record_action = 'replace'">替换</button>
                    <button class="button" type="button" :class="{ active: organizeForm.tidy_no_record_action === 'skip' }" @click="organizeForm.tidy_no_record_action = 'skip'">跳过</button>
                  </div>
                </div>
                <div class="organize-tidy-rule-list">
                  <div v-if="!organizeTidyRules.length" class="empty-state">暂无洗版策略</div>
                  <div
                    v-for="(rule, ruleIndex) in organizeTidyRules"
                    :key="ruleIndex"
                    class="organize-tidy-group-card"
                    @click="openOrganizeTidyRule(ruleIndex)"
                  >
                    <span class="core-config-dot active"></span>
                    <span class="organize-tidy-group-main core-config-copy">
                      <strong>{{ rule.name || "未命名策略" }}</strong>
                      <small>{{ organizeTidyRuleSubtitle(rule) }}</small>
                    </span>
                    <span class="organize-tidy-group-badge core-config-emblem">{{ (rule.levels && rule.levels.length) || 0 }}级</span>
                  </div>
                </div>
                <teleport to="body">
                  <div v-if="organizeTidyActiveRule()" class="modal-mask organize-tidy-modal-mask" @click.self="closeOrganizeTidyRule()">
                    <div class="modal-card organize-tidy-modal">
                      <div class="modal-head">
                        <strong>{{ organizeTidyActiveRule().name || "未命名策略" }} - 过滤规则</strong>
                        <button class="modal-close" type="button" @click="closeOrganizeTidyRule()">×</button>
                      </div>
                      <div class="modal-body organize-tidy-modal-body">
                        <div class="organize-tidy-modal-fields">
                          <label class="plugin-modal-field">
                            <span>规则组名称</span>
                            <input v-model.trim="organizeTidyActiveRule().name" class="input" />
                          </label>
                          <label class="plugin-modal-field">
                            <span>处理方式</span>
                            <select v-model="organizeTidyActiveRule().mode" class="input">
                              <option v-for="option in organizeTidyModeOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
                            </select>
                          </label>
                          <label class="plugin-modal-field">
                            <span>媒体类型</span>
                            <select v-model="organizeTidyActiveRule().media_type" class="input">
                              <option v-for="option in organizeTidyMediaTypeOptions" :key="option.value" :value="option.value">{{ option.label }}</option>
                            </select>
                          </label>
                          <label class="plugin-modal-field">
                            <span>媒体类别</span>
                            <input v-model.trim="organizeTidyActiveRule().category" class="input" placeholder="如 动画电影 / 日番" />
                          </label>
                        </div>
                        <div class="organize-tidy-levels">
                          <div class="organize-tidy-levels-head">
                            <span>优先级规则</span>
                            <button class="button organize-compact-button soft-blue-button" type="button" @click="addOrganizeTidyLevel(organizeTidyActiveRule())">+ 优先级</button>
                          </div>
                          <div v-if="!organizeTidyActiveRule().levels || !organizeTidyActiveRule().levels.length" class="empty-state">该策略不使用优先级条件</div>
                          <div class="organize-tidy-modal-level-grid">
                            <div
                              v-for="(level, levelIndex) in organizeTidyActiveRule().levels"
                              :key="levelIndex"
                              class="organize-tidy-level organize-tidy-modal-level"
                            >
                              <div class="organize-tidy-level-head">
                                <strong>优先级 {{ levelIndex + 1 }}</strong>
                                <small>{{ ((level && level.conditions) || []).length }} 条</small>
                                <div class="organize-tidy-mini-actions">
                                  <button class="button organize-icon-button" type="button" :disabled="levelIndex === 0" title="上移" @click="moveOrganizeTidyLevel(organizeTidyActiveRule(), levelIndex, -1)">↑</button>
                                  <button class="button organize-icon-button" type="button" :disabled="levelIndex >= organizeTidyActiveRule().levels.length - 1" title="下移" @click="moveOrganizeTidyLevel(organizeTidyActiveRule(), levelIndex, 1)">↓</button>
                                  <button class="button organize-icon-button danger" type="button" title="删除优先级" @click="removeOrganizeTidyLevel(organizeTidyActiveRule(), levelIndex)">×</button>
                                </div>
                              </div>
                              <div class="organize-tidy-level-summary">{{ organizeTidyLevelSummary(level) }}</div>
                              <div class="organize-tidy-conditions organize-tidy-condition-chips">
                                <div
                                  v-for="(condition, conditionIndex) in level.conditions"
                                  :key="conditionIndex"
                                  class="organize-tidy-condition-chip"
                                >
                                  <button class="button organize-tidy-condition-chip-main" type="button" title="点击编辑条件" @click="editOrganizeTidyCondition(condition)">
                                    {{ organizeTidyConditionText(condition) }}
                                  </button>
                                  <button class="button organize-tidy-condition-chip-remove" type="button" title="删除条件" @click="removeOrganizeTidyCondition(level, conditionIndex)">×</button>
                                </div>
                                <button class="button organize-compact-button soft-blue-button" type="button" @click="addOrganizeTidyCondition(level)">+ 条件</button>
                              </div>
                            </div>
                          </div>
                        </div>
                      </div>
                      <div v-if="organizeTidyConditionEditor.visible" class="modal-mask organize-condition-modal-mask" @click.self="closeOrganizeTidyConditionEditor()">
                        <div class="modal-card organize-condition-modal">
                          <div class="modal-head">
                            <strong>编辑条件</strong>
                            <button class="modal-close" type="button" @click="closeOrganizeTidyConditionEditor()">×</button>
                          </div>
                          <div class="modal-body organize-condition-modal-body">
                            <label class="plugin-modal-field">
                              <span>条件字段</span>
                              <select v-model="organizeTidyConditionEditor.field" class="input">
                                <option v-for="field in organizeTidyConditionFields" :key="field.value" :value="field.value">{{ field.label }}</option>
                              </select>
                            </label>
                            <label class="plugin-modal-field">
                              <span>条件值</span>
                              <input v-model.trim="organizeTidyConditionEditor.value" class="input" placeholder="多个值用英文逗号分隔" @keyup.enter="saveOrganizeTidyConditionEditor()" />
                            </label>
                          </div>
                          <div class="modal-foot">
                            <button class="button" type="button" @click="closeOrganizeTidyConditionEditor()">取消</button>
                            <button class="button primary" type="button" @click="saveOrganizeTidyConditionEditor()">确定</button>
                          </div>
                        </div>
                      </div>
                      <div class="modal-foot">
                        <button class="button" type="button" @click="closeOrganizeTidyRule()">取消</button>
                        <button class="button primary" type="button" :disabled="isOrganizeBusy('save')" @click="saveOrganizeTidyRuleModal()">
                          {{ isOrganizeBusy('save') ? "保存中" : "保存" }}
                        </button>
                      </div>
                    </div>
                  </div>
                </teleport>
              </article>

              <div v-if="organizeModule === 'logs'" class="organize-result-grid">
              <article class="transfer-card organize-log-card">
                <div class="transfer-card-head compact">
                  <strong>整理日志</strong>
                  <button class="button soft-blue-button" type="button" :disabled="isOrganizeBusy('logs')" @click="loadOrganizeLogs({ resetPage: true })">
                    {{ isOrganizeBusy('logs') ? "刷新中" : "刷新" }}
                  </button>
                </div>
                <div class="plugin-transfer-table-wrap organize-table-wrap">
                  <table class="plugin-transfer-table">
                    <colgroup>
                      <col class="organize-log-col-time" />
                      <col class="organize-log-col-status" />
                      <col class="organize-log-col-main" />
                      <col class="organize-log-col-action" />
                    </colgroup>
                    <thead>
                      <tr>
                        <th>时间</th>
                        <th>状态</th>
                        <th>名称 / 目标</th>
                        <th>操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-if="!filteredOrganizeLogs().length">
                        <td class="transfer-empty-cell" colspan="4">暂无记录</td>
                      </tr>
                      <tr v-for="log in pagedOrganizeLogs()" :key="log.id">
                        <td data-label="时间">{{ log.updated_at || log.created_at }}</td>
                        <td data-label="状态">{{ organizeStatusText(log.status) }}</td>
                        <td data-label="名称 / 目标">
                          <strong>{{ log.name }}</strong>
                          <small v-if="isOrganizeRecognitionActionable(log)" class="organize-log-failure-reason">
                            失败原因：{{ organizeRecognitionFailureReason(log) }}
                          </small>
                          <small v-if="organizeLogDetail(log)">{{ organizeLogDetail(log) }}</small>
                        </td>
                        <td data-label="操作">
                          <div class="organize-log-actions">
                            <button
                              v-if="isOrganizeRecognitionActionable(log)"
                              class="button transfer-row-action organize-log-retry-action soft-blue-button"
                              type="button"
                              :disabled="isOrganizeBusy('logRetry:' + log.id) || isOrganizeBusy('logDiscard:' + log.id) || isOrganizeBusy('logDelete:' + log.id)"
                              @click="openOrganizeLogRetry(log)"
                            >
                              {{ isOrganizeBusy('logRetry:' + log.id) ? "识别中" : "重新识别" }}
                            </button>
                            <button
                              v-if="isOrganizeRecognitionActionable(log)"
                              class="button transfer-row-action"
                              type="button"
                              :disabled="isOrganizeBusy('logRetry:' + log.id) || isOrganizeBusy('logDiscard:' + log.id) || isOrganizeBusy('logDelete:' + log.id)"
                              @click="openOrganizeLogDiscard(log)"
                            >
                              {{ isOrganizeBusy('logDiscard:' + log.id) ? "丢弃中" : "丢弃" }}
                            </button>
                            <button
                              class="button transfer-row-action danger"
                              type="button"
                              :disabled="isOrganizeBusy('logRetry:' + log.id) || isOrganizeBusy('logDiscard:' + log.id) || isOrganizeBusy('logDelete:' + log.id)"
                              @click="deleteOrganizeLog(log)"
                            >
                              {{ isOrganizeBusy('logDelete:' + log.id) ? "删除中" : "删除" }}
                            </button>
                          </div>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <div v-if="filteredOrganizeLogs().length" class="organize-log-pager">
                  <span>{{ organizeLogPageRangeText() }}</span>
                  <div>
                    <button class="button" type="button" :disabled="organizeLogPage <= 1" @click="setOrganizeLogPage(organizeLogPage - 1)">上一页</button>
                    <strong>{{ organizeLogPage }} / {{ organizeLogTotalPages() }}</strong>
                    <button class="button" type="button" :disabled="organizeLogPage >= organizeLogTotalPages()" @click="setOrganizeLogPage(organizeLogPage + 1)">下一页</button>
                  </div>
                </div>
              </article>
              <teleport to="body">
                <div
                  v-if="organizeLogRetryEditor.visible"
                  class="modal-mask organize-condition-modal-mask"
                  @click.self="closeOrganizeLogRetry()"
                  @keydown.esc="closeOrganizeLogRetry()"
                >
                  <form novalidate
                    class="modal-card organize-condition-modal organize-log-action-modal"
                    role="dialog"
                    aria-modal="true"
                    aria-labelledby="organize-log-retry-title"
                    @submit.prevent="retryOrganizeLogRecognition()"
                  >
                    <div class="modal-head">
                      <strong id="organize-log-retry-title">编辑名称并重新识别</strong>
                      <button class="modal-close" type="button" aria-label="关闭" @click="closeOrganizeLogRetry()">×</button>
                    </div>
                    <div class="modal-body organize-condition-modal-body">
                      <label class="plugin-modal-field">
                        <span>识别名称</span>
                        <input
                          ref="organizeLogRetryName"
                          v-model.trim="organizeLogRetryEditor.name"
                          class="input"
                          type="text"
                          autocomplete="off"
                          :disabled="isOrganizeBusy('logRetry:' + organizeLogRetryEditor.id)"
                        />
                      </label>
                    </div>
                    <div class="modal-foot">
                      <button class="button" type="button" :disabled="isOrganizeBusy('logRetry:' + organizeLogRetryEditor.id)" @click="closeOrganizeLogRetry()">取消</button>
                      <button class="button primary" type="submit" :disabled="!String(organizeLogRetryEditor.name || '').trim() || isOrganizeBusy('logRetry:' + organizeLogRetryEditor.id)">
                        {{ isOrganizeBusy('logRetry:' + organizeLogRetryEditor.id) ? "识别中" : "重新识别" }}
                      </button>
                    </div>
                  </form>
                </div>
              </teleport>
              <teleport to="body">
                <div
                  v-if="organizeLogDiscardTarget"
                  class="modal-mask organize-condition-modal-mask"
                  @click.self="closeOrganizeLogDiscard()"
                  @keydown.esc="closeOrganizeLogDiscard()"
                >
                  <section class="confirm-dialog organize-log-discard-dialog" role="dialog" aria-modal="true" aria-labelledby="organize-log-discard-title">
                    <div class="confirm-dialog-head">
                      <strong id="organize-log-discard-title">丢弃到识别失败</strong>
                      <button class="modal-close" type="button" aria-label="关闭" @click="closeOrganizeLogDiscard()">×</button>
                    </div>
                    <p>“{{ organizeLogDiscardTarget.name || "未命名记录" }}”将移入配置的识别失败目录。</p>
                    <div class="confirm-dialog-actions">
                      <button class="button secondary" type="button" :disabled="isOrganizeBusy('logDiscard:' + organizeLogDiscardTarget.id)" @click="closeOrganizeLogDiscard()">取消</button>
                      <button class="button danger" type="button" :disabled="isOrganizeBusy('logDiscard:' + organizeLogDiscardTarget.id)" @click="discardOrganizeLog()">
                        {{ isOrganizeBusy('logDiscard:' + organizeLogDiscardTarget.id) ? "处理中" : "确认丢弃" }}
                      </button>
                    </div>
                  </section>
                </div>
              </teleport>
              </div>
            </div>
          </section>`,
  };
})();
