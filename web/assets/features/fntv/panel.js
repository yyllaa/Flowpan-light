(function () {
  const { responseOK } = window.FlowpanPanelUtils;
  const defaults = () => ({ enabled: false, target_url: "", port: 8082 });
  function settings(data) {
    return { enabled: !!data.enabled, target_url: data.target_url || "", port: Number(data.port) || 8082 };
  }
  window.FlowpanFNTV = {
    data() { return { fntvConfigModal: false, fntvForm: defaults(), fntvOriginal: "", fntvInfo: null, fntvLoaded: false, fntvLoading: false, fntvSaving: false, fntvMessage: "" }; },
    computed: {
      fntvDirty() { return this.fntvLoaded && JSON.stringify(this.fntvForm) !== this.fntvOriginal; },
      fntvStatus() { return this.fntvInfo?.running ? "运行中" : this.fntvInfo?.enabled ? "未运行" : "未启用"; },
    },
    methods: {
      openFNTVConfigModal() {
        this.fntvConfigModal = true;
        void this.loadFNTVConfig({ refresh: true });
      },
      closeFNTVConfigModal() { this.fntvConfigModal = false; },
      async saveFNTVConfigFromModal() {
        if (await this.saveFNTVConfig()) this.closeFNTVConfigModal();
      },
      applyFNTVConfig(data) {
        this.fntvForm = settings(data);
        this.fntvOriginal = JSON.stringify(this.fntvForm);
        this.fntvInfo = data;
        this.fntvLoaded = true;
      },
      async loadFNTVConfig(options = {}) {
        if (this.fntvLoading || this.fntvSaving || this.fntvDirty || (this.fntvLoaded && !options.refresh)) return;
        this.fntvLoading = true;
        try {
          this.applyFNTVConfig(responseOK(await this.requestJSON("/api/config/fntv"), "读取飞牛影视配置失败"));
          this.fntvMessage = "";
        } catch (error) { this.fntvMessage = error.message || "读取飞牛影视配置失败"; }
        finally { this.fntvLoading = false; }
      },
      async saveFNTVConfig() {
        if (this.fntvSaving || this.fntvLoading || !this.fntvLoaded) return;
        this.fntvSaving = true;
        try {
          const data = responseOK(await this.requestJSON("/api/config/fntv", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(this.fntvForm), timeoutMs: 20000 }), "保存飞牛影视配置失败");
          this.applyFNTVConfig(data);
          this.fntvMessage = "";
          this.showNotice("飞牛影视代理配置已应用", "success");
          return true;
        } catch (error) { this.fntvMessage = error.message || "保存飞牛影视配置失败"; return false; }
        finally { this.fntvSaving = false; }
      },
    },
    coreTemplate: `
      <article class="transfer-card core-fntv-card core-config-entry-card">
        <button class="core-config-button fntv" type="button" @click="openFNTVConfigModal()">
          <span class="core-config-dot" :class="{ active: fntvInfo && fntvInfo.running }"></span>
          <span class="core-config-copy"><strong>飞牛影视</strong><small>{{ fntvStatus }}</small></span>
          <span class="core-config-emblem"><span class="nav-icon fntv"></span></span>
        </button>
        <div v-if="fntvConfigModal" class="modal-mask core-config-mask" @click.self="closeFNTVConfigModal()">
          <article class="dir-modal core-config-modal fntv-config-modal" role="dialog" aria-modal="true" aria-labelledby="fntv-config-title">
            <div class="dir-modal-head">
              <strong id="fntv-config-title">飞牛影视代理</strong>
              <button class="modal-close" type="button" aria-label="关闭" @click="closeFNTVConfigModal()">×</button>
            </div>
            <div class="fntv-fields">
              <label class="fntv-toggle"><input type="checkbox" v-model="fntvForm.enabled" :disabled="fntvLoading || fntvSaving" /><span>启用飞牛影视代理</span></label>
              <label class="fntv-field"><span>飞牛影视地址</span><input class="input" v-model.trim="fntvForm.target_url" type="url" placeholder="http://NAS地址:5666" :disabled="fntvLoading || fntvSaving" /></label>
              <label class="fntv-field"><span>代理端口</span><input class="input" v-model.number="fntvForm.port" type="number" min="1" max="65535" :disabled="fntvLoading || fntvSaving" /></label>
            </div>
            <p class="fntv-error" v-if="fntvMessage" role="alert">{{ fntvMessage }}</p>
            <div class="dir-actions fntv-actions">
              <button class="button" type="button" :disabled="fntvLoading || fntvSaving || fntvDirty" @click="loadFNTVConfig({ refresh: true })">刷新状态</button>
              <button class="button primary" type="button" :disabled="fntvLoading || fntvSaving || !fntvLoaded" @click="saveFNTVConfigFromModal()">{{ fntvSaving ? '应用中…' : '保存并应用' }}</button>
            </div>
          </article>
        </div>
      </article>`,
  };
})();
