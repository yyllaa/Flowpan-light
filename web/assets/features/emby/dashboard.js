(function () {
  const defaultStats = {
    enabled: false,
    ready: false,
    user_id: "",
    user_name: "",
    summary: {},
    now_playing: [],
    recent_watched: [],
    recently_added: [],
    error: "",
  };

  const typeLabels = {
    Movie: "\u7535\u5f71",
    Episode: "\u5267\u96c6",
  };

  function pad(value) {
    return String(value || 0).padStart(2, "0");
  }

  function asList(value) {
    return Array.isArray(value) ? value : [];
  }

  function formatEmbyDate(value) {
    if (!value) {
      return "--";
    }
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) {
      return "--";
    }
    const diff = Date.now() - date.getTime();
    if (diff >= 0 && diff < 60 * 60 * 1000) {
      return Math.max(1, Math.floor(diff / (60 * 1000))) + "\u5206\u949f\u524d";
    }
    if (diff >= 0 && diff < 24 * 60 * 60 * 1000) {
      return Math.max(1, Math.floor(diff / (60 * 60 * 1000))) + "\u5c0f\u65f6\u524d";
    }
    return date.getFullYear() + "-" + pad(date.getMonth() + 1) + "-" + pad(date.getDate());
  }

  function embyItemTitle(item) {
    item = item || {};
    if (item.type === "Episode" && item.series_name) {
      const episode = item.season || item.episode ? " S" + pad(item.season) + "E" + pad(item.episode) : "";
      return item.series_name + episode + (item.name ? " · " + item.name : "");
    }
    return item.name || "--";
  }

  function embyItemMeta(item, dateField) {
    item = item || {};
    const parts = [];
    if (typeLabels[item.type]) {
      parts.push(typeLabels[item.type]);
    }
    if (item.year) {
      parts.push(String(item.year));
    }
    const dateText = formatEmbyDate(item[dateField]);
    if (dateText !== "--") {
      parts.push(dateText);
    }
    return parts.join(" · ") || "--";
  }

  window.FlowpanEmbyDashboard = {
    defaultStats,
    computed: {
      dashboardEmby() {
        return this.dashboardStats.emby || defaultStats;
      },
      dashboardEmbyStatusText() {
        const emby = this.dashboardEmby;
        if (!emby.enabled) {
          return "\u672a\u542f\u7528";
        }
        if (emby.error) {
          return emby.error;
        }
        if (!emby.ready) {
          return "\u7b49\u5f85 Emby \u6570\u636e";
        }
        return "";
      },
      dashboardEmbySummaryCards() {
        const summary = this.dashboardEmby.summary || {};
        return [
          { label: "\u7535\u5f71", value: summary.movies || 0 },
          { label: "\u5267\u96c6", value: summary.series || 0 },
          { label: "\u5408\u96c6", value: summary.collections || 0 },
          { label: "\u97f3\u4e50", value: summary.music || 0 },
          { label: "\u5a92\u4f53\u5e93", value: summary.libraries || 0 },
          { label: "\u8fd1 30 \u5929\u64ad\u653e", value: summary.plays_30d || 0 },
        ];
      },
      dashboardEmbyRecentMeta() {
        const items = asList(this.dashboardEmby.recently_added);
        if (!items.length) {
          return "";
        }
        const movies = items.filter((item) => item && item.type === "Movie").length;
        const episodes = items.filter((item) => item && item.type === "Episode").length;
        const parts = [items.length + "\u9879"];
        if (movies) {
          parts.push("\u7535\u5f71 " + movies);
        }
        if (episodes) {
          parts.push("\u5267\u96c6 " + episodes);
        }
        return parts.join(" · ");
      },
      dashboardEmbyWatchedMeta() {
        const items = asList(this.dashboardEmby.recent_watched);
        return items.length ? items.length + "\u9879" : "";
      },
      dashboardEmbyNowPlayingMeta() {
        const items = asList(this.dashboardEmby.now_playing);
        return items.length ? items.length + "\u4e2a\u6b63\u5728\u64ad\u653e" : "";
      },
    },
    methods: {
      formatEmbyDate,
      embyItemTitle,
      embyItemMeta,
      embyPlayState(item) {
        item = item || {};
        const state = item.paused ? "\u6682\u505c" : "\u64ad\u653e\u4e2d";
        return item.progress ? state + " " + item.progress + "%" : state;
      },
    },
    template: `
            <section class="emby-dashboard" :class="{ disabled: !dashboardEmby.enabled }">
              <div class="emby-dashboard-head">
                <div>
                  <span>Emby \u770b\u677f</span>
                  <small v-if="dashboardEmby.enabled && dashboardEmbyStatusText">{{ dashboardEmbyStatusText }}</small>
                </div>
              </div>

              <div v-if="dashboardEmby.enabled && dashboardEmby.ready">
                <div class="emby-dashboard-summary">
                  <div class="emby-dashboard-summary-card" v-for="item in dashboardEmbySummaryCards" :key="item.label">
                    <span>{{ item.label }}</span>
                    <strong>{{ item.value }}</strong>
                  </div>
                </div>

                <div class="emby-dashboard-section">
                  <div class="emby-dashboard-title">
                    <span>\u6b63\u5728\u64ad\u653e</span>
                    <small v-if="dashboardEmbyNowPlayingMeta">{{ dashboardEmbyNowPlayingMeta }}</small>
                  </div>
                  <div v-if="dashboardEmby.now_playing && dashboardEmby.now_playing.length" class="emby-dashboard-list now-playing">
                    <div class="emby-dashboard-row poster-only" v-for="item in dashboardEmby.now_playing" :key="'playing-' + item.id" :title="embyItemTitle(item)">
                      <div class="emby-dashboard-poster">
                        <img v-if="item.image_url" :src="item.image_url" :alt="embyItemTitle(item)" loading="lazy" @error="item.image_url = ''" />
                        <span v-else aria-hidden="true"></span>
                      </div>
                      <div class="emby-dashboard-name">{{ embyItemTitle(item) }}</div>
                      <div class="emby-dashboard-state">{{ embyPlayState(item) }}</div>
                      <div class="emby-dashboard-progress" v-if="item.progress"><span :style="{ width: item.progress + '%' }"></span></div>
                    </div>
                  </div>
                  <div v-else class="emby-dashboard-empty compact">\u6682\u65e0\u6b63\u5728\u64ad\u653e</div>
                </div>

                <div class="emby-dashboard-media-row">
                  <div class="emby-dashboard-section">
                    <div class="emby-dashboard-title">
                      <span>\u6700\u8fd1\u64ad\u653e</span>
                      <small v-if="dashboardEmbyWatchedMeta">{{ dashboardEmbyWatchedMeta }}</small>
                    </div>
                    <div v-if="dashboardEmby.recent_watched && dashboardEmby.recent_watched.length" class="emby-dashboard-list poster-only">
                      <div class="emby-dashboard-row poster-only" v-for="item in dashboardEmby.recent_watched" :key="'watched-' + item.id + item.played_at" :title="embyItemTitle(item)">
                        <div class="emby-dashboard-poster">
                          <img v-if="item.image_url" :src="item.image_url" :alt="embyItemTitle(item)" loading="lazy" @error="item.image_url = ''" />
                          <span v-else aria-hidden="true"></span>
                        </div>
                        <div class="emby-dashboard-name">{{ embyItemTitle(item) }}</div>
                      </div>
                    </div>
                    <div v-else class="emby-dashboard-empty compact">\u6682\u65e0\u6700\u8fd1\u64ad\u653e</div>
                  </div>

                  <div class="emby-dashboard-section">
                    <div class="emby-dashboard-title">
                      <span>\u6700\u8fd1\u5165\u5e93</span>
                      <small v-if="dashboardEmbyRecentMeta">{{ dashboardEmbyRecentMeta }}</small>
                    </div>
                    <div v-if="dashboardEmby.recently_added && dashboardEmby.recently_added.length" class="emby-dashboard-list poster-only">
                      <div class="emby-dashboard-row poster-only" v-for="item in dashboardEmby.recently_added" :key="'added-' + item.id + item.added_at" :title="embyItemTitle(item)">
                        <div class="emby-dashboard-poster">
                          <img v-if="item.image_url" :src="item.image_url" :alt="embyItemTitle(item)" loading="lazy" @error="item.image_url = ''" />
                          <span v-else aria-hidden="true"></span>
                        </div>
                        <div class="emby-dashboard-name">{{ embyItemTitle(item) }}</div>
                      </div>
                    </div>
                    <div v-else class="emby-dashboard-empty">\u6682\u65e0\u6570\u636e</div>
                  </div>
                </div>
              </div>
              <div v-else class="emby-dashboard-empty">{{ dashboardEmbyStatusText }}</div>
            </section>`,
  };
})();
