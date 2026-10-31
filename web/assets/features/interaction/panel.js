(function () {
  const { clonePlain, responseOK } = window.FlowpanPanelUtils;

  function defaultConfig() {
    return {
      telegram: {
        enabled: false,
        bot_token: "",
        bot_token_saved: false,
        poll_enabled: false,
        allowed: "",
        notify_chats: "",
        last_update_id: 0,
      },
      wecom: {
        enabled: false,
        corp_id: "",
        agent_id: "",
        secret: "",
        secret_saved: false,
        token: "",
        token_saved: false,
        encoding_aes_key: "",
        encoding_aes_key_saved: false,
        allowed: "",
        notify_to: "",
      },
      notify: {
        link_task: true,
        strm_full: true,
        strm_incremental: true,
        audiobook: true,
        plugin: true,
        emby_added: true,
        emby_deleted: true,
        emby_playback: true,
        emby_login: true,
      },
      callback: {
        base_url: "",
        wecom_url: "",
      },
    };
  }

  function mergeConfig(value) {
    const cfg = defaultConfig();
    const input = value || {};
    cfg.telegram = { ...cfg.telegram, ...(input.telegram || {}) };
    cfg.wecom = { ...cfg.wecom, ...(input.wecom || {}) };
    cfg.notify = { ...cfg.notify, ...(input.notify || {}) };
    cfg.callback = { ...cfg.callback, ...(input.callback || {}) };
    return cfg;
  }

  window.FlowpanInteractionPanel = {
    navTemplate: ``,
    coreTemplate: `
              <article class="transfer-card interaction-core-card interaction-panel">
                <div class="interaction-channel-buttons">
                  <button class="interaction-channel-button notify" type="button" :disabled="isInteractionBusy('config')" @click="openInteractionConfigModal()">
                    <span class="interaction-status-dot" :class="{ active: interactionForm.telegram.enabled || interactionForm.wecom.enabled }"></span>
                    <span class="interaction-channel-copy">
                      <strong>通知配置</strong>
                      <small>Telegram {{ interactionForm.telegram.enabled ? "已启用" : "未启用" }} · 企业微信 {{ interactionForm.wecom.enabled ? "已启用" : "未启用" }}</small>
                    </span>
                    <span class="interaction-channel-emblem">通知</span>
                  </button>
                </div>
                <div v-if="interactionConfigModal === 'notify'" class="modal-mask interaction-config-mask" @click.self="closeInteractionConfigModal()">
                  <article class="dir-modal interaction-config-modal interaction-panel interaction-notify-config-modal">
                    <div class="dir-modal-head">
                      <div>
                        <strong>配置</strong>
                        <small>通知配置</small>
                      </div>
                      <button class="modal-close" type="button" @click="closeInteractionConfigModal()">×</button>
                    </div>
                    <div class="interaction-channel-body">
                      <div class="interaction-field interaction-field-wide interaction-modal-notify">
                        <span>通知事件</span>
                        <div class="interaction-notify-grid">
                          <button class="interaction-notify-toggle" :class="{ active: interactionForm.notify.link_task }" type="button" @click="interactionForm.notify.link_task = !interactionForm.notify.link_task">链接任务</button>
                          <button class="interaction-notify-toggle" :class="{ active: interactionForm.notify.strm_full }" type="button" @click="interactionForm.notify.strm_full = !interactionForm.notify.strm_full">全量STRM</button>
                          <button class="interaction-notify-toggle" :class="{ active: interactionForm.notify.strm_incremental }" type="button" @click="interactionForm.notify.strm_incremental = !interactionForm.notify.strm_incremental">增量STRM</button>
                          <button class="interaction-notify-toggle" :class="{ active: interactionForm.notify.audiobook }" type="button" @click="interactionForm.notify.audiobook = !interactionForm.notify.audiobook">有声书变动</button>
                          <button class="interaction-notify-toggle" :class="{ active: interactionForm.notify.plugin }" type="button" @click="interactionForm.notify.plugin = !interactionForm.notify.plugin">插件执行</button>
                          <button class="interaction-notify-toggle" :class="{ active: interactionEmbyNotifyActive() }" type="button" @click="toggleInteractionEmbyNotify()">Emby通知</button>
                        </div>
                      </div>
                      <div class="segmented wide interaction-channel-tabs notify-channel-tabs">
                        <button class="segment" :class="{ active: interactionChannel === 'wecom' }" type="button" @click="setInteractionChannel('wecom')">微信</button>
                        <button class="segment" :class="{ active: interactionChannel === 'telegram' }" type="button" @click="setInteractionChannel('telegram')">TG</button>
                      </div>
                      <div v-show="interactionChannel === 'telegram'" class="transfer-card-head compact interaction-channel-head">
                        <div>
                          <strong>Telegram</strong>
                          <small>{{ interactionForm.telegram.enabled ? "已启用" : "未启用" }} / 长轮询</small>
                        </div>
                        <label class="switch">
                          <input v-model="interactionForm.telegram.enabled" type="checkbox" />
                          <span></span>
                        </label>
                      </div>
                      <div v-show="interactionChannel === 'telegram'" class="interaction-notify-form-grid">
                        <label class="interaction-field">
                          <span>Bot Token</span>
                          <input v-model.trim="interactionForm.telegram.bot_token" class="input" type="text" :placeholder="interactionConfig.telegram.bot_token_saved ? '已保存，留空不修改' : ''" autocomplete="off" />
                        </label>
                        <div class="interaction-field">
                          <span>轮询</span>
                          <div class="segmented interaction-segmented-compact">
                            <button class="segment" :class="{ active: interactionForm.telegram.poll_enabled }" type="button" @click="interactionForm.telegram.poll_enabled = true">开启</button>
                            <button class="segment" :class="{ active: !interactionForm.telegram.poll_enabled }" type="button" @click="interactionForm.telegram.poll_enabled = false">关闭</button>
                          </div>
                        </div>
                        <label class="interaction-field">
                          <span>触发白名单</span>
                          <textarea v-model.trim="interactionForm.telegram.allowed" class="textarea small" placeholder="留空允许全部；chat_id 或 user_id，逗号/换行分隔"></textarea>
                        </label>
                        <label class="interaction-field">
                          <span>通知 chat_id</span>
                          <textarea v-model.trim="interactionForm.telegram.notify_chats" class="textarea small" placeholder="多个 chat_id 用逗号或换行分隔"></textarea>
                        </label>
                      </div>
                      <div v-show="interactionChannel === 'wecom'" class="transfer-card-head compact interaction-channel-head interaction-channel-divider">
                        <div>
                          <strong>企业微信</strong>
                          <small>{{ interactionForm.wecom.enabled ? "已启用" : "未启用" }} / 自建应用</small>
                        </div>
                        <label class="switch">
                          <input v-model="interactionForm.wecom.enabled" type="checkbox" />
                          <span></span>
                        </label>
                      </div>
                      <div v-show="interactionChannel === 'wecom'" class="interaction-notify-form-grid">
                        <label class="interaction-field">
                          <span>外网基础地址</span>
                          <input v-model.trim="interactionForm.callback.base_url" class="input" type="text" placeholder="可选：如 https://flowpan.example.com" autocomplete="off" />
                        </label>
                        <label class="interaction-field">
                          <span>回调 URL</span>
                          <input v-model.trim="interactionForm.callback.wecom_url" class="input" type="text" placeholder="https://flowpan.example.com/api/interaction/wecom/callback" autocomplete="off" />
                        </label>
                        <div class="interaction-field interaction-field-two">
                          <label>
                            <span>CorpID</span>
                            <input v-model.trim="interactionForm.wecom.corp_id" class="input" type="text" autocomplete="off" />
                          </label>
                          <label>
                            <span>AgentID</span>
                            <input v-model.trim="interactionForm.wecom.agent_id" class="input" type="text" autocomplete="off" />
                          </label>
                        </div>
                        <label class="interaction-field">
                          <span>Secret</span>
                          <input v-model.trim="interactionForm.wecom.secret" class="input" type="text" :placeholder="interactionConfig.wecom.secret_saved ? '已保存，留空不修改' : ''" autocomplete="off" />
                        </label>
                        <div class="interaction-field interaction-field-two">
                          <label>
                            <span>Token</span>
                            <input v-model.trim="interactionForm.wecom.token" class="input" type="text" :placeholder="interactionConfig.wecom.token_saved ? '已保存，留空不修改' : ''" autocomplete="off" />
                          </label>
                          <label>
                            <span>EncodingAESKey</span>
                            <input v-model.trim="interactionForm.wecom.encoding_aes_key" class="input" type="text" :placeholder="interactionConfig.wecom.encoding_aes_key_saved ? '已保存，留空不修改' : ''" autocomplete="off" />
                          </label>
                        </div>
                        <label class="interaction-field">
                          <span>触发白名单</span>
                          <textarea v-model.trim="interactionForm.wecom.allowed" class="textarea small" placeholder="留空允许全部；企业微信 user_id 或 dept:部门ID，逗号/换行分隔"></textarea>
                        </label>
                        <label class="interaction-field">
                          <span>通知接收人</span>
                          <input v-model.trim="interactionForm.wecom.notify_to" class="input" type="text" placeholder="@all 或 user1|user2" autocomplete="off" />
                        </label>
                        <div class="interaction-field interaction-field-wide interaction-wecom-menu">
                          <div class="interaction-wecom-menu-copy">
                            <span>企业微信菜单</span>
                            <small>运行：运行状态、增量同步、全量同步；工具：回收站清理、115 签到。转存链接直接发送到聊天框即可。</small>
                          </div>
                          <div class="interaction-wecom-menu-actions">
                            <button class="button primary" type="button" :disabled="isInteractionBusy('wecom-menu-sync')" @click="syncWeComMenu()">{{ isInteractionBusy("wecom-menu-sync") ? "同步中" : "同步菜单" }}</button>
                            <button class="button danger" type="button" :disabled="isInteractionBusy('wecom-menu-delete')" @click="deleteWeComMenu()">{{ isInteractionBusy("wecom-menu-delete") ? "删除中" : "删除菜单" }}</button>
                          </div>
                        </div>
                      </div>
                    </div>
                    <div class="dir-actions">
                      <button class="button" type="button" @click="closeInteractionConfigModal()">取消</button>
                      <button class="button primary" type="button" :disabled="isInteractionBusy('save')" @click="saveInteractionConfigFromModal()">
                        {{ isInteractionBusy("save") ? "保存中" : "确认" }}
                      </button>
                    </div>
                  </article>
                </div>
              </article>`,
    data() {
      const cfg = defaultConfig();
      return {
        interactionConfig: cfg,
        interactionConfigLoaded: false,
        interactionForm: clonePlain(cfg),
        interactionBusy: {},
        interactionChannel: "telegram",
        interactionTesting: false,
        interactionTestResults: [],
        interactionTestError: "",
        interactionTestAt: "",
        interactionConfigModal: "",
      };
    },
    methods: {
      async openInteractionConfigModal() {
        if (!this.interactionConfigLoaded && this.loadInteractionConfig) {
          await this.loadInteractionConfig({ quiet: true });
        }
        this.setInteractionChannel("wecom");
        this.interactionConfigModal = "notify";
      },
      closeInteractionConfigModal() {
        this.interactionConfigModal = "";
      },
      setInteractionChannel(name) {
        this.interactionChannel = name === "wecom" ? "wecom" : "telegram";
      },
      setInteractionBusy(key, value) {
        this.interactionBusy = { ...this.interactionBusy, [key]: !!value };
      },
      isInteractionBusy(key) {
        return !!this.interactionBusy[key];
      },
      interactionEmbyNotifyActive() {
        const notify = (this.interactionForm && this.interactionForm.notify) || {};
        return !!(notify.emby_added && notify.emby_deleted && notify.emby_playback && notify.emby_login);
      },
      toggleInteractionEmbyNotify() {
        if (!this.interactionForm.notify) {
          this.interactionForm.notify = {};
        }
        const enabled = !this.interactionEmbyNotifyActive();
        this.interactionForm.notify.emby_added = enabled;
        this.interactionForm.notify.emby_deleted = enabled;
        this.interactionForm.notify.emby_playback = enabled;
        this.interactionForm.notify.emby_login = enabled;
      },
      interactionCallbackExample() {
        return "https://flowpan.example.com/api/interaction/wecom/callback";
      },
      prepareInteractionCallbackForSave(form) {
        if (!form.callback) return;
        const callbackURL = String(form.callback.wecom_url || "").trim();
        const baseURL = String(form.callback.base_url || "").trim();
        form.callback.base_url = baseURL;
        if (callbackURL && callbackURL !== this.interactionCallbackExample()) {
          form.callback.base_url = callbackURL;
        }
      },
      applyInteractionConfig(data) {
        const cfg = mergeConfig(data);
        this.interactionConfig = cfg;
        this.interactionForm = clonePlain(cfg);
        this.interactionConfigLoaded = true;
      },
      async loadInteractionConfig(options = {}) {
        this.setInteractionBusy("config", true);
        try {
          const data = responseOK(await this.requestJSON("/api/interaction/config"), "读取交互配置失败");
          this.applyInteractionConfig(data);
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取交互配置失败", "warning");
          }
        } finally {
          this.setInteractionBusy("config", false);
        }
      },
      async saveInteractionConfig() {
        this.setInteractionBusy("save", true);
        try {
          const form = clonePlain(this.interactionForm);
          this.prepareInteractionCallbackForSave(form);
          form.telegram.bot_token_saved = !!this.interactionConfig.telegram.bot_token_saved;
          form.wecom.secret_saved = !!this.interactionConfig.wecom.secret_saved;
          form.wecom.token_saved = !!this.interactionConfig.wecom.token_saved;
          form.wecom.encoding_aes_key_saved = !!this.interactionConfig.wecom.encoding_aes_key_saved;
          const data = responseOK(await this.requestJSON("/api/interaction/config", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(form),
            timeoutMs: 15000,
          }), "保存交互配置失败");
          this.applyInteractionConfig(data);
          this.showNotice("交互配置已保存", "success");
          return true;
        } catch (error) {
          this.showNotice(error.message || "保存交互配置失败", "warning");
          return false;
        } finally {
          this.setInteractionBusy("save", false);
        }
      },
      async saveInteractionConfigFromModal() {
        if (await this.saveInteractionConfig()) {
          this.closeInteractionConfigModal();
        }
      },
      async syncWeComMenu() {
        if (!(await this.saveInteractionConfig())) return;
        this.setInteractionBusy("wecom-menu-sync", true);
        try {
          responseOK(await this.requestJSON("/api/interaction/wecom/menu/sync", {
            method: "POST",
            timeoutMs: 25000,
          }), "同步企业微信菜单失败");
          this.showNotice("企业微信菜单已同步", "success");
        } catch (error) {
          this.showNotice(error.message || "同步企业微信菜单失败", "warning");
        } finally {
          this.setInteractionBusy("wecom-menu-sync", false);
        }
      },
      async deleteWeComMenu() {
        if (!(await this.saveInteractionConfig())) return;
        this.setInteractionBusy("wecom-menu-delete", true);
        try {
          responseOK(await this.requestJSON("/api/interaction/wecom/menu/delete", {
            method: "POST",
            timeoutMs: 25000,
          }), "删除企业微信菜单失败");
          this.showNotice("企业微信菜单已删除", "success");
        } catch (error) {
          this.showNotice(error.message || "删除企业微信菜单失败", "warning");
        } finally {
          this.setInteractionBusy("wecom-menu-delete", false);
        }
      },
      interactionTestTargets() {
        const cfg = this.interactionConfig || defaultConfig();
        const telegramReady =
          !!cfg.telegram.enabled &&
          !!cfg.telegram.bot_token_saved &&
          String(cfg.telegram.notify_chats || "").trim() !== "";
        const wecomReady =
          !!cfg.wecom.enabled &&
          String(cfg.wecom.corp_id || "").trim() !== "" &&
          String(cfg.wecom.agent_id || "").trim() !== "" &&
          !!cfg.wecom.secret_saved &&
          String(cfg.wecom.notify_to || "").trim() !== "";
        return [
          {
            channel: "telegram",
            name: "Telegram",
            ready: telegramReady,
            skip: "未启用或 Bot Token / 通知 chat_id 未配置",
          },
          {
            channel: "wecom",
            name: "企业微信",
            ready: wecomReady,
            skip: "未启用或 CorpID / AgentID / Secret / 通知接收人未配置",
          },
        ];
      },
      async runInteractionTest() {
        this.interactionTesting = true;
        this.interactionTestError = "";
        this.interactionTestResults = [];
        this.networkTestResults = [];
        this.networkTestError = "";
        this.networkTestDurationMS = 0;
        this.networkTestAt = "";
        this.aiRecognitionResult = null;
        this.aiRecognitionError = "";
        this.aiRecognitionAt = "";
        try {
          if (!this.interactionConfigLoaded && this.loadInteractionConfig) {
            await this.loadInteractionConfig({ quiet: true });
          }
          const message = "Flowpan 通知测试";
          const results = [];
          for (const target of this.interactionTestTargets()) {
            if (!target.ready) {
              results.push({ ...target, ok: false, skipped: true, message: target.skip });
              continue;
            }
            try {
              const payload = await this.requestJSON("/api/interaction/test", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ channel: target.channel, message }),
              });
              responseOK(payload, target.name + " 测试失败");
              results.push({ ...target, ok: true, skipped: false, message: "已发送" });
            } catch (error) {
              results.push({ ...target, ok: false, skipped: false, message: error.message || "发送失败" });
            }
          }
          this.interactionTestResults = results;
          this.interactionTestAt = new Date().toLocaleTimeString();
          if (!results.some((item) => item.ok)) {
            this.interactionTestError = "没有可用通道完成发送";
          }
        } catch (error) {
          this.interactionTestError = error.message || "交互测试失败";
        } finally {
          this.interactionTesting = false;
        }
      },
    },
  };
})();
