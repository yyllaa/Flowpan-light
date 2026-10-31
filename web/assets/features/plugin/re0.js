(function () {
  window.FlowpanRE0Plugin = {
    props: { requestJson: { type: Function, required: true }, page: Boolean },
    emits: ["open", "close"],
    watch: { page(value) { if (!value) this.open = false; } },
    data() {
      return { config: { enabled: false, scheduled: false, cron: "0 0 8 * * *", method: "daily", authorized: false }, open: false, busy: false, saving: false, tab: "config", snapshot: null, failed: false, message: "", account: null, resources: [], mediaType: "movie", tmdbID: "", unlocked: {}, confirmSlug: "" };
    },
    async mounted() {
      await this.run(async () => {
        this.config = await this.request("config");
        const query = new URLSearchParams(location.search);
        if (!this.page && query.get("code") && query.get("state")) {
          this.config = await this.request("auth", { code: query.get("code"), state: query.get("state") });
          query.delete("code"); query.delete("state");
          history.replaceState(null, "", location.pathname + (query.size ? "?" + query : ""));
          this.message = "授权成功";
          this.open = true; this.$emit("open");
        }
      });
    },
    methods: {
      async refresh() { this.config = await this.request("config"); },
      async request(action, body) {
        const result = await this.requestJson("/api/plugins/re0/" + action, { strictCode: true, timeoutMs: 95000, method: body === undefined ? "GET" : "POST", headers: { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });
        return result.data;
      },
      async run(work) {
        if (this.busy) return;
        this.busy = true; this.message = ""; this.failed = false;
        try { await work(); } catch (error) { this.message = error.message; this.failed = true; }
        finally { this.busy = false; }
      },
      save() { if(this.busy)return; this.saving=true; return this.run(async () => { this.config = await this.request("config", this.config); this.message = "配置已保存"; }).finally(()=>{this.saving=false;}); },
      async setTab(tab) { this.tab=tab; if(tab==='details'){try {const p=await this.requestJson('/api/plugins/v1/re0');if(p.code!==200)throw Error(p.msg);this.snapshot=p.data;}catch(e){this.message=e.message;this.failed=true;}} },
      authorize() {
        return this.run(async () => {
          const result = await this.request("auth-url", { redirect_uri: location.origin + "/plugin" });
          location.assign(result.url);
        });
      },
      me() { return this.run(async () => { this.account = await this.request("me", {}); this.message = "账号查询成功"; }); },
      checkin() { return this.run(async () => { const result = await this.request("checkin", {}); this.message = result.message || JSON.stringify(result); }).then(() => { this.open = true; }); },
      search() {
        return this.run(async () => {
          const result = await this.request("resources", { media_type: this.mediaType, tmdb_id: String(this.tmdbID).trim() });
          const items = Array.isArray(result) ? result : result.resources || result.data || [];
          if (!Array.isArray(items)) throw new Error("资源响应格式异常");
          this.resources = items.filter(item => item.pan_type === "115").sort((a, b) => Number(a.unlock_points || 0) - Number(b.unlock_points || 0));
          this.message = "找到 " + this.resources.length + " 个 115 资源";
        });
      },
      unlock() {
        const slug = this.confirmSlug;
        this.confirmSlug = "";
        return this.run(async () => { const result = await this.request("unlock", { slug }); this.unlocked[slug] = result; this.message = "解锁成功"; });
      },
      link(item) { return item.url || item.share_url || item.share_link || item.link || ""; },
      transfer(item) {
        return this.run(async () => {
          const link = this.link(item);
          if (!/^https?:\/\/(?:115\.com|115cdn\.com|anxia\.com)\//i.test(link)) throw new Error("解锁结果没有可转存的 115 分享链接");
          const result = await this.requestJson("/api/plugins/115/link-transfer/submit", { strictCode: true, timeoutMs: 610000, method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: link + (item.password || item.access_code ? " 提取码：" + (item.password || item.access_code) : ""), auto_organize: true }) });
          const data = result.data || {};
          const details = (data.tasks || []).filter(task => task.status === "failed").map(task => task.message).filter(Boolean);
          this.message = [data.success ? "转存成功 " + data.success : "", data.failed ? "转存失败 " + data.failed : "", data.skipped ? "跳过 " + data.skipped : "", data.organize_queued ? "整理已入队" : "", data.organize_error, ...details].filter(Boolean).join("；") || result.msg || "转存任务已处理";
        });
      },
    },
    template: `
      <article v-if="!page" class="plugin-card" role="button" tabindex="0" @click="$emit('open')" @keydown.enter.prevent="$emit('open')" @keydown.space.prevent="$emit('open')" data-plugin-id="re0">
        <div class="plugin-card-banner">
        <div class="plugin-card-titlebar"><strong>RE0</strong><div class="plugin-card-state"><em>{{ config.authorized ? (config.enabled ? '已启用' : '已停用') : '未授权' }}</em></div></div>
        <div class="plugin-card-overview"><p class="plugin-card-desc">资源查询、解锁转存与每日签到。</p><span class="plugin-card-emblem" aria-hidden="true"><plugin-icon name="sparkles"></plugin-icon></span></div>
        </div>
        <div class="plugin-catalog-foot"><span>进入插件</span><plugin-icon name="chevronRight"></plugin-icon></div>
      </article>
      <plugin-workspace v-if="page" data-plugin-page="re0" description="资源查询、解锁转存与每日签到。" :status="busy && !saving?'运行中':config.authorized?(config.enabled?'已启用':'已停用'):'未授权'" :tabs="[{id:'config',label:'配置'},{id:'resources',label:'资源'},{id:'details',label:'详情'},{id:'records',label:'运行记录'}]" :tab="tab" :busy="saving" :save-visible="tab==='config'" :save-disabled="busy" @update:tab="setTab" @close="$emit('close')" @save="save">
        <template #actions><button v-if="tab==='resources'" class="ph-button ph-primary" type="button" @click="search" :disabled="busy || !config.authorized || !config.enabled || !tmdbID"><plugin-icon name="search"/>查询资源</button><button v-else class="ph-button ph-primary" type="button" @click="checkin" :disabled="busy || !config.enabled || !config.authorized"><plugin-icon name="play"/>{{ busy?'运行中':'立即签到' }}</button></template>
        <p v-if="message" :class="failed?'ph-error':'ph-saved'" :role="failed?'alert':'status'">{{ message }}</p>
        <form v-show="tab==='config'" class="ph-workspace-form re0-body" novalidate @submit.prevent="save"><section class="re0-section">
              <div class="re0-section-head"><h3>账号授权</h3><label class="re0-check"><input type="checkbox" v-model="config.enabled">启用 RE0</label></div>
              <div class="re0-account-row"><span class="re0-status" :class="{ authorized: config.authorized }">{{ config.authorized ? '已授权' : '未授权' }}</span><div class="re0-actions"><button class="button primary" type="button" @click="authorize" :disabled="busy">{{ config.authorized ? '重新授权' : '授权登录' }}</button><button class="button" type="button" @click="me" :disabled="busy || !config.authorized">查账号</button></div></div>
              <pre v-if="account" class="re0-account-details">{{ JSON.stringify(account, null, 2) }}</pre>
            </section><section class="re0-section re0-schedule-section">
              <div class="re0-section-head"><h3>每日签到</h3><label class="re0-check"><input type="checkbox" v-model="config.scheduled">定时签到</label></div>
              <div class="re0-fields">
                <label class="re0-field"><span>签到模式</span><select class="input" v-model="config.method"><option value="daily">普通签到</option><option value="bet">赌狗签到（可能扣积分）</option></select></label>
                <label class="re0-field"><span>签到 Cron</span><input class="input" v-model="config.cron" aria-label="签到 Cron" placeholder="0 0 8 * * *" :disabled="!config.scheduled"></label>
              </div>
            </section></form>
        <div v-show="tab==='resources'" class="ph-workspace-resources"><section class="re0-section re0-resources-section">
              <div class="re0-section-head"><h3>资源查询</h3><span v-if="resources.length" class="re0-count">{{ resources.length }} 个资源</span></div>
              <div class="re0-search-row"><select class="input" v-model="mediaType" aria-label="媒体类型"><option value="movie">电影</option><option value="tv">剧集</option></select><input class="input" v-model="tmdbID" inputmode="numeric" aria-label="TMDB ID" placeholder="TMDB ID" @keyup.enter="!busy && config.authorized && config.enabled && tmdbID && search()"></div>
              <div v-if="resources.length" class="re0-resources">
                <div v-for="item in resources" :key="item.slug" class="re0-resource">
                  <div class="re0-resource-copy"><strong>{{ item.title || item.name || item.slug }}</strong><span>{{ (item.video_resolution || []).join(' / ') || item.resolution || '' }} · {{ item.share_size || item.size || '' }} · {{ item.unlock_points || 0 }} 积分</span><span v-if="unlocked[item.slug]" class="re0-resource-link">{{ link(unlocked[item.slug]) }}</span></div>
                  <button v-if="!unlocked[item.slug]" class="button" @click="confirmSlug = item.slug" :disabled="busy">解锁</button><button v-else class="button" @click="transfer(unlocked[item.slug])" :disabled="busy">转存并整理</button>
                </div>
              </div>
              <div v-if="confirmSlug" class="re0-confirm"><span>确认解锁该资源？将按资源标价扣除积分。</span><div class="re0-actions"><button class="button" @click="confirmSlug = ''">取消</button><button class="button primary" @click="unlock" :disabled="busy">确认解锁</button></div></div>
            </section></div>
        <template v-if="tab==='details'"><dl class="ph-meta"><div v-if="snapshot"><dt>版本</dt><dd>{{ snapshot.definition.version }}</dd></div><div><dt>账号授权</dt><dd>{{ config.authorized?'已授权':'未授权' }}</dd></div></dl><plugin-result :result="snapshot && snapshot.result"></plugin-result></template>
        <plugin-jobs v-if="tab==='records'" plugin-id="re0" :request-json="requestJson"></plugin-jobs>
      </plugin-workspace>`,
  };
})();
