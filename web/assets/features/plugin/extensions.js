(function () {
  "use strict";
  const { Dialog, Icon } = window.FlowpanPluginFramework;
  const status = (value) => ({ queued: "排队中", running: "运行中", cancelling: "取消中", cancelled: "已取消", attention: "待核验", failed: "失败", success: "完成" })[value] || value;
  const active = (job) => ["queued", "running", "cancelling"].includes(job.status);
  const Jobs = {
    components: { PluginIcon: Icon, PluginDialog: Dialog },
    props: { requestJson: Function, pluginId: String },
    data() { return { jobs: [], total: 0, offset: 0, loading: false, error: "", pending: null, expanded: "", operating: "", generation: 0, timer: null }; },
    watch: { pluginId() { this.offset = 0; this.expanded = ""; this.load(); } },
    mounted() { this.load(); },
    beforeUnmount() { this.generation++; clearTimeout(this.timer); },
    methods: {
      status, active,
      time(value, full = false) {
        const date = new Date(value);
        if (!value || !Number.isFinite(date.getTime())) return "—";
        return date.toLocaleString("zh-CN", full ? { hour12: false } : { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
      },
      duration(job) {
        const elapsed = new Date(job.finished_at) - new Date(job.started_at);
        if (!job.finished_at || !Number.isFinite(elapsed) || elapsed < 0) return "";
        const seconds = Math.max(1, Math.round(elapsed / 1000));
        return seconds < 60 ? seconds + "秒" : Math.floor(seconds / 60) + "分" + (seconds % 60 ? seconds % 60 + "秒" : "");
      },
      percent(job) {
        const value = Number(job.progress?.percent);
        return Number.isFinite(value) && (job.progress?.total > 0 || value > 0) ? Math.round(Math.max(0, Math.min(100, value))) : null;
      },
      async load() {
        clearTimeout(this.timer); const generation = ++this.generation; this.loading = true;
        try {
          const p = await this.requestJson("/api/plugins/v1/tasks?limit=20&offset=" + this.offset + "&plugin_id=" + encodeURIComponent(this.pluginId || ""));
          if (generation !== this.generation) return;
          if (p.code !== 200) throw new Error(p.msg || "读取失败");
          this.jobs = p.data.items; this.total = p.data.total; this.error = "";
          if (this.offset && this.offset >= this.total) { this.offset = Math.max(0, Math.ceil(this.total / 20) * 20 - 20); return this.load(); }
        } catch (e) { if (generation === this.generation) this.error = e.message; }
        finally { if (generation === this.generation) { this.loading = false; if (this.jobs.some(active)) this.timer = setTimeout(() => this.load(), 2000); } }
      },
      async operate(job, op) {
        if (this.operating) return; this.operating = job.id;
        try {
          const p = await this.requestJson("/api/plugins/v1/tasks/" + job.id + "/" + op, { method: "POST", body: "{}" });
          if (p.code !== 200) throw new Error(p.msg || "操作失败"); this.pending = null; await this.load();
        } catch (e) { this.error = e.message; } finally { this.operating = ""; }
      },
      async clear() {
        try { const p = await this.requestJson("/api/plugins/v1/tasks/clear?plugin_id=" + encodeURIComponent(this.pluginId || ""), { method: "POST", body: "{}" }); if (p.code !== 200) throw new Error(p.msg); this.offset = 0; this.pending = null; await this.load(); } catch (e) { this.error = e.message; }
      },
      page(delta) { this.offset = Math.max(0, this.offset + delta * 20); this.load(); },
    },
    template: `<section class="px-jobs" :aria-busy="loading">
      <div class="px-jobs-toolbar"><span class="px-job-count">{{ total }} 条记录</span><div class="px-actions"><button class="px-job-action" type="button" :disabled="!total || loading || !!operating" @click="pending={op:'clear'}"><plugin-icon name="trash"/>清理记录</button><button class="px-job-action px-job-icon" aria-label="刷新运行记录" title="刷新运行记录" type="button" :disabled="loading" @click="load"><plugin-icon name="refresh" /></button></div></div>
      <p v-if="error" class="ph-error" role="alert">{{ error }}</p>
      <p v-if="!jobs.length" class="ph-empty">{{ loading ? '读取中' : '暂无运行记录' }}</p>
      <ul v-else class="px-job-list" aria-label="运行记录">
        <li v-for="job in jobs" :key="job.id" class="px-job" :data-status="job.status">
          <div class="px-job-main"><div class="px-job-heading"><span class="px-job-status" :data-status="job.status"><i aria-hidden="true"></i>{{ status(job.status) }}</span><strong>{{ job.label }}</strong><small v-if="job.attempt>1" class="px-job-attempt">第 {{ job.attempt }} 次</small></div>
            <p v-if="job.message" class="px-job-message">{{ job.message }}</p>
            <div v-if="active(job) && percent(job)!==null" class="px-job-progress"><progress :value="percent(job)" max="100" aria-label="任务进度"></progress><span>{{ percent(job) }}%</span></div>
          </div>
          <div class="px-job-side"><div class="px-job-time"><time :datetime="job.started_at" :title="time(job.started_at,true)">{{ time(job.started_at) }}</time><span v-if="duration(job)"> · {{ duration(job) }}</span></div><div class="px-job-actions">
            <button v-if="active(job) && (job.status === 'queued' || job.cancellable)" class="px-job-action" type="button" :disabled="!!operating || job.status==='cancelling'" @click="operate(job,'cancel')"><plugin-icon name="close"/>取消</button>
            <button v-if="['failed','cancelled','attention'].includes(job.status)" class="px-job-action" type="button" :disabled="!!operating" @click="pending={job,op:'retry'}"><plugin-icon name="refresh"/>重试</button>
            <button class="px-job-action px-job-icon" type="button" aria-label="记录详情" title="记录详情" :aria-expanded="expanded===job.id" @click="expanded=expanded===job.id?'':job.id"><plugin-icon name="list"/></button>
            <button v-if="!active(job)" class="px-job-action px-job-icon px-job-delete" type="button" aria-label="删除记录" title="删除记录" :disabled="!!operating" @click="operate(job,'delete')"><plugin-icon name="trash"/></button>
          </div></div>
          <div v-if="expanded===job.id" class="px-job-detail"><dl><div><dt>开始时间</dt><dd>{{ time(job.started_at,true) }}</dd></div><div v-if="job.finished_at"><dt>结束时间</dt><dd>{{ time(job.finished_at,true) }}</dd></div><div><dt>任务 ID</dt><dd>{{ job.id }}</dd></div><div v-if="job.parent_id"><dt>原任务 ID</dt><dd>{{ job.parent_id }}</dd></div></dl><p v-if="job.message">{{ job.message }}</p></div>
        </li>
      </ul>
      <div v-if="total>20" class="px-jobs-pagination"><button class="px-job-action" type="button" :disabled="offset===0 || loading" @click="page(-1)">上一页</button><span>{{ offset+1 }}–{{ Math.min(offset+20,total) }} / {{ total }}</span><button class="px-job-action" type="button" :disabled="offset+20>=total || loading" @click="page(1)">下一页</button></div>
      <plugin-dialog v-if="pending" compact title="确认操作" @close="pending=null"><p>{{ pending.op==='retry' ? '使用原输入和账号范围重新执行；结果待核验的任务请先检查目标。' : '清理已结束的任务记录？' }}</p><template #footer><span></span><div class="px-actions"><button class="ph-button" type="button" @click="pending=null">取消</button><button class="ph-button ph-primary" type="button" :disabled="!!operating" @click="pending.op==='clear' ? clear() : operate(pending.job,'retry')">确认</button></div></template></plugin-dialog>
    </section>`,
  };
  const Logs = {
    components: { PluginIcon: Icon }, props: { requestJson: Function, pluginId: String },
    data() { return { items: [], error: "", generation: 0 }; },
    mounted() { this.load(); }, beforeUnmount() { this.generation++; },
    methods: { async load() { const generation = ++this.generation; try { const p = await this.requestJson("/api/plugins/v1/" + encodeURIComponent(this.pluginId) + "/logs"); if (generation !== this.generation) return; if (p.code !== 200) throw new Error(p.msg); this.items = p.data.items; this.error = ""; } catch(e) { if (generation === this.generation) this.error = e.message; } } },
    template: `<section class="px-logs"><div class="px-toolbar"><h3>日志 <small>{{ items.length }}</small></h3><button class="ph-button ph-icon-button" type="button" aria-label="刷新插件日志" @click="load"><plugin-icon name="refresh"/></button></div><p v-if="error" class="ph-error" role="alert">{{ error }}</p><p v-if="!items.length" class="ph-empty">暂无日志</p><ol class="ph-record-list"><li v-for="item in items" :key="item.id"><small>{{ new Date(item.time).toLocaleString() }}</small><p>{{ item.message }}</p></li></ol></section>`,
  };
  const Market = {
    components: { PluginDialog: Dialog, PluginIcon: Icon }, props: { requestJson: Function }, emits: ["changed"],
    data() { return { open: false, tab: "catalog", sources: [], catalog: [], installations: [], url: "", error: "", busy: "", pending: null, scope: { accounts: [], directories: "" }, accountOptions: [] }; },
    methods: {
      async editScope(item) { this.error=""; try { const p=await this.api("/"+item.plugin_id+"/grants"); this.scope={accounts:p.scope.accounts || [],directories:(p.scope.directories || []).join(String.fromCharCode(10))}; this.accountOptions=p.accounts; this.pending={op:"grants",item}; } catch(e) { this.error=e.message; } },
      installed(id) { return this.installations.find((i) => i.plugin_id === id); },
      async api(suffix, body) { const p = await this.requestJson("/api/plugins/v1/market" + suffix, body === undefined ? {} : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), timeoutMs: 180000 }); if (p.code !== 200) throw new Error(p.msg || "操作失败"); return p.data; },
      async load() { try { const p = await this.api(""); this.sources = p.sources; this.catalog = p.catalog; this.installations = p.installations; } catch (e) { this.error = e.message; } },
      async show() { this.open = true; this.error = ""; await this.load(); },
      async act(op, item) {
        if (this.busy) return; this.busy = op; this.error = "";
        try {
          if (op === "source") { if (!/^https:\/\/(github\.com|raw\.githubusercontent\.com)\//.test(this.url)) throw new Error("请输入 GitHub 插件源地址"); await this.api("/sources", { url: this.url }); this.url = ""; }
          else if (op === "refresh") await this.api("/sources/" + item.id + "/refresh", {});
          else if (op === "source-toggle") await this.api("/sources/" + item.id + "/enabled", { enabled: !item.enabled });
          else if (op === "install") await this.api("/install", { source_id: item.source.id, plugin_id: item.manifest.id });
          else if (op === "enabled") await this.api("/" + item.plugin_id + "/enabled", { enabled: !item.enabled });
          else if (op === "grants") await this.api("/" + item.plugin_id + "/grants", { accounts: this.scope.accounts, directories: this.scope.directories.split("\n").map(v => v.trim()).filter(Boolean) });
          else await this.api("/" + item.plugin_id + "/" + op, {});
          this.pending = null; await this.load(); this.$emit("changed");
        } catch (e) { this.error = e.message; } finally { this.busy = ""; }
      },
    },
    template: `<button class="ph-button" type="button" @click="show"><plugin-icon name="settings" />插件管理</button><plugin-dialog v-if="open" title="插件管理" wide @close="open=false"><nav class="ph-tabs"><button :class="{active:tab==='catalog'}" @click="tab='catalog'">插件市场</button><button :class="{active:tab==='sources'}" @click="tab='sources'">插件源</button><button :class="{active:tab==='installed'}" @click="tab='installed'">已安装</button></nav><p v-if="error" class="ph-error" role="alert">{{ error }}</p><p v-if="busy" role="status" class="ph-hint">处理中</p><template v-if="tab==='sources'"><form novalidate class="px-source-form" @submit.prevent="act('source')"><input class="ph-input" v-model="url" aria-label="插件源 GitHub 地址" placeholder="GitHub 插件源地址"/><button class="ph-button ph-primary" :disabled="!!busy">添加</button></form><ul class="ph-record-list"><li v-for="source in sources" :key="source.id"><strong>{{ source.url }}</strong><p v-if="source.last_error" class="ph-error">{{ source.last_error }}</p><div class="px-actions"><button class="ph-button" :disabled="!!busy" @click="act('refresh',source)">刷新</button><button v-if="source.kind!=='builtin'" class="ph-button" :disabled="!!busy" @click="act('source-toggle',source)">{{ source.enabled?'停用':'启用' }}</button></div></li></ul></template><ul v-else-if="tab==='catalog'" class="ph-record-list"><li v-for="item in catalog" :key="item.source.id+':'+item.manifest.id"><div><strong>{{ item.manifest.name }}</strong><small>{{ item.manifest.version }}</small></div><p>{{ item.manifest.description }}</p><span v-if="item.source.kind === 'builtin'" class="ph-hint">内置插件</span><button v-else class="ph-button" :disabled="!!busy" @click="pending={op:'install',item}">{{ installed(item.manifest.id)?.state === 'installed' ? '更新 / 重装':'安装' }}</button></li></ul><ul v-else class="ph-record-list"><li v-if="!installations.some(i=>i.manifest.runtime.kind==='wasm')" class="ph-empty">暂无外部插件</li><li v-for="item in installations.filter(i=>i.manifest.runtime.kind==='wasm')" :key="item.plugin_id"><div><strong>{{ item.manifest.name }}</strong><small>{{ item.version }} · {{ item.enabled?'已启用':'已停用' }}</small></div><div class="px-actions"><button class="ph-button" :disabled="!!busy" @click="act('enabled',item)">{{ item.enabled?'停用':'启用' }}</button><button class="ph-button" @click="editScope(item)">授权范围</button><button class="ph-button" @click="pending={op:'rollback',item}">回退</button><button class="ph-button" @click="pending={op:'uninstall',item}">卸载</button></div></li></ul><plugin-dialog v-if="pending" compact :title="pending.op==='grants'?'授权范围':'确认操作'" @close="pending=null"><template v-if="pending.op==='grants'"><div class="ph-options" role="group" aria-label="授权账号"><label v-for="account in accountOptions" :key="account.value" class="ph-option" :class="{active:scope.accounts.includes(account.value)}"><input type="checkbox" v-model="scope.accounts" :value="account.value"/>{{ account.label }}</label></div><label>目录范围<textarea class="ph-input" v-model="scope.directories" placeholder="每行一个完整目录"></textarea></label></template><template v-else-if="pending.op==='install'"><p>安装 {{ pending.item.manifest.name }} {{ pending.item.manifest.version }}？</p><p class="ph-hint">{{ (pending.item.manifest.permissions || []).join(' · ') }}</p></template><p v-else>{{ pending.op==='rollback'?'恢复上一个版本及其配置、私有数据？':'卸载插件并保留配置、私有数据？' }}</p><template #footer><span></span><div class="px-actions"><button class="ph-button" @click="pending=null">取消</button><button class="ph-button ph-primary" :disabled="!!busy" @click="act(pending.op,pending.item)">确认</button></div></template></plugin-dialog></plugin-dialog>`,
  };
  const Contributions = {
    components: { PluginDialog: Dialog, PluginIcon: Icon },
    props: { requestJson: Function, point: String, context: Object },
    data() { return { items: [], pending: null, error: "", message: "" }; },
    mounted() { this.load(); },
    methods: {
      async load() { try { const p = await this.requestJson("/api/plugins/v1/contributions"); if (p.code === 200) this.items = p.data.items.filter(item => item.point === this.point); } catch (e) { this.error = e.message; } },
      async run(item, confirmed = false) {
        if (item.danger && !confirmed) { this.pending = item; return; }
        try { const p = await this.requestJson("/api/plugins/v1/" + encodeURIComponent(item.plugin_id) + "/actions/" + encodeURIComponent(item.action), { method: "POST", body: JSON.stringify({ input: this.context || {}, confirmed }) }); if (p.code !== 200) throw new Error(p.msg); this.message = "任务已提交"; this.pending = null; } catch (e) { this.error = e.message; }
      },
    },
    computed: { visibleItems() { const kind = (this.context?.is_dir || ["dir", "directory"].includes(this.context?.type)) ? "directory" : "file"; return this.items.filter(item => !item.file_types?.length || item.file_types.includes(kind)); } },
    template: `<div v-if="visibleItems.length" class="px-contributions" :class="'px-contributions-'+point"><button v-for="item in visibleItems" :key="item.plugin_id+item.action" class="ph-button" type="button" :disabled="item.running" @click="run(item)"><plugin-icon name="settings"/><span>{{ item.label }}<small v-if="point==='dashboard'">{{ item.message || item.plugin_name }}</small></span></button><p v-if="error" class="ph-error" role="alert">{{ error }}</p><p v-if="message" class="ph-hint" role="status">{{ message }}</p><plugin-dialog v-if="pending" compact :title="pending.label" @close="pending=null"><p>{{ pending.confirmation }}</p><template #footer><span></span><div class="px-actions"><button class="ph-button" @click="pending=null">取消</button><button class="ph-button ph-primary" @click="run(pending,true)">确认</button></div></template></plugin-dialog></div>`,
  };
  // Old special editors keep their result shapes while execution lives on the host.
  async function backgroundRequest(request, url, options, isVisible = () => true) {
    const map = { "/api/plugins/115/recycle/clean": ["115-recycle", "run"], "/api/plugins/115/folder-clean": ["115-folder-clean", "run"], "/api/plugins/orphan/scan": ["local-orphan", "scan"], "/api/plugins/orphan/delete": ["local-orphan", "delete"], "/api/plugins/re0/checkin": ["re0", "checkin"] };
    const target = map[url]; if (!target || String(options?.method || "GET").toUpperCase() !== "POST") return null;
    const input = typeof options.body === "string" ? JSON.parse(options.body || "{}") : (options.body || {});
    const p = await request("/api/plugins/v1/" + target[0] + "/actions/" + target[1], { ...options, body: JSON.stringify({ confirmed: true, input }) });
    if (p.code !== 200 || !p.data?.task_id) return p;
    for (;;) {
      if (!isVisible(target[0])) return { code:200, msg:"任务已提交，请在运行记录查看", data:{ task_id:p.data.task_id, background:true } };
      const res = await request("/api/plugins/v1/tasks/" + p.data.task_id, {});
      if (res.code !== 200) return res;
      const job = res.data;
      if (!active(job)) return { code: job.status === "success" ? 200 : 400, msg: job.message, data: job.result?.data || {} };
      await new Promise(resolve => setTimeout(resolve, 1200));
    }
  }
  window.FlowpanPluginExtensions = { Jobs, Logs, Market, Contributions, backgroundRequest };
})();
