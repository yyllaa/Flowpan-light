(function () {
  const { responseOK } = window.FlowpanPanelUtils;
  const defaults = () => ({
    enabled: false, pan_path: "/", mountpoint: "/mnt/cloud",
    chunk_bytes: 1048576, cache_bytes: 1073741824, disk_cache_bytes: 8589934592,
    disk_cache_disabled: false, media_cache_disabled: false, allow_other: false, writable: false,
  });

  window.FlowpanFusePanel = {
    navTemplate: `
      <button class="nav-item" :class="{ active: activeNav === 'fuse' }" type="button" @click="setActiveNav('fuse')">
        <span class="nav-main"><span class="nav-icon fuse"></span><span class="nav-label">挂载配置</span></span>
      </button>`,
    data() {
      return { fuseForm: defaults(), fuseOriginal: "", fuseInfo: null, fuseBusy: false, fuseLoaded: false, fuseMessage: "", fuseUploads: [], fuseHealth: null, fuseRecoveryBusy: false, fuseRecoveryMessage: "", fuseSyncBusy: false, fuseSyncMessage: "", fuseCache: null, fuseCacheLoading: false, fuseCacheMessage: "", fuseCacheTimer: null, fuseCacheEpoch: 0, fuseDetailsOpen: false, fuseCacheOpen: false, fuseRuntimeOpen: false, fuseUploadLoading: false, fuseDiscardTarget: null };
    },
    computed: {
      fuseDirty() { return this.fuseLoaded && JSON.stringify(this.fuseForm) !== this.fuseOriginal; },
      fuseCacheMiB: {
        get() { return this.fuseForm.cache_bytes / 1048576; },
        set(value) { this.fuseForm.cache_bytes = Math.round(Number(value) * 1048576); },
      },
      fuseDiskCacheGiB: {
        get() { return this.fuseForm.disk_cache_bytes / 1073741824; },
        set(value) { this.fuseForm.disk_cache_bytes = Math.round(Number(value) * 1073741824); },
      },
      fuseStatusLabel() {
        if (!this.fuseInfo) return "等待读取";
        if (this.fuseInfo.mounted) return "已挂载";
        if (!this.fuseInfo.supported) return "当前平台未挂载";
        if (this.fuseInfo.error) return "挂载失败";
        return "未挂载";
      },
    },
    methods: {
      async openFuseDetails(kind) {
        if (kind === "cache") { this.fuseRuntimeOpen = false; this.fuseCacheOpen = true; void this.loadFuseCache(); }
        else { this.fuseCacheOpen = false; this.stopFuseCachePolling(); this.fuseRuntimeOpen = true; void this.loadFuseUploads(); }
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.fuse-dialog')?.focus();
      },
      closeFuseDetails(kind) {
        if (kind === "discard") {
          if (this.fuseRecoveryBusy) return;
          this.fuseDiscardTarget = null;
          this.syncFuseCachePolling();
          if (this.$nextTick) this.$nextTick(() => document.querySelector('.fuse-runtime-card')?.focus());
          return;
        }
        if (this.fuseDiscardTarget) return;
        if (kind === "cache") { this.fuseCacheOpen = false; this.stopFuseCachePolling(); }
        else { this.fuseRuntimeOpen = false; this.stopFuseCachePolling(); }
        if (this.$nextTick) this.$nextTick(() => document.querySelector('[data-fuse-detail="' + kind + '"]')?.focus());
      },
      handleFuseDialogKey(event, kind) {
        if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); this.closeFuseDetails(kind); return; }
        if (event.key !== "Tab") return;
        const dialog = event.currentTarget.querySelector('.fuse-dialog, .fuse-discard-dialog');
        const controls = [...dialog.querySelectorAll('button:not(:disabled), summary, input:not(:disabled), select:not(:disabled), [tabindex="0"]')].filter(el => el.getClientRects().length);
        const first = controls[0], last = controls[controls.length - 1];
        if (!first) { event.preventDefault(); dialog.focus(); }
        else if (event.shiftKey && (document.activeElement === first || document.activeElement === dialog)) { event.preventDefault(); last.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
      },
      fuseUploadPhase(phase) { return ({ writing: "写入中", prepared: "待上传", uploading: "待恢复", failed: "上传失败", uploaded: "待确认", verify: "待核验", invalid: "记录异常" })[phase] || phase; },
      fuseCacheBytes(value) {
        const n = Number(value) || 0;
        if (n < 1024) return n + " B";
        const unit = n >= 1073741824 ? [1073741824, "GiB"] : n >= 1048576 ? [1048576, "MiB"] : [1024, "KiB"];
        return (n / unit[0]).toFixed(1) + " " + unit[1];
      },
      fuseCacheRate(value) { return (Number(value) || 0).toFixed(1) + "%"; },
      fuseCacheCanPoll() {
        return !this.fuseDiscardTarget && (this.fuseCacheOpen || this.fuseRuntimeOpen) && this.activeNav === "fuse" && !!this.auth?.authenticated && typeof document !== "undefined" && !document.hidden && typeof window.setTimeout === "function";
      },
      stopFuseCachePolling() {
        if (typeof window.clearTimeout === "function") window.clearTimeout(this.fuseCacheTimer);
        this.fuseCacheTimer = null;
        this.fuseCacheEpoch++;
      },
      syncFuseCachePolling() {
        if (typeof window.clearTimeout === "function") window.clearTimeout(this.fuseCacheTimer);
        this.fuseCacheTimer = null;
        if (this.fuseCacheCanPoll()) this.fuseCacheTimer = window.setTimeout(() => { this.fuseCacheTimer = null; if (this.fuseCacheCanPoll()) { if (this.fuseCacheOpen) void this.loadFuseCache(); else void this.loadFuseUploads(); } }, 3000);
      },
      async loadFuseCache() {
        if (this.fuseCacheLoading) return;
        const epoch = this.fuseCacheEpoch;
        this.fuseCacheLoading = true;
        try {
          const payload = await this.requestJSON("/api/fuse/cache", { timeoutMs: 10000 });
          const data = responseOK(payload, "读取媒体缓存失败");
          if (epoch === this.fuseCacheEpoch) { this.fuseCache = data; this.fuseCacheMessage = ""; }
        } catch (error) {
          if (epoch === this.fuseCacheEpoch) this.fuseCacheMessage = error.message || "读取媒体缓存失败";
        } finally { this.fuseCacheLoading = false; this.syncFuseCachePolling(); }
      },
      applyFuseSettings(data, preserveDraft = false) {
        this.fuseInfo = data;
        const config = { ...defaults(), ...data.config };
        if (!preserveDraft || !this.fuseLoaded) this.fuseForm = config;
        this.fuseOriginal = JSON.stringify(config);
        this.fuseLoaded = true;
      },
      async loadFuseConfig() {
        if (this.fuseBusy || this.fuseRecoveryBusy) return;
        this.fuseBusy = true;
        this.fuseMessage = "";
        try {
          const payload = await this.requestJSON("/api/config/fuse", { timeoutMs: 10000 });
          this.applyFuseSettings(responseOK(payload, "读取挂载配置失败"), this.fuseDirty);
          await this.loadFuseUploads();
        } catch (error) {
          this.fuseMessage = error.message || "读取挂载配置失败";
        } finally { this.fuseBusy = false; if (this.fuseCacheOpen && this.fuseCacheCanPoll()) void this.loadFuseCache(); }
      },
      async saveFuseConfig() {
        if (this.fuseBusy || this.fuseSyncBusy || this.fuseRecoveryBusy || !this.fuseLoaded) return;
        this.fuseMessage = "";
        const config = this.fuseForm;
        if (!String(config.pan_path || "").trim().startsWith("/") || !String(config.mountpoint || "").trim()) {
          this.fuseMessage = "FUSE 需要绝对网盘路径和绝对挂载路径";
          return;
        }
        const chunk = Number(config.chunk_bytes), memory = Number(config.cache_bytes), disk = Number(config.disk_cache_bytes);
        if (!Number.isFinite(chunk) || chunk < 65536 || chunk > 8388608 || !Number.isFinite(memory) || memory < chunk || memory > 1073741824 || memory % 65536 !== 0) {
          this.fuseMessage = "FUSE 缓存参数超出范围";
          return;
        }
        if (!Number.isFinite(disk) || disk < 1073741824 || disk > 68719476736 || disk % 1073741824 !== 0) {
          this.fuseMessage = "FUSE 硬盘缓存参数超出范围";
          return;
        }
        this.fuseBusy = true;
        try {
          const payload = await this.requestJSON("/api/config/fuse", {
            method: "POST", headers: { "Content-Type": "application/json" },
            body: JSON.stringify(this.fuseForm), timeoutMs: 660000,
          });
          this.applyFuseSettings(responseOK(payload, "保存挂载配置失败"));
          await this.loadFuseUploads();
          this.showNotice(payload.msg, "success");
        } catch (error) {
          this.fuseMessage = error.message || "保存挂载配置失败";
        } finally { this.fuseBusy = false; }
      },
      async loadFuseUploads() {
        if (this.fuseUploadLoading) return false;
        this.fuseUploadLoading = true;
        this.fuseRecoveryMessage = "";
        try {
          const payload = await this.requestJSON("/api/fuse/uploads", { timeoutMs: 10000 });
          const data = responseOK(payload, "读取暂存记录失败");
          this.fuseUploads = data.uploads || [];
          this.fuseHealth = data.health;
          return true;
        } catch (error) {
          this.fuseRecoveryMessage = error.message || "读取暂存记录失败";
          return false;
        } finally { this.fuseUploadLoading = false; this.syncFuseCachePolling(); }
      },
      async recoverFuseUpload(item, action) {
        if (this.fuseRecoveryBusy || this.fuseBusy || this.fuseSyncBusy || this.fuseDiscardTarget) return;
        if (action === "discard") {
          this.fuseDiscardTarget = { id: item.id, name: item.name, path: item.path };
          this.fuseRecoveryMessage = "";
          this.stopFuseCachePolling();
          if (this.$nextTick) await this.$nextTick();
          if (typeof document !== "undefined") document.querySelector('.fuse-discard-dialog')?.focus();
          return;
        }
        if (action === "resume") await this.submitFuseUpload(item, action);
      },
      async confirmFuseDiscard() {
        if (!this.fuseDiscardTarget) return;
        if (await this.submitFuseUpload(this.fuseDiscardTarget, "discard")) this.closeFuseDetails("discard");
      },
      async submitFuseUpload(item, action) {
        if (this.fuseRecoveryBusy || this.fuseBusy || this.fuseSyncBusy) return false;
        this.fuseRecoveryBusy = true;
        this.fuseRecoveryMessage = "";
        try {
          const payload = await this.requestJSON("/api/fuse/uploads", {
            method: "POST", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id: item.id, action }), timeoutMs: 600000,
          });
          responseOK(payload, "暂存操作失败");
          await this.loadFuseUploads();
          this.showNotice(payload.msg, "success");
          return true;
        } catch (error) { this.fuseRecoveryMessage = error.message || "暂存操作失败"; return false; }
        finally { this.fuseRecoveryBusy = false; }
      },
      async syncFuse(mode) {
        if (this.fuseSyncBusy || this.fuseBusy || this.fuseRecoveryBusy || this.fuseDirty) return;
        this.fuseSyncBusy = true;
        this.fuseSyncMessage = "";
        try {
          const payload = await this.requestJSON("/api/fuse/sync", {
            method: "POST", headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ mode }), timeoutMs: 1860000,
          });
          responseOK(payload, "FUSE 同步失败");
          await this.loadFuseConfig();
          this.showNotice(payload.msg, "success");
        } catch (error) { this.fuseSyncMessage = error.message || "FUSE 同步失败"; }
        finally { this.fuseSyncBusy = false; }
      },
      resetFuseConfig() {
        if (this.fuseBusy || this.fuseSyncBusy || this.fuseRecoveryBusy) return;
        if (this.fuseOriginal) this.fuseForm = JSON.parse(this.fuseOriginal);
        this.fuseMessage = "";
      },
      openFuseCloudDir() {
        if (this.fuseBusy || this.fuseSyncBusy || this.fuseRecoveryBusy || !this.fuseLoaded) return;
        this.openDirPicker("fuse", "cloud", "选择115网盘目录", "pan_path", this.fuseForm.pan_path || "/");
      },
    },
    sectionTemplate: `
      <section v-else-if="activeNav === 'fuse'" class="config-panel fuse-panel">
        <div class="fuse-status-card">
          <div class="fuse-status-head">
            <div><h2>FUSE 文件挂载</h2></div>
            <span class="fuse-status-badge" :class="{ mounted: fuseInfo && fuseInfo.mounted }">{{ fuseStatusLabel }}</span>
          </div>
          <div class="fuse-status-meta" v-if="fuseInfo">
            <span><strong>{{ fuseInfo.platform }}</strong></span>
            <span><strong>{{ fuseInfo.active_config ? (fuseInfo.active_config.writable ? '可写' : '只读') : '未运行' }}</strong></span>
            <span>事件增量</span>
            <span v-if="fuseInfo.apply_required">配置待应用</span>
          </div>
          <p class="fuse-platform-note" v-if="fuseInfo && !fuseInfo.supported">当前服务运行在 {{ fuseInfo.platform }}，可保存配置；实际挂载请在 Linux 或 WSL2 中运行服务。</p>
          <p class="fuse-error" v-if="fuseInfo && fuseInfo.error" role="alert">{{ fuseInfo.error }}</p>
          <div class="fuse-detail-buttons"><button class="button" type="button" data-fuse-detail="cache" @click="openFuseDetails('cache')">媒体探测缓存</button><button class="button" type="button" data-fuse-detail="runtime" @click="openFuseDetails('runtime')">运行状态与上传暂存<span v-if="fuseUploads.length" class="fuse-upload-count">{{ fuseUploads.length }}</span></button></div>
        </div>

        <form novalidate class="fuse-config-card fuse-settings-card" @submit.prevent="saveFuseConfig()">
          <div class="fuse-card-head"><h3>挂载设置</h3><button class="button" type="button" :disabled="fuseBusy || fuseSyncBusy || fuseRecoveryBusy" @click="loadFuseConfig()">{{ fuseBusy ? '处理中…' : '刷新' }}</button></div>
          <p class="fuse-error" v-if="fuseMessage" role="alert">{{ fuseMessage }}</p>
          <fieldset :disabled="fuseBusy || fuseSyncBusy || fuseRecoveryBusy || !fuseLoaded">
            <label class="fuse-toggle"><input type="checkbox" v-model="fuseForm.enabled" /><span><strong>启用 FUSE 挂载</strong><small>保存即生效。</small></span></label>
            <div class="fuse-fields">
              <div class="fuse-field"><label for="fuse-pan-path">115 网盘目录</label><div class="fuse-path-input"><input id="fuse-pan-path" v-model.trim="fuseForm.pan_path" required placeholder="/媒体" /><button class="button" type="button" @click="openFuseCloudDir()">选择目录</button></div><small>独立于 STRM 配置。</small></div>
              <div class="fuse-field"><label for="fuse-mountpoint">本地挂载路径</label><input id="fuse-mountpoint" v-model.trim="fuseForm.mountpoint" :readonly="fuseInfo && fuseInfo.mountpoint_fixed" required placeholder="/mnt/cloud" /><small>{{ fuseInfo && fuseInfo.mountpoint_fixed ? '容器固定 /mnt/cloud，父目录映射到 /mnt（rshared）。' : '绝对路径，目录需为空。' }}</small></div>
            </div>
            <div class="fuse-option-grid">
              <label class="fuse-toggle"><input type="checkbox" v-model="fuseForm.writable" /><span><strong>允许写入</strong><small>上传、建目录、改名、移动、复制、删除。</small></span></label>
              <label class="fuse-toggle"><input type="checkbox" v-model="fuseForm.allow_other" /><span><strong>允许其他用户访问</strong><small>非 root 需配置 user_allow_other。</small></span></label>
            </div>
            <details class="fuse-advanced" :open="fuseDetailsOpen"><summary>读取与缓存</summary>
              <div class="fuse-fields fuse-tuning">
                <div class="fuse-field"><label for="fuse-chunk">读取分块</label><select id="fuse-chunk" v-model.number="fuseForm.chunk_bytes"><option :value="65536">64 KiB</option><option :value="262144">256 KiB</option><option :value="524288">512 KiB</option><option :value="1048576">1 MiB（默认）</option><option :value="2097152">2 MiB</option><option :value="4194304">4 MiB</option><option :value="8388608">8 MiB</option></select><small>按需读取，不预读。</small></div>
                <div class="fuse-field"><label for="fuse-cache">内容缓存（MiB）</label><input id="fuse-cache" type="number" v-model.number="fuseCacheMiB" :min="fuseForm.chunk_bytes / 1048576" max="1024" step="0.0625" required /><small>总上限 1024 MiB，闲置 60 秒过期。</small></div>
                <div class="fuse-field"><label for="fuse-disk-cache">硬盘缓存（GiB）</label><input id="fuse-disk-cache" type="number" v-model.number="fuseDiskCacheGiB" min="1" max="64" step="1" required /><small>默认 8 GiB；普通数据闲置 15 分钟过期，探测数据按容量淘汰。</small></div>
              </div>
              <label class="fuse-toggle"><input type="checkbox" v-model="fuseForm.disk_cache_disabled" /><span><strong>关闭硬盘内容缓存</strong><small>仅使用内存，不影响目录快照和上传暂存。</small></span></label>
              <label class="fuse-toggle fuse-media-toggle"><input type="checkbox" :checked="!fuseForm.media_cache_disabled" @change="fuseForm.media_cache_disabled = !$event.target.checked" /><span><strong>保留媒体探测数据</strong><small>每文件最多保留已读的 8 MiB；变更失效，按容量淘汰。</small></span></label>
              <p class="fuse-platform-note">独立 UA，不混用 STRM 直链；命中缓存不取链。</p>
              <p class="fuse-active-path" v-if="fuseInfo && fuseInfo.cache_path">硬盘内容缓存：{{ fuseInfo.cache_path }}</p>
            </details>
          </fieldset>
          <div class="fuse-save-row"><span>{{ fuseDirty ? '有未保存的修改' : '保存即生效' }}</span><div><button class="button" type="button" :disabled="fuseBusy || fuseSyncBusy || fuseRecoveryBusy || !fuseDirty" @click="resetFuseConfig()">撤销修改</button><button class="button primary" type="submit" :disabled="fuseBusy || fuseSyncBusy || fuseRecoveryBusy || !fuseLoaded">{{ fuseBusy ? '处理中…' : '保存并应用' }}</button></div></div>
        </form>
        <section class="fuse-config-card fuse-sync-card">
          <div class="fuse-card-head"><h3>索引同步</h3><div class="fuse-upload-actions"><button class="button" type="button" :disabled="fuseSyncBusy || fuseBusy || fuseRecoveryBusy || fuseDirty || !fuseLoaded || !fuseForm.enabled || !fuseInfo.supported" @click="syncFuse('incremental')">增量同步</button><button class="button primary" type="button" :disabled="fuseSyncBusy || fuseBusy || fuseRecoveryBusy || fuseDirty || !fuseLoaded || !fuseForm.enabled || !fuseInfo.supported" @click="syncFuse('full')">{{ fuseSyncBusy ? '同步中…' : '全量同步' }}</button></div></div>
          <p class="fuse-platform-note" v-if="fuseDirty">请先保存并应用配置。</p>
          <p class="fuse-error" v-if="fuseSyncMessage" role="alert">{{ fuseSyncMessage }}</p>
        </section>
        <div v-if="fuseCacheOpen" class="modal-mask fuse-dialog-mask" @click.self="closeFuseDetails('cache')" @keydown="handleFuseDialogKey($event, 'cache')">
        <section tabindex="-1" role="dialog" aria-modal="true" aria-label="媒体探测缓存" class="dir-modal fuse-dialog fuse-config-card fuse-cache-card">
          <div class="fuse-card-head"><h3>媒体探测缓存</h3><div class="fuse-dialog-controls"><button class="button" type="button" :disabled="fuseCacheLoading" @click="loadFuseCache()">{{ fuseCacheLoading ? '读取中…' : '刷新' }}</button><button class="modal-close" type="button" aria-label="关闭" @click="closeFuseDetails('cache')">×</button></div></div>
          <p class="fuse-cache-caption">已读数据块复用 · 弹窗可见时每 3 秒更新</p>
          <p class="fuse-error" v-if="fuseCacheMessage" role="alert">{{ fuseCacheMessage }}</p>
          <template v-if="fuseCache">
            <div class="fuse-cache-metrics">
              <div><span>数据复用率</span><strong>{{ fuseCacheRate(fuseCache.reuse_rate) }}</strong><small>按返回字节计算，含并发合并</small></div>
              <div><span>复用数据</span><strong>{{ fuseCacheBytes(fuseCache.reused_bytes) }}</strong><small>内存、磁盘与并发共享</small></div>
              <div><span>CDN 请求</span><strong>{{ fuseCache.cdn_requests || 0 }}</strong><small>含失败与重试</small></div>
              <div><span>缓存文件</span><strong>{{ fuseCache.cached_files || 0 }}</strong><small>已确认落盘的文件</small></div>
            </div>
            <div class="fuse-cache-summary">
                <span title="解析函数调用次数，含直链缓存命中">直链解析 <strong>{{ fuseCache.url_resolutions || 0 }}</strong></span><span>下载流量 <strong>{{ fuseCacheBytes(fuseCache.downloaded_bytes) }}</strong></span>
              <span>内存命中 <strong>{{ fuseCache.memory_hits || 0 }}</strong></span><span>磁盘命中 <strong>{{ fuseCache.disk_hits || 0 }}</strong></span><span>并发合并 <strong>{{ fuseCache.shared_hits || 0 }}</strong></span><span>读取失败 <strong>{{ fuseCache.errors || 0 }}</strong></span>
              <span>长期保留 <strong>{{ fuseCacheBytes(fuseCache.retained_bytes) }}</strong></span><span>磁盘总占用 <strong>{{ fuseCacheBytes(fuseCache.used_bytes) }} / {{ fuseCacheBytes(fuseCache.limit_bytes) }}</strong></span>
            </div>
            <p class="fuse-cache-caption" v-if="!fuseCache.running">挂载运行后可查看当前账号的缓存明细。</p>
            <p class="fuse-cache-caption" v-else-if="!fuseCache.disk_enabled">硬盘内容缓存未启用，当前仅统计内存复用。</p>
            <p class="fuse-cache-caption" v-else-if="!fuseCache.media_enabled">媒体探测数据保留已关闭，已有缓存仍按容量淘汰。</p>
            <details class="fuse-cache-details" :open="fuseDetailsOpen" v-if="fuseCache.running">
              <summary>文件明细 · {{ fuseCache.total_files || 0 }} 个文件</summary>
              <p class="fuse-cache-caption">本次挂载统计，缓存跨重启保留。最近 100 条。</p>
              <p class="fuse-cache-caption" v-if="!fuseCache.files?.length">暂无读取记录</p>
              <div class="fuse-cache-files">
              <div class="fuse-cache-file" v-for="item in (fuseCache.files || [])" :key="item.id">
                <div class="fuse-cache-file-name"><strong>{{ item.name || ('文件 ' + item.id) }}</strong><small>{{ item.path }}</small></div>
                <span class="fuse-cache-state" :class="{ complete: item.complete }">{{ item.complete ? '完整缓存' : item.cached_bytes ? '部分缓存' : '未落盘' }}</span>
                <div class="fuse-cache-file-meta"><span>已缓存 {{ fuseCacheBytes(item.cached_bytes) }} / {{ fuseCacheBytes(item.size) }}</span><span>复用 {{ fuseCacheRate(item.reuse_rate) }}</span><span>磁盘命中 {{ item.disk_hits || 0 }}</span><span>CDN {{ item.cdn_requests || 0 }}</span></div>
              </div>
              </div>
            </details>
          </template>
          <p class="fuse-cache-caption" v-else>正在等待缓存状态。</p>
        </section>
        </div>
        <div v-if="fuseRuntimeOpen" class="modal-mask fuse-dialog-mask" @click.self="closeFuseDetails('runtime')" @keydown="handleFuseDialogKey($event, 'runtime')">
        <section tabindex="-1" role="dialog" aria-modal="true" aria-label="运行状态与上传暂存" class="dir-modal fuse-dialog fuse-config-card fuse-runtime-card">
          <div class="fuse-card-head"><h3>运行状态与上传暂存</h3><div class="fuse-dialog-controls"><button class="button" type="button" :disabled="fuseBusy || fuseSyncBusy || fuseRecoveryBusy || fuseUploadLoading" @click="loadFuseUploads()" :aria-busy="fuseUploadLoading">{{ fuseUploadLoading ? '读取中…' : '刷新' }}</button><button class="modal-close" type="button" aria-label="关闭" @click="closeFuseDetails('runtime')">×</button></div></div>
          <div class="fuse-status-meta" v-if="fuseHealth">
            <span>快照 <strong>{{ fuseHealth.baseline_ready ? '基线已验证' : (fuseHealth.offline_snapshot ? '保留快照，待恢复' : '基线待建立') }}</strong></span>
            <span>索引条目 <strong>{{ fuseHealth.entries }}</strong></span>
            <span v-if="fuseHealth.baseline_at">同步时间 <strong>{{ fuseHealth.baseline_at }}</strong></span>
            <span>完整索引装载 <strong>{{ fuseHealth.full_reloads }}</strong></span>
            <span>局部索引处理 <strong>{{ fuseHealth.delta_entries }}</strong></span>
            <span v-if="fuseHealth.account_changed">账号已变更，待重新挂载</span>
          </div>
          <p class="fuse-platform-note">失败暂存保留；同内容经 FUSE 重传成功后自动清理。</p>
          <p class="fuse-error" v-if="fuseRecoveryMessage" role="alert">{{ fuseRecoveryMessage }}</p>
          <p class="fuse-platform-note" v-if="!fuseUploads.length">暂无待处理上传</p>
          <div class="fuse-upload-item" v-for="item in fuseUploads" :key="item.id">
            <div><strong>{{ item.name }}</strong><p>{{ item.path }}</p><small>{{ fuseUploadPhase(item.phase) }} · {{ fuseCacheBytes(item.uploaded) }} / {{ fuseCacheBytes(item.size) }}</small></div>
            <div class="fuse-upload-actions"><button class="button" type="button" :disabled="fuseRecoveryBusy || fuseBusy || fuseSyncBusy || !item.resumable" @click="recoverFuseUpload(item, 'resume')">{{ item.phase === 'verify' ? '核验完成' : '核验并恢复' }}</button><button class="button" type="button" :disabled="fuseRecoveryBusy || fuseBusy || fuseSyncBusy" @click="recoverFuseUpload(item, 'discard')">删除本地暂存</button></div>
          </div>
        </section>
        </div>
        <div v-if="fuseDiscardTarget" class="modal-mask fuse-discard-mask" @click.self="closeFuseDetails('discard')" @keydown.stop="handleFuseDialogKey($event, 'discard')">
          <section class="confirm-dialog fuse-discard-dialog" tabindex="-1" role="dialog" aria-modal="true" aria-labelledby="fuse-discard-title">
            <div class="confirm-dialog-head"><strong id="fuse-discard-title">删除本地暂存</strong><button class="modal-close" type="button" aria-label="关闭确认" :disabled="fuseRecoveryBusy" @click="closeFuseDetails('discard')">×</button></div>
            <p class="fuse-discard-name">{{ fuseDiscardTarget.name }}<small>{{ fuseDiscardTarget.path }}</small></p>
            <p>仅删除本地暂存，不删除云端文件，确认继续？</p>
            <p class="fuse-error" v-if="fuseRecoveryMessage" role="alert">{{ fuseRecoveryMessage }}</p>
            <div class="confirm-dialog-actions"><button class="button secondary" type="button" :disabled="fuseRecoveryBusy" @click="closeFuseDetails('discard')">取消</button><button class="button danger" type="button" :disabled="fuseRecoveryBusy || fuseBusy || fuseSyncBusy" @click="confirmFuseDiscard()">{{ fuseRecoveryBusy ? '处理中…' : '确认删除' }}</button></div>
          </section>
        </div>
      </section>`,
  };
})();
