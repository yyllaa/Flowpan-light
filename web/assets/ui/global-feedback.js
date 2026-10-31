(function () {
  "use strict";
  window.FlowpanGlobalFeedback = {
    create() {
      return {
        data() { return {
        notice: "",
        noticeType: "warning",
        noticeTimer: null,
        apiBreakdownModal: false,
        authSettingsModal: false,
        restartConfirmVisible: false,
        }; },
        computed: {
        },
        methods: {
      showNotice(message, type) {
        const text = String(message || "").trim();
        if (!text) {
          return;
        }
        window.clearTimeout(this.noticeTimer);
        this.notice = text;
        this.noticeType = type || "warning";
        const baseDuration = this.noticeType === "success" ? 2200 : 3600;
        const duration = Math.min(6000, Math.max(baseDuration, text.length * 90));
        this.noticeTimer = window.setTimeout(() => {
          this.notice = "";
        }, duration);
      },
      openApiBreakdownModal() {
        this.apiBreakdownModal = true;
      },
      closeApiBreakdownModal() {
        this.apiBreakdownModal = false;
      },
      openAuthSettingsFromUserMenu() {
        this.userMenuOpen = false;
        this.authSettingsModal = true;
        this.authForm.newUsername = this.auth.username || this.authForm.newUsername || "";
      },
      closeAuthSettingsModal() {
        this.authSettingsModal = false;
      },
      async saveAuthSettingsFromModal() {
        if (await this.saveAuthPassword()) {
          this.closeAuthSettingsModal();
        }
      },
        },
      };
    },
    view(vm) {
      return window.FlowpanViewBindings(vm, ["apiBreakdownModal", "apiCallBreakdownRows", "apiCallFunctionRows", "authForm", "authSaving", "authSettingsModal", "dashboardStats", "notice", "noticeType", "restartConfirmVisible", "restartSubmitting"], ["showNotice", "openApiBreakdownModal", "closeApiBreakdownModal", "openAuthSettingsFromUserMenu", "closeAuthSettingsModal", "saveAuthSettingsFromModal", "confirmRestartApplication"]);
    },
    Component: {
      props: { model: { type: Object, required: true } },
      setup(props) { return props.model; },
      template: `
        <div v-if="notice" class="toast-stack" aria-live="polite">
          <div class="toast-card" :class="noticeType">
            <span class="toast-icon" aria-hidden="true">{{ noticeType === 'success' ? '✓' : '!' }}</span>
            <span class="toast-text">{{ notice }}</span>
          </div>
        </div>

        <div v-if="apiBreakdownModal" class="modal-mask" @click.self="closeApiBreakdownModal()">
          <article class="dir-modal core-config-modal api-breakdown-modal" role="dialog" aria-modal="true" aria-labelledby="api-breakdown-title">
            <div class="dir-modal-head">
              <div>
                <strong id="api-breakdown-title">账号 API 调用明细</strong>
                <small v-if="apiCallBreakdownRows.length">
                  <span class="api-breakdown-desktop">共 {{ apiCallBreakdownRows.length }} 个端点记录 · 累计 {{ dashboardStats.api_calls.total || 0 }} 次请求</span>
                  <span class="api-breakdown-mobile">按功能汇总 · 累计 {{ dashboardStats.api_calls.total || 0 }} 次请求</span>
                </small>
                <small v-else>暂无调用记录</small>
              </div>
              <button class="modal-close" type="button" aria-label="关闭调用明细" @click="closeApiBreakdownModal()">×</button>
            </div>
            <div class="api-breakdown-modal-body">
              <div v-if="!apiCallBreakdownRows.length" class="empty-state dir-empty-state">
                暂无调用记录。
              </div>
              <template v-else>
              <div class="api-breakdown-list api-breakdown-desktop">
                <div class="api-breakdown-row" v-for="item in apiCallBreakdownRows" :key="item.key">
                  <div class="api-breakdown-detail">
                    <code class="api-breakdown-endpoint">{{ item.path }}</code>
                    <span v-if="item.account" class="api-breakdown-account" :title="item.account">{{ item.account }}</span>
                  </div>
                  <strong>{{ item.count }} 次</strong>
                </div>
              </div>
              <div class="api-breakdown-list api-breakdown-mobile">
                <div class="api-breakdown-row" v-for="item in apiCallFunctionRows" :key="item.key">
                  <div class="api-breakdown-detail">
                    <span class="api-breakdown-function">{{ item.label }}</span>
                    <span v-if="item.account" class="api-breakdown-account" :title="item.account">{{ item.account }}</span>
                  </div>
                  <strong>{{ item.count }} 次</strong>
                </div>
              </div>
              </template>
            </div>
            <div class="dir-actions api-breakdown-modal-actions">
              <button class="button primary" type="button" @click="closeApiBreakdownModal()">关闭</button>
            </div>
          </article>
        </div>

        <div v-if="restartConfirmVisible" class="modal-mask" @click.self="restartConfirmVisible = false">
          <section class="confirm-dialog">
            <div class="confirm-dialog-head">
              <strong>&#30830;&#35748;&#37325;&#21551;</strong>
              <button class="modal-close" type="button" :disabled="restartSubmitting" @click="restartConfirmVisible = false">&times;</button>
            </div>
            <p>&#37325;&#21551; Flowpan &#20250;&#35753;&#39029;&#38754;&#30701;&#26242;&#26029;&#24320;&#65292;&#26381;&#21153;&#24674;&#22797;&#21518;&#20250;&#33258;&#21160;&#21047;&#26032;&#29366;&#24577;&#12290;</p>
            <div class="confirm-dialog-actions">
              <button class="button secondary" type="button" :disabled="restartSubmitting" @click="restartConfirmVisible = false">&#21462;&#28040;</button>
              <button class="button primary" type="button" :disabled="restartSubmitting" @click="confirmRestartApplication()">
                <span v-if="restartSubmitting">&#37325;&#21551;&#20013;</span>
                <span v-else>&#30830;&#35748;&#37325;&#21551;</span>
              </button>
            </div>
          </section>
        </div>

        <div v-if="authSettingsModal" class="modal-mask" @click.self="closeAuthSettingsModal()">
          <section class="dir-modal auth-settings-modal">
            <div class="dir-modal-head">
              <div>
                <strong>登录鉴权</strong>
              </div>
              <button class="modal-close" type="button" :disabled="authSaving" @click="closeAuthSettingsModal()">×</button>
            </div>
            <div class="transfer-form-grid organize-form-grid organize-form-grid-2">
              <label class="plugin-modal-field">
                <span>账号</span>
                <input v-model.trim="authForm.newUsername" class="input" autocomplete="username" />
              </label>
              <label class="plugin-modal-field">
                <span>当前密码</span>
                <input v-model="authForm.currentPassword" class="input" type="password" autocomplete="current-password" />
              </label>
              <label class="plugin-modal-field">
                <span>新密码</span>
                <input v-model="authForm.newPassword" class="input" type="password" autocomplete="new-password" placeholder="留空则不修改密码" />
              </label>
            </div>
            <div class="dir-actions">
              <button class="button secondary" type="button" :disabled="authSaving" @click="closeAuthSettingsModal()">取消</button>
              <button class="button primary" type="button" :disabled="authSaving" @click="saveAuthSettingsFromModal()">
                {{ authSaving ? "保存中" : "保存账号密码" }}
              </button>
            </div>
          </section>
        </div>

      `,
    },
  };
})();
