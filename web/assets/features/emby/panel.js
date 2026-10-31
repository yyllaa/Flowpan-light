(function () {
  function normalizeUserPlaybackMode(value) {
    const mode = String(value || "").trim().toLowerCase();
    return ["redirect", "proxy", "disabled"].includes(mode) ? mode : "inherit";
  }

  function normalizeEmbyUser(user) {
    user = user || {};
    const id = String(user.id || user.Id || user.ID || "").trim();
    return {
      id,
      name: String(user.name || user.Name || id).trim() || id,
      disabled: !!user.disabled,
    };
  }

  function normalizeUserPlaybackRules(rules) {
    const result = [];
    const indexByUserID = new Map();
    (Array.isArray(rules) ? rules : []).forEach((rule) => {
      rule = rule || {};
      const userID = String(rule.user_id || "").trim();
      if (!userID) {
        return;
      }
      const normalized = {
        user_id: userID,
        user_name: String(rule.user_name || "").trim(),
        mode: normalizeUserPlaybackMode(rule.mode),
      };
      const key = userID.toLowerCase();
      if (indexByUserID.has(key)) {
        result[indexByUserID.get(key)] = normalized;
        return;
      }
      indexByUserID.set(key, result.length);
      result.push(normalized);
    });
    return result;
  }

  window.FlowpanEmby = {
    defaultForm: {
      enabled: false,
      target_url: "",
      api_key: "",
      playback_mode: "redirect",
      user_playback_rules: [],
      bypass_lavf_probe: false,
      port: 8081,
      notify_token: "",
      notify_url: "",
      recent_watched_limit: 16,
      recently_added_limit: 16,
    },
    normalizeUserPlaybackRules,
    data() {
      return {
        embyPlaybackUsers: [],
        embyPlaybackUsersLoading: false,
        embyPlaybackUsersError: "",
      };
    },
    computed: {
      embyPlaybackUsersForRules() {
        const users = (Array.isArray(this.embyPlaybackUsers) ? this.embyPlaybackUsers : [])
          .map(normalizeEmbyUser)
          .filter((user) => user.id);
        return users.sort((left, right) => {
          const leftUnavailable = left.disabled ? 1 : 0;
          const rightUnavailable = right.disabled ? 1 : 0;
          if (leftUnavailable !== rightUnavailable) {
            return leftUnavailable - rightUnavailable;
          }
          return left.name.localeCompare(right.name, "zh-CN");
        });
      },
      embyPlaybackRuleCount() {
        return normalizeUserPlaybackRules(this.embyForm && this.embyForm.user_playback_rules)
          .filter((rule) => rule.mode !== "inherit").length;
      },
      embyPlaybackUsersSummary() {
        if (this.embyPlaybackUsersLoading) {
          return "正在读取 Emby 用户";
        }
        const count = this.embyPlaybackUsersForRules.length;
        if (!count) {
          return "尚未读取到用户";
        }
        return `${count} 个用户，${this.embyPlaybackRuleCount} 条独立策略`;
      },
    },
    methods: {
      async loadEmbyPlaybackUsers(options = {}) {
        this.embyPlaybackUsersLoading = true;
        this.embyPlaybackUsersError = "";
        try {
          const payload = await this.requestJSON("/api/emby/users", { timeoutMs: 20000 });
          if (payload.code !== 200 || !Array.isArray(payload.data)) {
            throw new Error(payload.msg || "侦测 Emby 用户失败");
          }
          this.embyPlaybackUsers = payload.data.map(normalizeEmbyUser).filter((user) => user.id);
          this.syncEmbyPlaybackRulesWithUsers();
        } catch (error) {
          this.embyPlaybackUsersError = error.message || "侦测 Emby 用户失败";
          if (!options.quiet) {
            this.showNotice(this.embyPlaybackUsersError, "warning");
          }
        } finally {
          this.embyPlaybackUsersLoading = false;
        }
      },
      syncEmbyPlaybackRulesWithUsers() {
        if (!this.embyForm) {
          return;
        }
        // Do not erase persisted rules while the async Emby user list is still
        // empty or unavailable. A successful non-empty list may prune users
        // that no longer exist on the Emby server.
        if (!Array.isArray(this.embyPlaybackUsers) || this.embyPlaybackUsers.length === 0) {
          return;
        }
        const namesByID = new Map(
          (Array.isArray(this.embyPlaybackUsers) ? this.embyPlaybackUsers : [])
            .map(normalizeEmbyUser)
            .filter((user) => user.id)
            .map((user) => [user.id.toLowerCase(), user.name]),
        );
        this.embyForm.user_playback_rules = normalizeUserPlaybackRules(this.embyForm.user_playback_rules)
          .filter((rule) => namesByID.has(rule.user_id.toLowerCase()))
          .map((rule) => ({
            ...rule,
            user_name: namesByID.get(rule.user_id.toLowerCase()),
          }));
      },
      embyPlaybackModeForUser(userID) {
        const key = String(userID || "").trim().toLowerCase();
        const rule = normalizeUserPlaybackRules(this.embyForm && this.embyForm.user_playback_rules)
          .find((item) => item.user_id.toLowerCase() === key);
        return rule ? normalizeUserPlaybackMode(rule.mode) : "inherit";
      },
      setEmbyPlaybackModeForUser(user, value) {
        const normalizedUser = normalizeEmbyUser(user);
        if (!normalizedUser.id || !this.embyForm) {
          return;
        }
        const key = normalizedUser.id.toLowerCase();
        const mode = normalizeUserPlaybackMode(value);
        const rules = normalizeUserPlaybackRules(this.embyForm.user_playback_rules)
          .filter((rule) => rule.user_id.toLowerCase() !== key);
        if (mode !== "inherit") {
          rules.push({
            user_id: normalizedUser.id,
            user_name: normalizedUser.name,
            mode,
          });
        }
        this.embyForm.user_playback_rules = normalizeUserPlaybackRules(rules);
      },
    },
    navTemplate: `
            <button
              class="nav-item"
              :class="{ active: activeNav === 'emby' }"
              type="button"
              @click="setActiveNav('emby')"
            >
              <span class="nav-main"><span class="nav-icon emby"></span><span class="nav-label">Emby\u4ee3\u7406</span></span>
            </button>`,
    sectionTemplate: `
          <section v-else-if="activeNav === 'emby'" class="config-panel emby-panel">
            <div class="transfer-layout">
              <article class="transfer-card emby-config-card">
                <div class="transfer-card-head compact">
                  <div>
                    <strong>Emby代理</strong>
                    <small>302 / 本地代理</small>
                  </div>
                  <div class="segmented">
                    <button class="segment" :class="{ active: embyForm.enabled }" type="button" @click="embyForm.enabled = true">启用</button>
                    <button class="segment" :class="{ active: !embyForm.enabled }" type="button" @click="embyForm.enabled = false">禁用</button>
                  </div>
                </div>

                <div class="emby-config-grid">
                  <div class="emby-config-main">
                    <label class="emby-field">
                      <span>代理端口</span>
                      <input id="emby-port" v-model.number="embyForm.port" class="input" type="number" min="1" max="65535" step="1" />
                    </label>

                    <label class="emby-field">
                      <span>Webhook 回调 URL</span>
                      <input :value="embyNotifyURL" class="input" type="text" readonly />
                    </label>

                    <label class="emby-field">
                      <span>Webhook 密钥</span>
                      <input v-model.trim="embyForm.notify_token" class="input" type="text" placeholder="可选，填了就校验 token" autocomplete="off" />
                    </label>
				  </div>

                  <div class="emby-config-side">
                    <div class="emby-field settings-control-row">
                      <span>全局播放模式</span>
                      <div class="segmented wide emby-segmented-full">
                        <button class="segment" :class="{ active: embyForm.playback_mode === 'redirect' }" type="button" @click="embyForm.playback_mode = 'redirect'">302</button>
                        <button class="segment" :class="{ active: embyForm.playback_mode === 'proxy' }" type="button" @click="embyForm.playback_mode = 'proxy'">本地代理</button>
                      </div>
                    </div>

                    <div class="emby-field settings-control-row">
                      <span>跳过 Lavf 探测</span>
                      <button class="setting-switch" :class="{ active: embyForm.bypass_lavf_probe }" type="button" role="switch" :aria-checked="embyForm.bypass_lavf_probe" aria-label="跳过 Lavf 探测" @click="embyForm.bypass_lavf_probe = !embyForm.bypass_lavf_probe">
                        <span class="setting-switch-track" aria-hidden="true"></span>
                        <span>{{ embyForm.bypass_lavf_probe ? '开启' : '关闭' }}</span>
                      </button>
                    </div>
				  </div>
                </div>

                <section class="emby-user-playback-card">
                  <div class="emby-user-playback-head">
                    <div>
                      <strong>用户播放策略</strong>
                      <small>{{ embyPlaybackUsersSummary }}</small>
                    </div>
                    <button class="button compact" type="button" :disabled="embyPlaybackUsersLoading" @click="loadEmbyPlaybackUsers()">
                      {{ embyPlaybackUsersLoading ? '读取中' : '刷新用户' }}
                    </button>
                  </div>

                  <div v-if="embyPlaybackUsersError" class="account-alert warning">{{ embyPlaybackUsersError }}</div>
                  <div v-if="embyPlaybackUsersForRules.length" class="emby-user-playback-list">
                    <div v-for="user in embyPlaybackUsersForRules" :key="user.id" class="emby-user-playback-row">
                      <div class="emby-user-playback-user">
                        <strong>{{ user.name }}</strong>
                        <small>{{ user.id }}<template v-if="user.disabled"> · Emby 已禁用</template></small>
                      </div>
                      <select class="input" :value="embyPlaybackModeForUser(user.id)" @change="setEmbyPlaybackModeForUser(user, $event.target.value)">
                        <option value="inherit">继承全局</option>
                        <option value="redirect">302 直链</option>
                        <option value="proxy">本地代理</option>
                        <option value="disabled">禁止播放</option>
                      </select>
                    </div>
                  </div>
                  <div v-else-if="!embyPlaybackUsersLoading" class="emby-user-playback-empty">先配置 Emby 地址和 API Key，再刷新用户。</div>
                </section>

                <div class="transfer-action-bar emby-save-actions">
                  <button class="button primary" type="button" :disabled="embySaving" @click="saveEmbyConfig()">{{ embySaving ? '保存中' : '保存配置' }}</button>
                </div>
              </article>
            </div>
          </section>`,
  };
})();
