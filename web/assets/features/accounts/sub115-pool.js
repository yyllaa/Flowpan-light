(function () {
  const { clonePlain, normalizeLoginDevice, createQRCodeLoginFlow } = window.FlowpanPanelUtils;

  function newPoolAccountID() {
    return "sub115-" + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2, 8);
  }

  function cleanPath(value) {
    const text = String(value || "").trim().replace(/\\+/g, "/");
    if (!text || text === "/") {
      return "/FlowpanSub115";
    }
    return text.startsWith("/") ? text : "/" + text;
  }

  function normalizeAccount(account, index) {
    const source = account || {};
    return {
      id: String(source.id || "").trim() || newPoolAccountID(),
      name: String(source.name || "").trim() || "小号" + (index + 1),
      enabled: source.enabled !== false,
      device: normalizeLoginDevice(source.device),
      receive_path: cleanPath(source.receive_path),
      receive_cid: Number(source.receive_cid || 0) || 0,
      user_id: Number(source.user_id || 0) || 0,
      user_name: String(source.user_name || "").trim(),
      cookie_configured: !!source.cookie_configured,
    };
  }

  function normalizeRule(rule, accounts, index) {
    const source = rule || {};
    return {
      emby_user_id: String(source.emby_user_id || "").trim(),
      emby_user_name: String(source.emby_user_name || "").trim() || "Emby用户" + (index + 1),
      account_id: String(source.account_id || (accounts[0] && accounts[0].id) || "").trim(),
      enabled: source.enabled !== false,
    };
  }

  function normalizeConfig(data) {
    const accounts = (Array.isArray(data && data.accounts) ? data.accounts : []).map(normalizeAccount);
    const rules = (Array.isArray(data && data.rules) ? data.rules : [])
      .map((rule, index) => normalizeRule(rule, accounts, index))
      .filter((rule) => rule.emby_user_id && rule.account_id);
    return { accounts, rules };
  }

  function normalizeEmbyUser(user) {
    const source = user || {};
    const id = String(source.id || source.Id || "").trim();
    return {
      id,
      name: String(source.name || source.Name || id).trim() || id,
      disabled: !!source.disabled,
    };
  }

  const qrFlow = createQRCodeLoginFlow({
    timerKey: "sub115PoolPollTimer",
    pollMethod: "pollSub115PoolQRCode",
    intervalGuard() {
      return (this.activeNav === "sub115Pool" || this.accountProvider === "sub115Pool") && !!this.sub115PoolLoginAccountId;
    },
    start: {
      tokenKey: "sub115PoolQrToken",
      reset: { sub115PoolQrToken: null, sub115PoolQrImage: "", sub115PoolQrContent: "" },
      statusKey: "sub115PoolQrStatus",
      loadingKey: "sub115PoolQrLoading",
      readyStatus: "请使用115扫码登录当前小号",
      successNotice: "号池二维码已生成。",
      beforeRequest() {
        return this.saveSub115PoolConfig({ quiet: true });
      },
      request() {
        const account = this.sub115PoolSelectedAccount;
        if (!account) {
          throw new Error("请先选择小号");
        }
        const params = new URLSearchParams({ account_id: account.id, device: normalizeLoginDevice(account.device) });
        return this.requestJSON("/api/sub115/pool/login_qrcode?" + params.toString());
      },
      render(data) {
        return this.renderSub115PoolQRCode((data && data.qrcode) || "");
      },
    },
    poll: {
      pollingKey: "sub115PoolQrPolling",
      statusKey: "sub115PoolQrStatus",
      canRun() {
        return !this.sub115PoolDeleteTarget && !this.sub115PoolDeleting && !!this.sub115PoolQrToken && !this.sub115PoolQrBinding && !this.sub115PoolQrPolling && !document.hidden &&
          (this.activeNav === "sub115Pool" || (this.accountLoginActive && this.accountProvider === "sub115Pool"));
      },
      request() {
        return this.requestJSON("/api/sub115/pool/check_qrcode", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            uid: this.sub115PoolQrToken.uid,
            time: this.sub115PoolQrToken.time,
            sign: this.sub115PoolQrToken.sign,
          }),
        });
      },
      async handle(data, payload) {
        const status = Number(data.status);
        if (status === 0) {
          this.sub115PoolQrStatus = "等待确认";
        } else if (status === 1) {
          this.sub115PoolQrStatus = "扫码成功，等待设备确认";
        } else if (status === 2) {
          this.sub115PoolQrStatus = "已确认登录，开始写入当前小号";
          this.stopSub115PoolPolling();
          await this.bindSub115PoolDevice();
        } else if (status === -1) {
          this.sub115PoolQrStatus = "二维码已失效";
          this.stopSub115PoolPolling();
          this.showNotice("号池二维码已失效。", "warning");
        } else if (status === -2) {
          this.sub115PoolQrStatus = "二维码已取消";
          this.stopSub115PoolPolling();
          this.showNotice("号池登录已取消。", "warning");
        } else if (payload.data && payload.data.msg) {
          this.sub115PoolQrStatus = String(payload.data.msg);
        }
      },
    },
  });

  window.FlowpanSub115Pool = {
    data() {
      return {
        sub115PoolLoading: false,
        sub115PoolSaving: false,
        sub115PoolChecking: "",
        sub115PoolDeleteTarget: null,
        sub115PoolDeleting: false,
        sub115PoolDeleteError: "",
        sub115PoolConfig: { accounts: [], rules: [] },
        sub115PoolLoginAccountId: "",
        sub115PoolQrLoading: false,
        sub115PoolQrBinding: false,
        sub115PoolQrPolling: false,
        sub115PoolQrToken: null,
        sub115PoolQrImage: "",
        sub115PoolQrContent: "",
        sub115PoolQrStatus: "等待生成二维码",
        sub115PoolPollTimer: null,
        sub115PoolLoginInfoByID: {},
        sub115PoolEmbyUsers: [],
        sub115PoolEmbyLoading: false,
        sub115PoolEmbyError: "",
      };
    },
    computed: {
      sub115PoolAccounts() {
        return (this.sub115PoolConfig && this.sub115PoolConfig.accounts) || [];
      },
      sub115PoolLoggedAccounts() {
        return this.sub115PoolAccounts.filter((account) => account && account.enabled && account.cookie_configured);
      },
      sub115PluginAccounts() {
        return this.sub115PoolLoggedAccounts.map((account) => ({
          ...account,
          plugin_value: account.id === "legacy-sub115" ? "sub115" : "pool:" + account.id,
        }));
      },
      sub115PoolRules() {
        return (this.sub115PoolConfig && this.sub115PoolConfig.rules) || [];
      },
      sub115PoolActiveEmbyUsers() {
        return (this.sub115PoolEmbyUsers || []).filter((user) => user.id && !user.disabled);
      },
      sub115PoolEmbySummary() {
        if (this.sub115PoolEmbyLoading) {
          return "正在侦测 Emby 用户…";
        }
        if (this.sub115PoolEmbyError) {
          return this.sub115PoolEmbyError;
        }
        const count = this.sub115PoolActiveEmbyUsers.length;
        return count ? "已侦测 " + count + " 个 Emby 用户" : "未侦测到 Emby 用户";
      },
      sub115PoolSelectedAccount() {
        return this.sub115PoolAccounts.find((item) => item.id === this.sub115PoolLoginAccountId) || this.sub115PoolAccounts[0] || null;
      },
      hasSub115PoolInfo() {
        return this.sub115PoolAccounts.some((account) => !!account.cookie_configured);
      },
      sub115PoolSummary() {
        const account = this.sub115PoolSelectedAccount;
        if (!account) {
          return "先在右上角“账号”里添加并登录小号";
        }
        return account.cookie_configured
          ? "当前：" + account.name + (account.user_name || account.user_id ? " / " + (account.user_name || account.user_id) : "")
          : "当前：" + account.name + "，未登录";
      },
    },
    methods: {
      async loadSub115PoolConfig(options = {}) {
        this.sub115PoolLoading = true;
        try {
          const payload = await this.requestJSON("/api/sub115/pool", { timeoutMs: 15000 });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "读取号池配置失败");
          }
          this.sub115PoolConfig = normalizeConfig(payload.data);
          if (!this.sub115PoolLoginAccountId && this.sub115PoolAccounts[0]) {
            this.sub115PoolLoginAccountId = this.sub115PoolAccounts[0].id;
          }
          void this.loadSub115PoolEmbyUsers({ quiet: true });
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "读取号池配置失败", "warning");
          }
          throw error;
        } finally {
          this.sub115PoolLoading = false;
        }
      },
      async loadSub115PoolEmbyUsers(options = {}) {
        this.sub115PoolEmbyLoading = true;
        this.sub115PoolEmbyError = "";
        try {
          const payload = await this.requestJSON("/api/emby/users", { timeoutMs: 20000 });
          if (payload.code !== 200 || !Array.isArray(payload.data)) {
            throw new Error(payload.msg || "侦测 Emby 用户失败");
          }
          this.sub115PoolEmbyUsers = payload.data.map(normalizeEmbyUser).filter((user) => user.id);
          this.syncSub115PoolRulesWithEmbyUsers();
        } catch (error) {
          this.sub115PoolEmbyUsers = [];
          this.sub115PoolEmbyError = (error && error.message) || "侦测 Emby 用户失败";
          if (!options.quiet) {
            this.showNotice(this.sub115PoolEmbyError, "warning");
          }
        } finally {
          this.sub115PoolEmbyLoading = false;
        }
      },
      syncSub115PoolRulesWithEmbyUsers() {
        const usersByID = new Map(this.sub115PoolActiveEmbyUsers.map((user) => [user.id, user]));
        const accounts = this.sub115PoolLoggedAccounts;
        if (!accounts.length || !this.sub115PoolRules.length) {
          return;
        }
        const defaultAccountID = (accounts[0] && accounts[0].id) || "";
        const allowedAccountIDs = new Set(accounts.map((account) => account.id));
        const rules = this.sub115PoolRules.map((rule) => {
          const next = { ...rule };
          const user = usersByID.get(String(next.emby_user_id || "").trim());
          if (user) {
            next.emby_user_name = next.emby_user_name || user.name;
          }
          if ((!next.account_id || !allowedAccountIDs.has(next.account_id)) && defaultAccountID) {
            next.account_id = defaultAccountID;
          }
          return next;
        });
        this.sub115PoolConfig.rules = rules;
      },
      setSub115PoolRuleEmbyUser(rule, embyUserID) {
        rule.emby_user_id = String(embyUserID || "").trim();
        const user = this.sub115PoolEmbyUsers.find((item) => item.id === rule.emby_user_id);
        if (user) {
          rule.emby_user_name = user.name;
        }
      },
      async saveSub115PoolConfig(options = {}) {
        this.sub115PoolSaving = true;
        try {
          const payload = await this.requestJSON("/api/sub115/pool", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(normalizeConfig(this.sub115PoolConfig || {})),
            timeoutMs: 15000,
          });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "保存号池规则失败");
          }
          this.sub115PoolConfig = normalizeConfig(payload.data);
          if (!this.sub115PoolLoginAccountId && this.sub115PoolAccounts[0]) {
            this.sub115PoolLoginAccountId = this.sub115PoolAccounts[0].id;
          }
          if (!options.quiet) {
            this.showNotice("号池规则已保存。", "success");
          }
          return this.sub115PoolConfig;
        } catch (error) {
          if (!options.quiet) {
            this.showNotice(error.message || "保存号池规则失败", "warning");
          }
          throw error;
        } finally {
          this.sub115PoolSaving = false;
        }
      },
      addSub115PoolAccount() {
        const account = normalizeAccount({}, this.sub115PoolAccounts.length);
        this.sub115PoolConfig.accounts = [...this.sub115PoolAccounts, account];
        this.sub115PoolLoginAccountId = account.id;
        this.syncSub115PoolRulesWithEmbyUsers();
      },
      removeSub115PoolAccount(index) {
        const account = this.sub115PoolAccounts[index];
        if (!account) {
          return;
        }
        this.sub115PoolConfig.accounts = this.sub115PoolAccounts.filter((_, itemIndex) => itemIndex !== index);
        this.sub115PoolConfig.rules = this.sub115PoolRules.filter((rule) => rule.account_id !== account.id);
        if (this.sub115PoolLoginAccountId === account.id) {
          this.sub115PoolLoginAccountId = this.sub115PoolAccounts[0] ? this.sub115PoolAccounts[0].id : "";
          this.stopSub115PoolPolling();
        }
      },
      removeSub115PoolAccountByID(accountID) {
        const index = this.sub115PoolAccounts.findIndex((account) => account.id === accountID);
        if (index >= 0) {
          this.removeSub115PoolAccount(index);
        }
      },
      requestDeleteSub115PoolAccount(account) {
        if (!account || this.sub115PoolSaving || this.sub115PoolDeleting || this.sub115PoolQrLoading || this.sub115PoolQrBinding || this.sub115PoolQrPolling || this.sub115PoolChecking) return;
        this.sub115PoolDeleteTarget = { id: account.id, name: account.name };
        this.sub115PoolDeleteError = "";
      },
      cancelDeleteSub115PoolAccount() {
        if (this.sub115PoolDeleting) return;
        this.sub115PoolDeleteTarget = null;
        this.sub115PoolDeleteError = "";
      },
      async deleteSub115PoolAccount() {
        const id = this.sub115PoolDeleteTarget && this.sub115PoolDeleteTarget.id;
        if (!id || this.sub115PoolDeleting || this.sub115PoolSaving) return;
        if (!this.sub115PoolAccounts.some((account) => account.id === id)) {
          this.cancelDeleteSub115PoolAccount();
          return;
        }
        const before = clonePlain(this.sub115PoolConfig);
        const selected = this.sub115PoolLoginAccountId;
        const wasPolling = !!this.sub115PoolPollTimer;
        const wasSelected = this.sub115PoolSelectedAccount && this.sub115PoolSelectedAccount.id === id;
        this.sub115PoolDeleting = true;
        this.sub115PoolDeleteError = "";
        try {
          this.removeSub115PoolAccountByID(id);
          await this.saveSub115PoolConfig({ quiet: true });
          const info = { ...this.sub115PoolLoginInfoByID };
          delete info[id];
          this.sub115PoolLoginInfoByID = info;
          if (wasSelected) {
            this.sub115PoolQrToken = null;
            this.sub115PoolQrImage = "";
            this.sub115PoolQrContent = "";
            this.sub115PoolQrStatus = "等待生成二维码";
          }
          this.sub115PoolDeleteTarget = null;
          this.showNotice("号池小号已删除。", "success");
        } catch (error) {
          this.sub115PoolConfig = before;
          this.sub115PoolLoginAccountId = selected;
          if (wasPolling) qrFlow.startPolling(this);
          this.sub115PoolDeleteError = (error && error.message) || "删除号池小号失败";
        } finally {
          this.sub115PoolDeleting = false;
        }
      },
      addSub115PoolRule() {
        const accounts = this.sub115PoolLoggedAccounts;
        if (!accounts.length) {
          this.showNotice("请先在右上角“账号”里添加并登录小号。", "warning");
          return;
        }
        const used = new Set(this.sub115PoolRules.map((rule) => String(rule.emby_user_id || "").trim()).filter(Boolean));
        const user = this.sub115PoolActiveEmbyUsers.find((item) => !used.has(item.id)) || this.sub115PoolActiveEmbyUsers[0] || {};
        this.sub115PoolConfig.rules = [
          ...this.sub115PoolRules,
          normalizeRule({
            emby_user_id: user.id || "",
            emby_user_name: user.name || "",
            account_id: accounts[0] && accounts[0].id,
          }, accounts, this.sub115PoolRules.length),
        ];
      },
      removeSub115PoolRule(index) {
        this.sub115PoolConfig.rules = this.sub115PoolRules.filter((_, itemIndex) => itemIndex !== index);
      },
      async deleteSub115PoolRule(index) {
        const before = clonePlain(this.sub115PoolConfig);
        this.removeSub115PoolRule(index);
        try {
          await this.saveSub115PoolConfig({ quiet: true });
          this.showNotice("Emby 绑定已删除。", "success");
        } catch (error) {
          this.sub115PoolConfig = before;
          this.showNotice((error && error.message) || "删除 Emby 绑定失败", "warning");
        }
      },
      sub115PoolAccountStatus(account) {
        const info = account && this.sub115PoolLoginInfoByID[account.id];
        if (info && info.verified) {
          return "已验证" + (info.user_name || info.user_id ? " / " + (info.user_name || info.user_id) : "");
        }
        if (account && account.cookie_configured) {
          return "已保存Cookie" + (account.user_name || account.user_id ? " / " + (account.user_name || account.user_id) : "");
        }
        return "未登录";
      },
      sub115PoolAccountBindCount(accountID) {
        return this.sub115PoolRules.filter((rule) => rule.account_id === accountID).length;
      },
      applySub115PoolReceiveDir(index, targetPath, item) {
        const itemIndex = Number.parseInt(index, 10);
        if (!Number.isInteger(itemIndex) || !this.sub115PoolAccounts[itemIndex]) {
          return;
        }
        const accounts = this.sub115PoolAccounts.map((account) => ({ ...account }));
        accounts[itemIndex].receive_path = cleanPath(targetPath);
        accounts[itemIndex].receive_cid = Number((item && (item.id_text || item.id)) || 0) || 0;
        this.sub115PoolConfig.accounts = accounts;
      },
      async checkSub115PoolAccount(account) {
        if (!account) {
          return;
        }
        this.sub115PoolChecking = account.id;
        const accountLabel = account.name || "小号";
        this.sub115PoolQrStatus = "正在检测 " + accountLabel + " 可用性…";
        try {
          await this.saveSub115PoolConfig({ quiet: true });
          const params = new URLSearchParams({ account_id: account.id, refresh: "1" });
          const payload = await this.requestJSON("/api/sub115/pool/login_info?" + params.toString(), { timeoutMs: 60000 });
          if (payload.code !== 200) {
            throw new Error(payload.msg || "检测失败");
          }
          const info = payload.data || {};
          this.sub115PoolLoginInfoByID = { ...(this.sub115PoolLoginInfoByID || {}), [account.id]: info };
          this.sub115PoolConfig.accounts = this.sub115PoolAccounts.map((item) => item.id === account.id ? {
            ...item,
            user_id: Number(info.user_id || item.user_id || 0) || 0,
            user_name: String(info.user_name || item.user_name || "").trim(),
            cookie_configured: item.cookie_configured || !!info.user_id,
          } : item);
          this.sub115PoolQrStatus = info.verified ? accountLabel + " 可用" : accountLabel + " 已保存但未通过在线验证";
          this.showNotice(info.verified ? "小号可用。" : "小号已保存但未通过在线验证。", info.verified ? "success" : "warning");
        } catch (error) {
          const message = (error && error.message) || "小号检测失败";
          this.sub115PoolQrStatus = message;
          this.showNotice(message, "warning");
        } finally {
          this.sub115PoolChecking = "";
        }
      },
      async startSub115PoolQRCodeLogin(account) {
        if (!account) {
          return;
        }
        account.device = normalizeLoginDevice(account.device);
        this.sub115PoolLoginAccountId = account.id;
        return qrFlow.start(this);
      },
      async renderSub115PoolQRCode(content) {
        this.sub115PoolQrImage = "";
        this.sub115PoolQrContent = "";
        await this.$nextTick();
        const mount = this.$refs.accountCenter?.$refs.sub115PoolQrMount;
        if (mount) {
          mount.innerHTML = "";
        }
        if (!content) {
          return;
        }
        if (/^data:image\//i.test(content)) {
          this.sub115PoolQrImage = content;
          return;
        }
        this.sub115PoolQrContent = content;
        await this.$nextTick();
        if (window.QRCode && this.$refs.accountCenter?.$refs.sub115PoolQrMount) {
          new window.QRCode(this.$refs.accountCenter?.$refs.sub115PoolQrMount, { text: content, width: 180, height: 180 });
        }
      },
      stopSub115PoolPolling() {
        qrFlow.stopPolling(this);
      },
      async pollSub115PoolQRCode() {
        return qrFlow.poll(this);
      },
      async bindSub115PoolDevice() {
        if (!this.sub115PoolQrToken || !this.sub115PoolLoginAccountId) {
          return;
        }
        const account = this.sub115PoolSelectedAccount;
        this.sub115PoolQrBinding = true;
        try {
          const payload = await this.requestJSON("/api/sub115/pool/bind_device", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              account_id: this.sub115PoolLoginAccountId,
              uid: this.sub115PoolQrToken.uid,
              app: account ? normalizeLoginDevice(account.device) : "alipaymini",
            }),
          });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "绑定设备失败");
          }
          this.sub115PoolQrStatus = "登录成功，当前小号已写入";
          this.showNotice("号池小号登录成功。", "success");
          await this.loadSub115PoolConfig({ quiet: true });
          const updated = this.sub115PoolAccounts.find((item) => item.id === this.sub115PoolLoginAccountId);
          if (updated) {
            await this.checkSub115PoolAccount(updated);
          }
        } catch (error) {
          this.sub115PoolQrStatus = error.message || "绑定设备失败";
          this.showNotice(this.sub115PoolQrStatus, "warning");
        } finally {
          this.sub115PoolQrBinding = false;
        }
      },
    },
    sectionTemplate: `
          <section v-else-if="activeNav === 'sub115Pool'" class="config-panel sub115-pool-panel">
            <div class="transfer-layout sub115-pool-layout">
              <section class="account-center-section">
                <div class="account-center-head">
                  <div>
                    <strong>账号中心</strong>
                    <small>统一管理 115 和 115 小号池登录，登录状态与原有功能共用。</small>
                  </div>
                  <button class="button primary" type="button" @click="openAccountDialog()">管理登录</button>
                </div>
                <div class="account-center-grid">
                  <article class="account-center-card" :class="{ active: hasLoginInfo }">
                    <div class="account-center-card-head">
                      <strong>115 主账号</strong>
                      <span class="account-center-status" :class="{ ok: hasLoginInfo }">{{ hasLoginInfo ? "已登录" : "未登录" }}</span>
                    </div>
                    <small>{{ hasLoginInfo ? accountSummary : "用于 STRM、转存和整理" }}</small>
                    <button class="button" type="button" @click="openAccountProvider('115')">{{ hasLoginInfo ? "重新登录" : "扫码登录" }}</button>
                  </article>
                  <article class="account-center-card" :class="{ active: sub115PoolLoggedAccounts.length }">
                    <div class="account-center-card-head">
                      <strong>115 小号池</strong>
                      <span class="account-center-status" :class="{ ok: sub115PoolLoggedAccounts.length }">{{ sub115PoolLoggedAccounts.length ? (sub115PoolLoggedAccounts.length + " 个已登录") : "未登录" }}</span>
                    </div>
                    <small>小号隔离登录和独立 Cookie</small>
                    <button class="button" type="button" @click="openAccountProvider('sub115Pool')">管理小号</button>
                  </article>
                </div>
              </section>
            </div>
          </section>`,
  };
})();
