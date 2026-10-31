(function () {
  "use strict";

  const clone = (value) => JSON.parse(JSON.stringify(value));
  const visible = (field, draft) => !field.visible_when || draft[field.visible_when.field] === field.visible_when.equals;
  const editableConfig = (definition, config) => Object.fromEntries((definition.fields || []).filter((field) => !field.read_only).map((field) => [field.key, clone(config[field.key] === null && field.type === "secret" ? null : (config[field.key] ?? (["account-list","directory-list"].includes(field.type) ? [] : "")))]));

  function cronValid(value) {
    const fields = String(value || "").trim().split(/\s+/);
    const ranges = [[0, 59], [0, 59], [0, 23], [1, 31], [1, 12], [0, 7]];
    return fields.length === 6 && fields.every((field, index) => field.split(",").every((part) => {
      const pieces = part.split("/");
      if (pieces.length > 2 || (pieces.length === 2 && (!/^\d+$/.test(pieces[1]) || Number(pieces[1]) < 1))) return false;
      if (pieces[0] === "*") return true;
      const span = pieces[0].split("-");
      if (span.length > 2 || span.some((number) => !/^\d+$/.test(number))) return false;
      const [min, max] = ranges[index];
      return span.every((number) => Number(number) >= min && Number(number) <= max) && (span.length === 1 || Number(span[0]) <= Number(span[1]));
    }));
  }

  function validateConfig(definition, draft, options) {
    const errors = {};
    (definition.fields || []).filter((field) => !field.read_only).forEach((field) => {
      const value = draft[field.key];
      if (field.type === "boolean") {
        if (typeof value !== "boolean") errors[field.key] = "请检查" + field.label;
      } else if (field.type === "account-list") {
        const choices = (options[field.key] || []).map((option) => option.value);
        if (!Array.isArray(value) || (field.required && !value.length)) errors[field.key] = "请选择" + field.label;
        else if (new Set(value).size !== value.length || value.some((item) => !choices.includes(item))) errors[field.key] = "账号已失效，请重新选择";
      } else if (field.type === "directory-list") {
        if (!Array.isArray(value) || (field.required && !value.length) || value.some(item => typeof item !== "string" || !item.trim())) errors[field.key] = "请检查" + field.label;
      } else if (field.type === "number") {
        if (!Number.isFinite(Number(value))) errors[field.key] = "请检查" + field.label;
      } else if (field.type === "secret") { /* Blank retains the host secret. */ } else if (field.required && !String(value || "").trim()) errors[field.key] = "请填写" + field.label;
      else if (field.type === "cron" && !cronValid(value)) errors[field.key] = "请输入有效的六段定时规则";
      else if (field.type === "select" && !(field.options || []).some((option) => option.value === value)) errors[field.key] = "请选择" + field.label;
    });
    return errors;
  }

  const paths = {
    calendar: "M7 3v4m10-4v4M4 10h16M5 5h14a1 1 0 0 1 1 1v14H4V6a1 1 0 0 1 1-1Zm3 9h3m-3 3h6",
    link: "M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2",
    play: "m9 5 11 7-11 7V5Z",
    search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16Zm6-2 5 5",
    repair: "m14 5 5 5M4 20l4-1L20 7l-3-3L5 16l-1 4Z",
    settings: "M4 7h7m4 0h5M4 17h3m4 0h9M11 4v6M7 14v6",
    list: "M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01",
    more: "M5 12h.01M12 12h.01M19 12h.01",
    folder: "M3 7V5h6l2 2h10v13H3V7Zm0 3h18",
    trash: "M4 7h16M9 7V4h6v3M6 7l1 14h10l1-14M10 11v6m4-6v6",
    users: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8Zm13 10v-2a4 4 0 0 0-3-3.9M16 3.1a4 4 0 0 1 0 7.8",
    image: "M3 3h18v18H3V3Zm0 14 6-6 4 4 3-3 5 5M16 7h.01",
    scan: "M8 3H3v5m13-5h5v5M3 16v5h5m13-5v5h-5M8 12h8m-4-4v8",
    sparkles: "m12 3 2.8 6.2L21 12l-6.2 2.8L12 21l-2.8-6.2L3 12l6.2-2.8L12 3ZM4 3v4m-2-2h4",
    chevronRight: "m9 5 7 7-7 7",
    close: "m6 6 12 12M6 18 18 6",
    refresh: "M20 7v5h-5M4 17v-5h5M5 8a8 8 0 0 1 14-2l1 2M4 16l1 2a8 8 0 0 0 14-2",
  };
  const Icon = {
    props: { name: String },
    computed: { path() { return paths[this.name] || paths.link; } },
    template: `<svg class="ph-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" :stroke-width="name === 'more' ? 4 : 1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path :d="path"></path></svg>`,
  };

  let openDialogs = 0;
  let previousOverflow = "";
  const Dialog = {
    components: { PluginIcon: Icon },
    props: { title: String, subtitle: String, compact: Boolean, wide: Boolean },
    emits: ["close"],
    mounted() {
      this.returnFocus = document.activeElement;
      if (openDialogs++ === 0) { previousOverflow = document.body.style.overflow; document.body.style.overflow = "hidden"; }
      this.$nextTick(() => this.$refs.dialog.focus());
    },
    beforeUnmount() {
      if (--openDialogs === 0) document.body.style.overflow = previousOverflow;
      if (this.returnFocus && this.returnFocus.isConnected) this.returnFocus.focus();
    },
    methods: {
      keydown(event) {
        if (event.key === "Escape") { event.stopPropagation(); this.$emit("close"); }
        if (event.key !== "Tab") return;
        const items = [...this.$refs.dialog.querySelectorAll('button:not(:disabled), input:not(:disabled), select:not(:disabled), [tabindex="0"]')].filter((element) => element.tabIndex >= 0 && element.getClientRects().length);
        if (!items.length) { event.preventDefault(); return; }
        const first = items[0], last = items[items.length - 1], current = document.activeElement;
        if (event.shiftKey && (current === first || current === this.$refs.dialog)) { event.preventDefault(); last.focus(); }
        else if (!event.shiftKey && (current === last || current === this.$refs.dialog)) { event.preventDefault(); first.focus(); }
      },
    },
    template: `<teleport to="body"><div class="ph-mask" :class="{ 'ph-mask-plugin': wide }" @click.self="$emit('close')"><section ref="dialog" class="ph-dialog" :class="{ 'ph-dialog-compact': compact, 'ph-dialog-plugin': wide }" role="dialog" aria-modal="true" :aria-label="title" tabindex="-1" @keydown="keydown"><header class="ph-dialog-head"><div><h2>{{ title }}</h2><p v-if="subtitle">{{ subtitle }}</p></div><button class="ph-button ph-icon-button" type="button" aria-label="关闭" @click="$emit('close')"><plugin-icon name="close"></plugin-icon></button></header><div class="ph-dialog-body"><slot></slot></div><footer v-if="$slots.footer" class="ph-dialog-foot"><slot name="footer"></slot></footer></section></div></teleport>`,
  };

  const Workspace = {
    props: { description: String, status: String, tabs: Array, tab: String, busy: Boolean, saveVisible: Boolean, saveDisabled: Boolean, saveLabel: { type: String, default: "保存配置" } },
    emits: ["update:tab", "close", "save"],
    template: `<section class="ph-workspace"><header class="ph-workspace-head"><p>{{ description }}</p><span v-if="status" class="ph-status" :class="{busy}">{{ status }}</span><slot name="status-action"></slot></header><div class="plugin-dialog-toolbar"><nav class="ph-tabs" aria-label="插件详情"><button v-for="item in tabs" :key="item.id" type="button" :class="{active:tab===item.id}" :aria-pressed="tab===item.id" :disabled="busy" @click="$emit('update:tab',item.id)">{{ item.label }}</button></nav><div class="plugin-feature-actions"><slot name="actions"></slot></div></div><div class="ph-workspace-content"><slot></slot></div><footer class="plugin-page-footer"><span class="ph-hint">{{ busy ? '正在处理' : '' }}</span><div class="ph-footer-actions"><slot name="footer-extra"></slot><button class="ph-button" type="button" :disabled="busy" @click="$emit('close')">{{ saveVisible ? '取消' : '关闭' }}</button><button v-if="saveVisible" class="ph-button ph-primary" type="button" :disabled="busy || saveDisabled" @click="$emit('save')">{{ busy ? '保存中' : saveLabel }}</button></div></footer></section>`,
  };
  const ResultView = {
    props: { result: Object, fields: Array },
    template: `<section class="ph-result ph-workspace-result"><h3>最近结果</h3><p v-if="!result" class="ph-empty">暂无运行结果</p><template v-else><p :class="{'ph-error':result.failed}">{{ result.message }}</p><dl v-if="fields && fields.length" class="ph-metrics"><template v-for="field in fields" :key="field.key"><div v-if="result.data && result.data[field.key]!==undefined"><dt>{{ field.label }}</dt><dd>{{ result.data[field.key] }}</dd></div></template></dl><ul v-if="result.items && result.items.length" class="ph-result-items"><li v-for="(item,index) in result.items" :key="index" :class="{'ph-error':item.failed}"><strong>{{ item.label }}</strong><p>{{ item.message }}</p></li></ul></template></section>`,
  };

  const ConfigForm = {
    props: { definition: Object, draft: Object, options: Object, errors: Object, busy: Boolean, secrets: Object },
    emits: ["submit"],
    methods: {
      visible,
      directoryValue(field) { return (this.draft[field.key] || []).join(String.fromCharCode(10)); },
      updateDirectories(field, value) { this.draft[field.key] = value.split(String.fromCharCode(10)).map(item => item.trim()).filter(Boolean); },
    },
    template: `<form class="ph-form" novalidate @submit.prevent="$emit('submit')"><template v-for="field in definition.fields" :key="field.key"><div v-if="visible(field, draft)" class="ph-field" :class="{ 'ph-field-switch': field.type === 'boolean', 'ph-field-wide': field.read_only || field.type === 'path' || field.type === 'url' }"><label :for="'ph-field-' + definition.id + '-' + field.key">{{ field.label }}</label><output v-if="field.read_only" :id="'ph-field-' + definition.id + '-' + field.key" class="ph-readonly">{{ draft[field.key] || '未配置' }}</output><button v-else-if="field.type === 'boolean'" :id="'ph-field-' + definition.id + '-' + field.key" class="ph-switch" :class="{ active: draft[field.key] }" type="button" role="switch" :aria-checked="draft[field.key]" :aria-label="field.label" :disabled="busy" @click="draft[field.key] = !draft[field.key]"><i></i></button><div v-else-if="field.type === 'account-list'" class="ph-options" role="group" :aria-label="field.label"><label v-for="option in options[field.key] || []" :key="option.value" class="ph-option" :class="{ active: draft[field.key].includes(option.value) }"><input v-model="draft[field.key]" type="checkbox" :value="option.value" :disabled="busy" />{{ option.label }}</label></div><select v-else-if="field.type === 'select'" :id="'ph-field-' + definition.id + '-' + field.key" v-model="draft[field.key]" class="ph-input" :disabled="busy" :aria-invalid="!!errors[field.key]"><option v-for="option in field.options" :key="option.value" :value="option.value">{{ option.label }}</option></select><textarea v-else-if="field.type === 'directory-list'" :id="'ph-field-' + definition.id + '-' + field.key" class="ph-input" :value="directoryValue(field)" @input="updateDirectories(field, $event.target.value)" :disabled="busy" :aria-label="field.label"></textarea><input v-else :id="'ph-field-' + definition.id + '-' + field.key" v-model="draft[field.key]" class="ph-input" :type="field.type === 'secret' ? 'password' : (field.type === 'number' ? 'number' : 'text')" :disabled="busy" :aria-invalid="!!errors[field.key]" :aria-describedby="errors[field.key] ? 'ph-error-' + definition.id + '-' + field.key : undefined" autocomplete="off" /><small v-if="field.type === 'secret' && secrets && secrets[field.key] && draft[field.key] !== null" class="ph-hint">已设置，留空保留</small><button v-if="field.type === 'secret'" class="ph-button" type="button" @click="draft[field.key] = null">清除密钥</button><small v-if="field.hint" class="ph-hint">{{ field.hint }}</small><p v-if="errors[field.key]" :id="'ph-error-' + definition.id + '-' + field.key" class="ph-error" role="alert">{{ errors[field.key] }}</p></div></template><button type="submit" class="ph-visually-hidden" tabindex="-1" aria-hidden="true">保存配置</button></form>`,
  };

  const Card = {
    components: { PluginIcon: Icon, PluginDialog: Dialog, PluginConfigForm: ConfigForm, PluginWorkspace: Workspace, PluginResult: ResultView },
    props: { initial: Object, requestJson: Function, page: Boolean },
    emits: ["config-saved", "open", "close"],
    data() { return { plugin: clone(this.initial), dialog: "", dialogLoading: false, dialogGeneration: 0, draft: {}, draftInitialized: false, errors: {}, busy: "", message: "", successMessage: "", pendingAction: null, records: [], recordsLoading: false, recordsError: "", pollTimer: null, disposed: false }; },
    computed: {
      definition() { return this.plugin.definition; },
      result() { return this.plugin.result; },
      hasEditable() { return (this.definition.fields || []).some((field) => !field.read_only); },
      workspaceTabs() { return [...(this.hasEditable ? [{id:"config",label:"配置"}] : []),{id:"details",label:"详情"},{id:"records",label:"运行记录"},...(this.definition.runtime === "wasm" ? [{id:"logs",label:"日志"}] : [])]; },
      isBusy() { return !!this.busy || this.plugin.running; },
      stateLabel() { return this.isBusy ? "运行中" : this.plugin.state.label; },
      resultSummary() { return (this.definition.result_fields || []).filter((field) => this.result && this.result.data && this.result.data[field.key] !== undefined).slice(0, 3).map((field) => field.label + " " + this.result.data[field.key]).join(" · "); },
    },
    watch: { initial(value) { if (!this.page) this.plugin = clone(value); }, page: { immediate: true, handler(value) { if (value) this.openDialog(this.hasEditable ? "config" : "details"); } } },
    beforeUnmount() { this.disposed = true; clearTimeout(this.pollTimer); },
    methods: {
      async poll() {
        clearTimeout(this.pollTimer); if(this.disposed || !this.page) return;
        try { this.plugin = await this.request(""); } catch(e) { this.message=e.message; }
        if(this.plugin.running && !this.disposed) this.pollTimer=setTimeout(()=>this.poll(),2000);
      },
      async request(suffix, options = {}) {
        const payload = await this.requestJson("/api/plugins/v1/" + encodeURIComponent(this.definition.id) + suffix, { timeoutMs: 150000, strictCode: true, ...options });
        if (!payload || payload.code !== 200) throw new Error(payload?.msg || "请求失败");
        return payload.data;
      },
      actionDisabled(action) {
        if (this.isBusy || ((action.requires_enabled || this.definition.runtime === "wasm") && !this.plugin.state.enabled)) return true;
        const condition = action.requires_result;
        return !!condition && !(Number(this.result?.data?.[condition.field]) > condition.greater_than);
      },
      closeMore() { if (this.$refs.more) this.$refs.more.open = false; },
      async openDialog(tab) {
        if (this.busy === "save") return;
        const generation = ++this.dialogGeneration;
        this.closeMore(); this.dialog = tab; this.errors = {}; this.message = ""; this.successMessage = "";
        if (!this.draftInitialized) this.draft = clone(this.plugin.config);
        this.dialogLoading = false;
        if (tab === "records" || tab === "logs") return;
        this.dialogLoading = true;
        try {
          const snapshot = await this.request("");
          if (generation !== this.dialogGeneration) return;
          this.plugin = snapshot; if(snapshot.running) this.poll();
          // An execution response updates results, never an open form's draft.
          if (!this.draftInitialized) { this.draft = clone(snapshot.config); this.draftInitialized = true; }
        } catch (error) { if (generation === this.dialogGeneration) this.message = error.message; }
        finally { if (generation === this.dialogGeneration) this.dialogLoading = false; }
      },
      closeDialog() { if (this.busy === "save") return; this.dialogGeneration++; this.dialog = ""; this.dialogLoading = false; this.errors = {}; if (this.page) this.$emit("close"); },
      async saveConfig(config) {
        if (this.isBusy || this.dialogLoading) return;
        const next = config || editableConfig(this.definition, this.draft);
        (this.definition.fields || []).filter(f=>f.type === "number").forEach(f=>{ next[f.key]=Number(next[f.key]); });
        this.errors = validateConfig(this.definition, next, this.plugin.options || {});
        this.message = ""; this.successMessage = "";
        if (Object.keys(this.errors).length) {
          this.$nextTick(() => document.getElementById("ph-field-" + this.definition.id + "-" + Object.keys(this.errors)[0])?.focus());
          return;
        }
        this.busy = "save";
        try {
          this.plugin = await this.request("/config", { method: "POST", body: JSON.stringify({ config: next }) });
          this.draft = clone(this.plugin.config); this.draftInitialized = true;
          this.successMessage = "配置已保存";
          this.$emit("config-saved");
          if (!this.page) this.dialog = "";
        } catch (error) { this.message = error.message; }
        finally { this.busy = ""; }
      },
      async toggleEnabled() {
        const next = editableConfig(this.definition, this.plugin.config);
        next[this.definition.toggle_field] = !next[this.definition.toggle_field];
        await this.saveConfig(next);
      },
      chooseAction(action) {
        if (this.actionDisabled(action)) return;
        if (action.danger) { this.pendingAction = action; this.message = ""; }
        else this.runAction(action);
      },
      async runAction(action, confirmed = false) {
        if (this.actionDisabled(action)) return;
        this.pendingAction = null; this.busy = action.id; this.message = ""; this.successMessage = "";
        try {
          const data = await this.request("/actions/" + encodeURIComponent(action.id), { method: "POST", body: JSON.stringify({ confirmed }) });
          this.plugin = data.plugin || { ...this.plugin, running: true }; this.successMessage = data.task_id ? "任务已提交" : ""; if(data.task_id) this.poll();
          if (this.dialog === "records") await this.loadRecords();
        } catch (error) { this.message = error.message; }
        finally { this.busy = ""; if (!this.dialog) this.dialog = "details"; }
      },
      async loadRecords() {
        if (this.recordsLoading) return;
        this.recordsLoading = true; this.recordsError = "";
        try {
          const payload = await this.requestJson("/api/plugins/registry/tasks?plugin_id=" + encodeURIComponent(this.definition.id), { timeoutMs: 15000, strictCode: true });
          if (payload?.code !== 200) throw new Error(payload?.msg || "读取运行记录失败");
          this.records = payload.data.tasks || [];
        } catch (error) { this.recordsError = error.message; }
        finally { this.recordsLoading = false; }
      },
      recordStatus(status) { return ({ queued: "排队中", running: "运行中", success: "完成", failed: "失败", interrupted: "已中断" })[status] || status; },
      recordTime(time) { const date = new Date(time); return Number.isNaN(date.valueOf()) ? time : date.toLocaleString("zh-CN", { hour12: false }); },
    },
    template: `<article v-if="!page" class="plugin-card ph-card" :data-plugin-id="definition.id" role="button" tabindex="0" @click="$emit('open', { id: definition.id, name: definition.name })" @keydown.enter.prevent="$emit('open', { id: definition.id, name: definition.name })" @keydown.space.prevent="$emit('open', { id: definition.id, name: definition.name })"><div class="plugin-card-banner"><header class="ph-card-head"><h3>{{ definition.name }}</h3><span class="ph-status" :class="{ enabled: plugin.state.enabled, busy: isBusy }">{{ stateLabel }}</span></header><div class="plugin-card-overview"><p class="ph-description">{{ definition.description }}</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon :name="definition.icon"></plugin-icon></span></div>
      </div><div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div></article>
      <plugin-workspace v-else class="ph-plugin-page" :data-plugin-page="definition.id" :description="definition.description" :status="stateLabel" :tabs="workspaceTabs" :tab="dialog" :busy="busy==='save'" :save-visible="dialog==='config'" :save-disabled="isBusy || dialogLoading" @update:tab="openDialog" @close="closeDialog" @save="saveConfig()">
        <template #status-action><button v-if="definition.toggle_field && dialog!=='config'" class="ph-switch" :class="{active:plugin.state.enabled}" type="button" role="switch" :aria-label="'启用'+definition.name" :aria-checked="plugin.state.enabled" :disabled="isBusy" @click="toggleEnabled"><i></i></button></template>
        <template #actions><button v-for="action in definition.actions" :key="action.id" type="button" class="ph-button" :class="{ 'ph-primary': !action.danger, 'ph-danger-text': action.danger }" :disabled="actionDisabled(action)" @click="chooseAction(action)"><plugin-icon :name="action.icon"></plugin-icon>{{ busy === action.id ? '运行中' : action.label }}</button></template>
        <p v-if="message" class="ph-error" role="alert">{{ message }}</p><p v-if="successMessage" class="ph-saved" role="status">{{ successMessage }}</p>
        <p v-if="dialogLoading" class="ph-hint" role="status">读取配置中</p>
        <div v-show="dialog==='config'"><plugin-config-form v-if="hasEditable && draftInitialized" :definition="definition" :draft="draft" :options="plugin.options || {}" :errors="errors" :secrets="plugin.secrets || {}" :busy="!!busy || dialogLoading" @submit="saveConfig()"></plugin-config-form></div>
        <template v-if="dialog==='details'"><dl class="ph-meta"><div><dt>版本</dt><dd>{{ definition.version }}</dd></div><div><dt>状态</dt><dd>{{ stateLabel }}</dd></div><div v-for="field in (definition.fields || []).filter(field => field.read_only)" :key="field.key" :class="{ 'ph-meta-wide': field.type === 'path' || field.type === 'url' }"><dt>{{ field.label }}</dt><dd>{{ plugin.config[field.key] || '未配置' }}</dd></div></dl><p v-if="plugin.state.detail" class="ph-hint">{{ plugin.state.detail }}</p><plugin-result :result="result" :fields="definition.result_fields"></plugin-result></template>
        <plugin-jobs v-if="dialog==='records'" :plugin-id="definition.id" :request-json="requestJson"></plugin-jobs><plugin-logs v-if="dialog==='logs'" :plugin-id="definition.id" :request-json="requestJson"></plugin-logs>
      </plugin-workspace>
      <plugin-dialog v-if="pendingAction" :title="pendingAction.label" compact @close="pendingAction = null"><p class="ph-confirm-text">{{ pendingAction.confirmation }}</p><template #footer><span></span><div class="ph-footer-actions"><button class="ph-button" type="button" @click="pendingAction = null">取消</button><button class="ph-button ph-primary" type="button" @click="runAction(pendingAction, true)">确认{{ pendingAction.label }}</button></div></template></plugin-dialog>
    `,
  };

  const Grid = {
    components: { PluginHostCard: Card },
    props: { requestJson: Function, ready: { type: Boolean, default: true }, activeId: String },
    emits: ["config-saved", "open", "close"],
    data() { return { plugins: [], loading: false, error: "", generation: 0 }; },
    watch: { ready: { immediate: true, handler(value) { this.generation++; if (value) this.load(); else this.plugins = []; } } },
    methods: {
      async load() {
        if (!this.ready) return;
        const generation = ++this.generation;
        this.loading = true; this.error = "";
        try {
          const payload = await this.requestJson("/api/plugins/v1", { timeoutMs: 15000, strictCode: true });
          if (generation !== this.generation) return;
          if (payload?.code !== 200 || payload.data?.api_version !== "1") throw new Error(payload?.msg || "插件接口版本不匹配");
          this.plugins = (payload.data.plugins || []).filter(plugin => !plugin.definition.legacy_ui);
        } catch (error) { if (generation === this.generation) this.error = error.message; }
        finally { if (generation === this.generation) this.loading = false; }
      },
    },
    template: `<div class="ph-grid"><article v-if="loading && !plugins.length" class="plugin-card ph-empty" role="status">读取插件中</article><article v-if="error" class="plugin-card ph-load-error"><p class="ph-error" role="alert">{{ error }}</p><button class="ph-button" type="button" @click="load">重试</button></article><template v-for="plugin in plugins" :key="plugin.definition.id"><plugin-host-card v-if="!activeId || activeId === plugin.definition.id" :page="activeId === plugin.definition.id" :initial="plugin" :request-json="requestJson" @open="$emit('open', $event)" @close="$emit('close')" @config-saved="$emit('config-saved')"></plugin-host-card></template><p v-if="activeId && !loading && !plugins.some(plugin => plugin.definition.id === activeId)" class="ph-empty">插件不存在或尚未加载</p></div>`,
  };

  window.FlowpanPluginFramework = { Icon, Grid, Card, Dialog, Workspace, ResultView, ConfigForm, validateConfig, cronValid, editableConfig };
})();
