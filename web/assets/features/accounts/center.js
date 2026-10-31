(function () {
  "use strict";
  const { createQRCodeLoginFlow } = window.FlowpanPanelUtils;
  const mainQRCodeLoginFlow = createQRCodeLoginFlow({
    timerKey: "pollTimer",
    pollMethod: "pollQRCode",
    intervalGuard() {
      return this.accountLoginActive && this.accountProvider === "115";
    },
    start: {
      tokenKey: "qrToken",
      reset: {
        qrToken: null,
        qrImage: "",
        qrContent: "",
      },
      statusKey: "qrStatus",
      loadingKey: "qrLoading",
      readyStatus: "请使用115扫码",
      successNotice: "二维码已生成，请在 115 中扫码。",
      beforeRequest() {
        return this.saveConfig({ quiet: true });
      },
      request() {
        return this.requestJSON(
          "/api/cloud/login_qrcode?device=" + encodeURIComponent(this.form.DEVICE_TYPE),
        );
      },
      render(data) {
        return this.renderQRCode(data.qrcode || "");
      },
    },
    poll: {
      pollingKey: "qrPolling",
      statusKey: "qrStatus",
      canRun() {
        return !!this.qrToken && !this.qrBinding && !this.qrPolling && !document.hidden && this.accountLoginActive && this.accountProvider === "115";
      },
      request() {
        return this.requestJSON("/api/cloud/check_qrcode", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            uid: this.qrToken.uid,
            time: this.qrToken.time,
            sign: this.qrToken.sign,
          }),
        });
      },
      async handle(data, payload) {
        const status = Number(data.status);
        switch (status) {
          case 0:
            this.qrStatus = "等待确认";
            break;
          case 1:
            this.qrStatus = "扫码成功，等待设备确认";
            break;
          case 2:
            this.qrStatus = "已确认登录，开始写入Cookie";
            this.stopPolling();
            await this.bindDevice();
            break;
          case -1:
            this.qrStatus = "二维码已失效";
            this.stopPolling();
            this.showNotice("二维码已失效，请重新扫码。", "warning");
            break;
          case -2:
            this.qrStatus = "二维码已取消";
            this.stopPolling();
            this.showNotice("登录已取消。", "warning");
            break;
          default:
            if (payload.data.msg) {
              this.qrStatus = String(payload.data.msg);
            }
        }
      },
    },
  });

  window.FlowpanAccountCenter = {
    create({ isAccountRoutePath, cloneForm }) {
      return {
        data() { return {
        loginInfo: null,
        accountProvider: "115",
        accountLoginActive: false,
        accountRouteModalPending: isAccountRoutePath(),
        accountPickerActive: true,
        qrToken: null,
        qrImage: "",
        qrContent: "",
        qrStatus: "等待生成二维码",
        pollTimer: null,
        qrLoading: false,
        qrBinding: false,
        qrPolling: false,
        }; },
        computed: {
      hasLoginInfo() {
        return !!(this.loginInfo && (this.loginInfo.configured || this.loginInfo.user_id));
      },
      accountSummary() {
        if (!this.hasLoginInfo) {
          return "";
        }
        return "账号：" + (this.loginInfo.user_name || this.loginInfo.user_id) +
          "，容量：" + (this.loginInfo.size_used || "--") + " / " + (this.loginInfo.size_total || "--");
      },
      accountProviderTitle() {
        if (this.accountProvider === "sub115Pool") {
          return "115 号池";
        }
        return "115 网盘";
      },
      accountProviderStatusText() {
        if (this.accountProvider === "sub115Pool") {
          return this.hasSub115PoolInfo ? "已配置" : "未登录";
        }
        return this.hasLoginInfo ? "已配置" : "未登录";
      },
      accountProviderSummary() {
        if (this.accountProvider === "sub115Pool") {
          return this.sub115PoolSummary || "号池小号扫码登录";
        }
        return this.hasLoginInfo ? this.accountSummary : "115 扫码登录";
      },
        },
        methods: {
      openAccountDialog() {
        this.accountPickerActive = true;
        this.accountLoginActive = true;
        if (this.loadSub115PoolConfig) {
          void this.safeModuleTask("sub115Pool", () => this.loadSub115PoolConfig({ quiet: true }), { quiet: true });
        }
      },
      setAccountProvider(provider) {
        this.accountProvider = provider === "sub115Pool" ? "sub115Pool" : "115";
      },
      openAccountProvider(provider) {
        const nextProvider = provider === "sub115Pool" ? provider : "115";
        const changed = this.accountProvider !== nextProvider;
        if (changed) {
          this.setAccountProvider(nextProvider);
        }
        this.accountPickerActive = false;
        this.accountLoginActive = true;
        if (this.accountProvider === "115") {
          void this.checkAvailability(false);
        } else if (this.accountProvider === "sub115Pool") {
          if (!changed && this.loadSub115PoolConfig) {
            void this.loadSub115PoolConfig({ quiet: true });
          }
        }
      },
      backAccountPicker() {
        this.accountPickerActive = true;
        this.stopPolling();
        if (this.stopSub115PoolPolling) {
          this.stopSub115PoolPolling();
        }
      },
      closeAccountLogin() {
        this.accountLoginActive = false;
        this.accountPickerActive = true;
        this.stopPolling();
        if (this.stopSub115PoolPolling) {
          this.stopSub115PoolPolling();
        }
      },
      generateExternalAPIToken() {
        const bytes = new Uint8Array(24);
        window.crypto.getRandomValues(bytes);
        this.form.EXTERNAL_API_TOKEN = Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
        this.showNotice("外部 API Token 已生成，保存配置后生效。", "success");
      },
      externalAPIScopes() {
        return String(this.form.EXTERNAL_API_SCOPES || "")
          .split(/[,\s;|]+/)
          .map((value) => value.trim().toLowerCase())
          .filter(Boolean);
      },
      isExternalAPIScopeSelected(scope) {
        return this.externalAPIScopes().includes(scope);
      },
      toggleExternalAPIScope(scope) {
        const normalized = String(scope || "").trim().toLowerCase();
        if (!normalized) return;
        const allowed = ["read", "write", "upload", "delete"];
        if (!allowed.includes(normalized)) return;
        const scopes = this.externalAPIScopes().filter((value) => allowed.includes(value));
        const index = scopes.indexOf(normalized);
        if (index >= 0) {
          scopes.splice(index, 1);
        } else {
          scopes.push(normalized);
        }
        this.form.EXTERNAL_API_SCOPES = allowed.filter((value) => scopes.includes(value)).join(",");
      },
      async bootstrapOpenApi() {
        try {
          const payload = await this.requestJSON("/api/openapi/bootstrap", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ app_id: this.form.M115_APP_ID }),
            timeoutMs: 160000,
          });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "OPENAPI 自动授权失败");
          }
          this.showNotice("OPENAPI 授权成功。", "success");
        } catch (error) {
          this.showNotice("OPENAPI 自动授权失败：" + error.message, "warning");
        } finally {
          try {
            await this.loadCoreConfig();
          } catch (refreshError) {
            // keep the current form when status refresh fails
          }
        }
      },
      async setOpenApiPreference(enabled) {
        enabled = !!enabled;
        if (this.form.USE_OPEN_API === enabled) {
          return;
        }
        this.form.USE_OPEN_API = enabled;
        try {
          await this.saveConfig({ quiet: true, skipBootstrap: true });
          if (enabled) {
            this.showNotice("正在初始化 OpenAPI，请稍候。", "success");
            await this.bootstrapOpenApi();
            return;
          }
          this.showNotice("已切换为 Cookie 模式。", "success");
        } catch (error) {
          this.showNotice((enabled ? "开启 OpenAPI 失败：" : "切换 Cookie 模式失败：") + (error.message || "未知错误"), "warning");
          try {
            await this.loadCoreConfig();
          } catch (refreshError) {
            // keep the local form if status refresh also fails
          }
        }
      },
      resetConfig() {
        if (this.originalForm) {
          this.form = cloneForm(this.originalForm);
          this.showNotice("已恢复到上次读取的配置。", "warning");
        }
      },
      async checkAvailability(forceRefresh = false) {
        const persistedLoginInfo = this.loginInfo && this.loginInfo.configured ? { ...this.loginInfo } : null;
        this.checking = true;
        try {
          const endpoint = forceRefresh ? "/api/cloud/login_info?refresh=1" : "/api/cloud/login_info";
          const payload = await this.requestJSON(endpoint);
          if (payload.code !== 200) {
            this.loginInfo = persistedLoginInfo;
            return;
          }
          this.loginInfo = payload.data || persistedLoginInfo;
        } catch (error) {
          this.loginInfo = persistedLoginInfo;
        } finally {
          this.checking = false;
        }
      },
      async startQRCodeLogin() {
        return mainQRCodeLoginFlow.start(this);
      },
      async renderQRCode(content) {
        this.qrImage = "";
        this.qrContent = "";
        await this.$nextTick();
        const mount = this.$refs.accountCenter?.$refs.qrMount;
        if (mount) {
          mount.innerHTML = "";
        }
        if (!content) {
          return;
        }
        if (/^data:image\//i.test(content)) {
          this.qrImage = content;
          return;
        }
        this.qrContent = content;
        await this.$nextTick();
        if (window.QRCode && this.$refs.accountCenter?.$refs.qrMount) {
          new window.QRCode(this.$refs.accountCenter?.$refs.qrMount, {
            text: content,
            width: 220,
            height: 220,
          });
        }
      },
      startPolling() {
        mainQRCodeLoginFlow.startPolling(this);
      },
      stopPolling() {
        mainQRCodeLoginFlow.stopPolling(this);
      },
      async pollQRCode() {
        return mainQRCodeLoginFlow.poll(this);
      },
      async bindDevice() {
        if (!this.qrToken) {
          return;
        }
        this.qrBinding = true;
        try {
          const payload = await this.requestJSON("/api/cloud/bind_device", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              uid: this.qrToken.uid,
              app: this.form.DEVICE_TYPE,
            }),
          });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "绑定设备失败");
          }
          this.qrStatus = "登录成功，Cookie 已写入";
          this.showNotice("扫码登录成功。", "success");
          await this.checkAvailability(true);
        } catch (error) {
          this.qrStatus = error.message || "绑定设备失败";
          this.showNotice(this.qrStatus, "warning");
        } finally {
          this.qrBinding = false;
        }
      },
        },
      };
    },
    view(vm) {
      return window.FlowpanViewBindings(vm, ["accountLoginActive", "accountPickerActive", "accountProvider", "accountProviderStatusText", "accountProviderSummary", "accountProviderTitle", "checking", "deviceOptions", "form", "hasLoginInfo", "hasSub115PoolInfo", "qrBinding", "qrContent", "qrImage", "qrLoading", "qrStatus", "qrToken", "saving", "sub115PoolAccounts", "sub115PoolChecking", "sub115PoolDeleteError", "sub115PoolDeleteTarget", "sub115PoolDeleting", "sub115PoolLoginAccountId", "sub115PoolQrBinding", "sub115PoolQrContent", "sub115PoolQrImage", "sub115PoolQrLoading", "sub115PoolQrPolling", "sub115PoolQrStatus", "sub115PoolQrToken", "sub115PoolSaving", "sub115PoolSelectedAccount", "sub115PoolSummary"], ["openAccountDialog", "setAccountProvider", "openAccountProvider", "backAccountPicker", "closeAccountLogin", "generateExternalAPIToken", "externalAPIScopes", "isExternalAPIScopeSelected", "toggleExternalAPIScope", "bootstrapOpenApi", "setOpenApiPreference", "resetConfig", "checkAvailability", "startQRCodeLogin", "renderQRCode", "startPolling", "stopPolling", "pollQRCode", "bindDevice", "saveConfig", "loadSub115PoolConfig", "addSub115PoolAccount", "selectSub115PoolAccount", "requestDeleteSub115PoolAccount", "cancelDeleteSub115PoolAccount", "deleteSub115PoolAccount", "startSub115PoolQRCodeLogin", "checkSub115PoolAccount", "saveSub115PoolConfig", "resetSub115PoolConfig"]);
    },
    Component: {
      components: { PluginWindow: window.FlowpanPluginFramework && window.FlowpanPluginFramework.Dialog },
      props: { model: { type: Object, required: true } },
      setup(props) { return props.model; },
      template: `
        <div v-if="accountLoginActive" class="modal-mask" @click.self="closeAccountLogin">
          <section class="account-login-sheet" :class="{ 'account-picker-sheet': accountPickerActive, 'account-pool-empty-sheet': !accountPickerActive && accountProvider === 'sub115Pool' && !sub115PoolAccounts.length }">
            <div class="account-login-head">
              <div v-if="accountPickerActive">
                <strong>添加账号</strong>
                <small>选择账号类型</small>
              </div>
              <div v-else>
                <span v-if="accountProvider !== 'sub115Pool' || sub115PoolAccounts.length" class="account-login-status" :class="{ live: accountProviderStatusText === '已配置' }">{{ accountProviderStatusText }}</span>
                <strong>{{ accountProviderTitle }}</strong>
                <small v-if="accountProvider !== 'sub115Pool' || sub115PoolAccounts.length">{{ accountProviderSummary }}</small>
              </div>
              <div class="account-login-head-actions">
                <button v-if="!accountPickerActive" class="topbar-button" type="button" @click="backAccountPicker()">返回</button>
                <button class="modal-close" type="button" @click="closeAccountLogin">×</button>
              </div>
            </div>

            <template v-if="accountPickerActive">
              <div class="account-provider-grid">
                <button
                  class="account-provider-card"
                  :class="{ active: accountProvider === '115' }"
                  type="button"
                  @click="openAccountProvider('115')"
                >
                  <span class="account-provider-icon">115</span>
                  <span class="account-provider-tag" v-if="hasLoginInfo">已配置</span>
                  <strong>115 网盘</strong>
                  <small>扫码登录 / OpenAPI</small>
                </button>
                <button
                  class="account-provider-card"
                  :class="{ active: accountProvider === 'sub115Pool' }"
                  type="button"
                  @click="openAccountProvider('sub115Pool')"
                >
                  <span class="account-provider-icon">号池</span>
                  <span class="account-provider-tag" v-if="hasSub115PoolInfo">已配置</span>
                  <strong>115 号池</strong>
                  <small>号池小号隔离登录</small>
                </button>
              </div>
            </template>

            <template v-else-if="accountProvider === '115'">
              <div class="account-login-controls">
                <label class="provider-settings-field" for="account-device-type">
                  <span class="provider-settings-label">登录设备</span>
                  <select id="account-device-type" v-model="form.DEVICE_TYPE" class="select">
                    <option v-for="item in deviceOptions" :key="item.value" :value="item.value">
                      {{ item.label }} - {{ item.value }}
                    </option>
                  </select>
                </label>
                <label class="provider-settings-field" for="m115-app-id">
                  <span class="provider-settings-label">115开放平台AppID</span>
                  <input id="m115-app-id" v-model.number="form.M115_APP_ID" class="input" type="number" min="1" step="1" />
                </label>
                <div class="provider-settings-field account-openapi-field">
                  <span class="provider-settings-label">OPENAPI</span>
                  <div class="segmented">
                    <button class="segment" :class="{ active: form.USE_OPEN_API }" type="button" @click="setOpenApiPreference(true)">启用</button>
                    <button class="segment" :class="{ active: !form.USE_OPEN_API }" type="button" @click="setOpenApiPreference(false)">禁用</button>
                  </div>
                </div>
              </div>

              <div class="external-api-panel">
                <div class="external-api-header">
                  <div>
                    <strong>外部 API</strong>
                    <small>给其他项目调用 115 文件能力，独立于 MP 插件密钥。</small>
                  </div>
                  <div class="segmented external-api-switch">
                    <button class="segment" :class="{ active: form.EXTERNAL_API_ENABLED }" type="button" @click="form.EXTERNAL_API_ENABLED = true">启用</button>
                    <button class="segment" :class="{ active: !form.EXTERNAL_API_ENABLED }" type="button" @click="form.EXTERNAL_API_ENABLED = false">禁用</button>
                  </div>
                </div>
                <label class="provider-settings-field external-api-token" for="external-api-token">
                  <span class="provider-settings-label">Token</span>
                  <div class="provider-settings-paired external-api-token-row">
                    <input id="external-api-token" v-model.trim="form.EXTERNAL_API_TOKEN" class="input" type="text" placeholder="建议生成随机 Token" autocomplete="off" />
                    <button class="button soft-blue-button" type="button" @click="generateExternalAPIToken()">生成</button>
                  </div>
                </label>
                <div class="provider-settings-field">
                  <span class="provider-settings-label">权限</span>
                  <div class="external-api-scopes">
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('read') }" type="button" @click="toggleExternalAPIScope('read')">读取</button>
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('write') }" type="button" @click="toggleExternalAPIScope('write')">写入</button>
                    <button class="external-api-scope" :class="{ active: isExternalAPIScopeSelected('upload') }" type="button" @click="toggleExternalAPIScope('upload')">上传</button>
                    <button class="external-api-scope danger" :class="{ active: isExternalAPIScopeSelected('delete') }" type="button" @click="toggleExternalAPIScope('delete')">删除</button>
                  </div>
                </div>
              </div>

              <div class="account-login-main">
                <div class="qr-box account-login-frame">
                  <div v-if="!qrToken && qrStatus === '等待生成二维码'" class="empty-state">等待生成二维码。</div>
                  <img v-else-if="qrImage" :src="qrImage" alt="115 扫码登录二维码" />
                  <div v-else-if="qrContent" ref="qrMount" class="qr-render"></div>
                  <div v-else class="empty-state">未返回二维码内容。</div>
                </div>
                <div class="account-login-live">
                  <div class="account-login-live-title">{{ qrStatus }}</div>
                  <div class="account-login-live-hint">手机 App 确认后自动写入。</div>
                  <div class="button-row account-login-actions">
                    <button class="button primary" type="button" :disabled="qrLoading || qrBinding" @click="startQRCodeLogin()">
                      {{ qrLoading ? "生成中" : (qrToken ? "重新生成" : "生成二维码") }}
                    </button>
                    <button class="button success" type="button" :disabled="checking" @click="checkAvailability(true)">
                      {{ checking ? "检测中" : "检测可用性" }}
                    </button>
                    <button class="button primary" type="button" :disabled="saving" @click="saveConfig()">
                      {{ saving ? "保存中" : "保存配置" }}
                    </button>
                    <button class="button warning" type="button" @click="resetConfig()">重置配置</button>
                  </div>
                </div>
              </div>
            </template>

            <template v-else-if="accountProvider === 'sub115Pool'">
              <div v-if="sub115PoolAccounts.length" class="account-login-controls">
                <label class="provider-settings-field" for="sub115-pool-account">
                  <span class="provider-settings-label">号池小号</span>
                  <select id="sub115-pool-account" v-model="sub115PoolLoginAccountId" class="select">
                    <option v-for="account in sub115PoolAccounts" :key="account.id" :value="account.id">
                      {{ account.name }}{{ account.cookie_configured ? "（已登录）" : "（未登录）" }}
                    </option>
                  </select>
                </label>
                <label v-if="sub115PoolSelectedAccount" class="provider-settings-field" for="sub115-pool-device">
                  <span class="provider-settings-label">登录设备</span>
                  <select id="sub115-pool-device" v-model="sub115PoolSelectedAccount.device" class="select">
                    <option v-for="item in deviceOptions" :key="item.value" :value="item.value">
                      {{ item.label }} - {{ item.value }}
                    </option>
                  </select>
                </label>
                <label v-if="sub115PoolSelectedAccount" class="provider-settings-field" for="sub115-pool-receive">
                  <span class="provider-settings-label">接收目录</span>
                  <input id="sub115-pool-receive" v-model.trim="sub115PoolSelectedAccount.receive_path" class="input" type="text" autocomplete="off" />
                </label>
              </div>

              <div v-if="!sub115PoolAccounts.length" class="sub115-pool-empty" role="status">
                <p>还没有号池小号，请先添加。</p>
                <button class="button primary" type="button" @click="addSub115PoolAccount()">+ 小号</button>
              </div>
              <div v-else class="account-login-main">
                <div class="qr-box account-login-frame">
                  <div v-if="!sub115PoolQrToken && sub115PoolQrStatus === '等待生成二维码'" class="empty-state">等待生成二维码。</div>
                  <img v-else-if="sub115PoolQrImage" :src="sub115PoolQrImage" alt="115 号池扫码登录二维码" />
                  <div v-else-if="sub115PoolQrContent" ref="sub115PoolQrMount" class="qr-render"></div>
                  <div v-else class="empty-state">未返回二维码内容。</div>
                </div>
                <div class="account-login-live">
                  <div class="account-login-live-title">{{ sub115PoolQrStatus }}</div>
                  <div class="account-login-live-hint">{{ sub115PoolSummary }}</div>
                  <div class="button-row account-login-actions">
                    <button class="button" type="button" @click="addSub115PoolAccount()">+ 小号</button>
                    <button class="button primary" type="button" :disabled="sub115PoolQrLoading || sub115PoolQrBinding || !sub115PoolSelectedAccount" @click="startSub115PoolQRCodeLogin(sub115PoolSelectedAccount)">
                      {{ sub115PoolQrLoading ? "生成中" : (sub115PoolQrToken ? "重新生成" : "生成二维码") }}
                    </button>
                    <button class="button success" type="button" :disabled="sub115PoolChecking === (sub115PoolSelectedAccount && sub115PoolSelectedAccount.id) || !sub115PoolSelectedAccount" @click="checkSub115PoolAccount(sub115PoolSelectedAccount)">
                      {{ sub115PoolChecking === (sub115PoolSelectedAccount && sub115PoolSelectedAccount.id) ? "检测中" : "检测可用性" }}
                    </button>
                    <button class="button danger" type="button" :disabled="sub115PoolSaving || sub115PoolDeleting || sub115PoolQrLoading || sub115PoolQrBinding || sub115PoolQrPolling || !!sub115PoolChecking || !sub115PoolSelectedAccount" @click="requestDeleteSub115PoolAccount(sub115PoolSelectedAccount)">删除小号</button>
                    <button class="button primary" type="button" :disabled="sub115PoolSaving" @click="saveSub115PoolConfig()">
                      {{ sub115PoolSaving ? "保存中" : "保存号池" }}
                    </button>
                  </div>
                </div>
              </div>
            </template>
          </section>
        </div>

        <plugin-window v-if="sub115PoolDeleteTarget" title="删除小号" compact @close="cancelDeleteSub115PoolAccount()">
          <p>确认删除 {{ sub115PoolDeleteTarget.name }}？</p>
          <p class="ph-hint">移除该小号的本地登录配置和关联绑定。</p>
          <p v-if="sub115PoolDeleteError" class="ph-error" role="alert">{{ sub115PoolDeleteError }}</p>
          <template #footer>
            <span></span>
            <div class="px-actions">
              <button class="ph-button" type="button" :disabled="sub115PoolDeleting" @click="cancelDeleteSub115PoolAccount()">取消</button>
              <button class="ph-button ph-danger-text" type="button" :disabled="sub115PoolDeleting" @click="deleteSub115PoolAccount()">{{ sub115PoolDeleting ? "删除中" : "确认删除" }}</button>
            </div>
          </template>
        </plugin-window>

      `,
    },
  };
})();
