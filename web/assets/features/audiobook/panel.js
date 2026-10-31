(function () {
  const { responseOK: panelResponseOK, pagination } = window.FlowpanPanelUtils;
  const audiobookAPI = "/api/audiobooks";
  const audiobookChapterPageSize = 200;
  const audiobookManagerChapterPageSize = 100;
  const audiobookManagerFilePageSize = 50;
  const audiobookChapterRequests = new Map();
  const collectionModules = new Set(["library", "authors", "series", "listening"]);

  function responseOK(payload, fallback) {
    if (payload && Object.prototype.hasOwnProperty.call(payload, "ok")) {
      if (!payload.ok) throw new Error(payload.message || payload.msg || fallback || "请求失败");
      return payload.data == null ? {} : payload.data;
    }
    return panelResponseOK(payload, fallback);
  }

  function asArray(value) {
    return Array.isArray(value) ? value : [];
  }

  function entityID(value) {
    if (!value || typeof value !== "object") return "";
    const id = value.id == null
      ? value.track_id == null
        ? value.book_id == null ? value.chapter_id : value.book_id
        : value.track_id
      : value.id;
    return id == null ? "" : String(id);
  }

  function finiteNumber() {
    for (let index = 0; index < arguments.length; index += 1) {
      if (arguments[index] == null || arguments[index] === "") continue;
      const value = Number(arguments[index]);
      if (Number.isFinite(value)) return value;
    }
    return 0;
  }

  function clamp(value, minimum, maximum) {
    return Math.min(Math.max(value, minimum), maximum);
  }

  function splitAudiobookValues(value) {
    if (Array.isArray(value)) return value.map((item) => String(item || "").trim()).filter(Boolean);
    return String(value || "").split(/[,，;；\n]+/).map((item) => item.trim()).filter(Boolean);
  }

  function audiobookManagerPage(data, keys, page, pageSize) {
    const source = data && typeof data === "object" && !Array.isArray(data) ? data : {};
    let values = Array.isArray(data) ? data : [];
    for (const key of keys) {
      if (Array.isArray(source[key])) {
        values = source[key];
        break;
      }
    }
    const items = values.slice(0, pageSize);
    const totalValue = source.total == null ? source.count : source.total;
    const totalKnown = totalValue != null && totalValue !== "" && Number.isFinite(Number(totalValue));
    const currentPage = Number(source.page) > 0 ? Math.floor(Number(source.page)) : page;
    const next = source.next || source.next_cursor || "";
    const hasNext = totalKnown ? currentPage * pageSize < Number(totalValue) : !!next || values.length >= pageSize;
    const visible = (currentPage - 1) * pageSize + items.length;
    return {
      items,
      page: currentPage,
      total: totalKnown ? Math.max(Number(totalValue), visible) : visible + (hasNext ? 1 : 0),
      totalKnown,
      hasNext,
    };
  }

  function defaultAudiobookManagerForm() {
    return {
      title: "",
      subtitle: "",
      author: "",
      year: "",
      series: "",
      series_index: "0",
      description: "",
      genres: "",
      tags: "",
      narrator: "",
      isbn: "",
      asin: "",
      publisher: "",
      language: "",
      adult: false,
      abridged: false,
    };
  }

  function defaultAudiobookConfig() {
    return {
      enabled: false,
      root: "",
      scan_interval_minutes: 20,
 cloud_enabled: false, cloud_path: "",
      show_authors: true,
    };
  }

  function normalizeAudiobookConfig(config) {
    const source = config && typeof config === "object" ? config : {};
    const interval = Math.round(Number(source.scan_interval_minutes));
    return {
      ...defaultAudiobookConfig(),
      ...source,
      enabled: !!source.enabled,
      root: String(source.root || ""),
 cloud_enabled: !!source.cloud_enabled, cloud_path: String(source.cloud_path || ""),
      scan_interval_minutes: Number.isFinite(interval) ? clamp(interval, 5, 1440) : 20,
      show_authors: source.show_authors !== false,
    };
  }

  function itemList(data, module) {
    if (Array.isArray(data)) return data;
    if (Array.isArray(data.items)) return data.items;
    const keys = {
      library: "books",
      authors: "authors",
      series: "series",
      listening: "books",
    };
    return asArray(data[keys[module]]);
  }

  window.FlowpanAudiobookPanel = {
    navTemplate: `
            <button
              class="nav-item"
              :class="{ active: activeNav === 'audiobook' }"
              type="button"
              @click="setActiveNav('audiobook')"
            >
              <span class="nav-main"><span class="nav-icon audiobook"></span><span class="nav-label">有声书</span></span>
            </button>`,
    data() {
      return {
        audiobookModule: "library",
        audiobookViewMode: "grid",
        audiobookItems: [],
        audiobookQuery: "",
        audiobookSearchOpen: false,
        audiobookPage: 1,
        audiobookPageSize: 24,
        audiobookTotal: 0,
        audiobookTotalKnown: false,
        audiobookNextCursor: "",
        audiobookPageCursors: { 1: "" },
        audiobookListLoaded: false,
        audiobookListRequestID: 0,
        audiobookListRequestKey: "",
        audiobookCollectionFilter: null,
        audiobookBusy: {},

        audiobookBookDialogOpen: false,
        audiobookDetailDialogOpen: false,
        audiobookDetailLoading: false,
        audiobookDetailLoaded: false,
        audiobookDetailRequestID: 0,
        audiobookSelectedBook: null,
        audiobookSelectedChapters: [],
        audiobookChapterPage: 1,
        audiobookChapterTotal: 0,
        audiobookChapterNextCursor: "",
        audiobookChapterPageCursors: { 1: "" },

        audiobookManagerTab: "details",
        audiobookManagerForm: defaultAudiobookManagerForm(),
        audiobookManagerFormBaseline: "",
        audiobookManagerError: "",
        audiobookManagerRequestID: 0,
        audiobookManagerChapters: [],
        audiobookManagerChapterDrafts: {},
        audiobookManagerChapterPage: 1,
        audiobookManagerChapterTotal: 0,
        audiobookManagerChapterTotalKnown: false,
        audiobookManagerChapterHasNext: false,
        audiobookManagerChaptersLoaded: false,
        audiobookManagerFiles: [],
        audiobookManagerFilePage: 1,
        audiobookManagerFileTotal: 0,
        audiobookManagerFileTotalKnown: false,
        audiobookManagerFileHasNext: false,
        audiobookManagerFilesLoaded: false,
        audiobookManagerShowFullPaths: false,
        audiobookManagerCoverFile: null,
        audiobookManagerCoverPreview: "",
        audiobookManagerCoverURL: "",
        audiobookManagerCoverVersion: 0,

        audiobookServiceConfig: defaultAudiobookConfig(),
        audiobookConfigLoaded: false,
        audiobookConfigRequestID: 0,
        audiobookStatus: null,
        audiobookStatusLoaded: false,
        audiobookStatusRequestID: 0,
        audiobookStatusPollTimer: null,
        audiobookScanLogs: [],
        audiobookLogPage: 1,
        audiobookLogPageSize: 20,
        audiobookLogTotal: 0,
        audiobookLogsLoaded: false,
        audiobookLogRequestID: 0,
        audiobookLogRequestKey: "",

        audiobookCurrentBook: null,
        audiobookCurrentChapter: null,
        audiobookPlayerChapters: [],
        audiobookPlayerChapterPage: 1,
        audiobookPlayerChapterTotal: 0,
        audiobookPlayerChapterNextCursor: "",
        audiobookPlayerChapterPageCursors: { 1: "" },
        audiobookPlayerChapterLoading: false,
        audiobookPlayerChapterRequestID: 0,
        audiobookPlayerSource: "",
        audiobookPlayerOpen: false,
        audiobookPlayerCollapsed: true,
        audiobookPlayerPlaying: false,
        audiobookPlayerLoading: false,
        audiobookPlayerCurrentTime: 0,
        audiobookPlayerDuration: 0,
        audiobookPlayerPendingSeek: null,
        audiobookPlayerShouldPlay: false,
        audiobookPlayerNeedsManualPlay: false,
        audiobookPlaybackRate: 1,
        audiobookChapterTransitioning: false,
        audiobookProgressQueue: null,
        audiobookPlaybackAccount: "",
        audiobookProgressLastSavedAt: 0,
      };
    },
    methods: {
      audiobookTabs() {
        const tabs = [
          { key: "library", label: "书库" },
          { key: "authors", label: "作者" },
          { key: "series", label: "系列" },
          { key: "listening", label: "正在收听" },
          { key: "service", label: "服务" },
          { key: "logs", label: "扫描日志" },
        ];
        return this.audiobookServiceConfig.show_authors === false
          ? tabs.filter((tab) => tab.key !== "authors")
          : tabs;
      },
      ensureAudiobookAuthorVisibility() {
        const authorCollection = this.audiobookCollectionFilter && this.audiobookCollectionFilter.sourceModule === "authors";
        if (this.audiobookServiceConfig.show_authors !== false || this.audiobookModule !== "authors" && !authorCollection) return false;
        this.audiobookModule = "library";
        this.audiobookCollectionFilter = null;
        this.audiobookQuery = "";
        this.audiobookItems = [];
        this.resetAudiobookPaging();
        this.audiobookListLoaded = false;
        return true;
      },
      audiobookIsCollectionModule() {
        return collectionModules.has(this.audiobookModule);
      },
      audiobookTabIsActive(tab) {
        return this.audiobookModule === tab.key || !!(this.audiobookCollectionFilter && this.audiobookCollectionFilter.sourceModule === tab.key);
      },
      async setAudiobookModule(module) {
        const tab = this.audiobookTabs().find((item) => item.key === module);
        if (!tab || tab.disabled) return;
        const activeBusy = this.audiobookIsCollectionModule()
          ? this.isAudiobookBusy("list")
          : this.audiobookModule === "service"
            ? this.isAudiobookBusy("config") || this.isAudiobookBusy("status")
            : this.audiobookModule === "logs" && this.isAudiobookBusy("logs");
        if (tab.key === this.audiobookModule && !this.audiobookCollectionFilter && activeBusy) return;
        this.audiobookListRequestID += 1;
        this.audiobookListRequestKey = "";
        this.audiobookLogRequestID += 1;
        this.audiobookLogRequestKey = "";
        this.setAudiobookBusy("list", false);
        this.setAudiobookBusy("logs", false);
        this.scheduleAudiobookStatusPoll(false);
        this.audiobookModule = tab.key;
        this.audiobookSearchOpen = false;
        this.audiobookCollectionFilter = null;
        this.audiobookQuery = "";
        this.audiobookItems = [];
        this.resetAudiobookPaging();
        this.audiobookListLoaded = false;
        await this.loadAudiobookPage({ quiet: true });
      },
      setAudiobookBusy(key, value) {
        this.audiobookBusy = { ...this.audiobookBusy, [key]: !!value };
      },
      isAudiobookBusy(key) {
        return !!this.audiobookBusy[key];
      },
      audiobookModuleHeading() {
        if (this.audiobookCollectionFilter) return this.audiobookCollectionFilter.label || "筛选书目";
        return ({
          library: "书库",
          authors: "作者",
          series: "系列",
          listening: "正在收听",
        })[this.audiobookModule] || "有声书";
      },
      audiobookModuleSummary() {
        if (!this.audiobookListLoaded) return "等待读取";
        const unit = this.audiobookModule === "authors" ? "位作者" : this.audiobookModule === "series" ? "个系列" : "本";
        if (this.audiobookTotalKnown) return `共 ${this.audiobookTotal} ${unit}`;
        return `本页 ${this.audiobookItems.length} ${unit}`;
      },
      audiobookSearchPlaceholder() {
        if (this.audiobookCollectionFilter) return `在${this.audiobookCollectionFilter.label || "筛选结果"}中搜索`;
        return ({
          authors: "搜索作者",
          series: "搜索系列",
          listening: "搜索正在收听的书",
        })[this.audiobookModule] || "搜索书名、作者、演播者或系列";
      },
      audiobookListEndpoint() {
        return ({
          library: "/books",
          authors: "/authors",
          series: "/series",
          listening: "/listening",
        })[this.audiobookModule] || "";
      },
      async loadAudiobookPage(options = {}) {
        const needsConfig = this.audiobookModule !== "service" && !this.audiobookConfigLoaded;
        if (needsConfig && this.audiobookModule === "library" && !this.audiobookCollectionFilter) {
          await Promise.all([
            this.loadAudiobookConfig({ quiet: true }),
            this.loadAudiobookList(options),
          ]);
          return;
        }
        if (needsConfig) {
          await this.loadAudiobookConfig({ quiet: true });
        }
        this.ensureAudiobookAuthorVisibility();
        if (this.audiobookIsCollectionModule()) return this.loadAudiobookList(options);
        if (this.audiobookModule === "service") return this.loadAudiobookServicePage(options);
        if (this.audiobookModule === "logs") return this.loadAudiobookLogs(options);
        return undefined;
      },
      async loadAudiobookList(options = {}) {
        const endpoint = this.audiobookListEndpoint();
        if (!endpoint) return;
        const module = this.audiobookModule;
        const page = this.audiobookPage;
        const pageSize = this.audiobookPageSize;
        const params = new URLSearchParams({
          query: this.audiobookQuery.trim(),
          page: String(page),
          limit: String(pageSize),
        });
        const cursor = this.audiobookPageCursors[page] || "";
        if (cursor) params.set("after", cursor);
        if (this.audiobookCollectionFilter) {
          params.set(this.audiobookCollectionFilter.type, this.audiobookCollectionFilter.id);
        }
        const requestKey = endpoint + "?" + params;
        if (this.isAudiobookBusy("list") && this.audiobookListRequestKey === requestKey) return;
        const requestID = this.audiobookListRequestID + 1;
        this.audiobookListRequestID = requestID;
        this.audiobookListRequestKey = requestKey;
        this.setAudiobookBusy("list", true);
        try {
          const data = responseOK(await this.requestJSON(audiobookAPI + requestKey), "读取有声书失败");
          if (requestID !== this.audiobookListRequestID) return;
          const items = itemList(data, module);
          this.audiobookItems = items;
          this.audiobookTotalKnown = data.total != null && Number.isFinite(Number(data.total));
          this.audiobookTotal = this.audiobookTotalKnown
            ? Number(data.total)
            : (page - 1) * pageSize + items.length;
          this.audiobookNextCursor = String(data.next || "");
          if (this.audiobookNextCursor) {
            this.audiobookPageCursors = { ...this.audiobookPageCursors, [page + 1]: this.audiobookNextCursor };
          }
          this.audiobookPage = Number(data.page) > 0 ? Number(data.page) : page;
          this.audiobookPageSize = Number(data.page_size) > 0 ? Number(data.page_size) : pageSize;
          this.audiobookListLoaded = true;
        } catch (error) {
          if (requestID !== this.audiobookListRequestID) return;
          this.audiobookListLoaded = false;
          if (!options.quiet) this.showNotice(error.message || "读取有声书失败", "warning");
        } finally {
          if (requestID === this.audiobookListRequestID) {
            this.audiobookListRequestKey = "";
            this.setAudiobookBusy("list", false);
          }
        }
      },
      openAudiobookSearch() {
        this.audiobookSearchOpen = true;
        this.$nextTick(() => this.$refs.audiobookSearchInput?.focus());
      },
      async closeAudiobookSearch() {
        this.audiobookSearchOpen = false;
        if (this.audiobookQuery) await this.clearAudiobookSearch();
      },
      collapseAudiobookSearch(event) {
        if (event.currentTarget.contains(event.relatedTarget)) return;
        this.audiobookSearchOpen = false;
      },
      async searchAudiobooks() {
        if (this.audiobookModule === "library") this.audiobookSearchOpen = false;
        this.resetAudiobookPaging();
        await this.loadAudiobookList();
      },
      async clearAudiobookSearch() {
        this.audiobookQuery = "";
        this.audiobookSearchOpen = false;
        this.resetAudiobookPaging();
        await this.loadAudiobookList();
      },
      async setAudiobookPage(page) {
        const current = this.audiobookPage;
        const maximum = this.audiobookTotalKnown
          ? pagination.totalPages(this.audiobookTotal, this.audiobookPageSize)
          : current + (this.audiobookNextCursor ? 1 : 0);
        const next = clamp(Math.floor(Number(page) || 1), 1, maximum);
        if (!this.audiobookTotalKnown && next > current && !this.audiobookPageCursors[next]) return;
        if (next === current && this.audiobookItems.length) return;
        this.audiobookPage = next;
        await this.loadAudiobookList({ quiet: true });
      },
      async setAudiobookPageSize() {
        this.resetAudiobookPaging();
        await this.loadAudiobookList({ quiet: true });
      },
      resetAudiobookPaging() {
        this.audiobookPage = 1;
        this.audiobookTotal = 0;
        this.audiobookTotalKnown = false;
        this.audiobookNextCursor = "";
        this.audiobookPageCursors = { 1: "" };
      },
      audiobookTotalPages() {
        return this.audiobookTotalKnown
          ? pagination.totalPages(this.audiobookTotal, this.audiobookPageSize)
          : this.audiobookPage + (this.audiobookNextCursor ? 1 : 0);
      },
      audiobookRangeText() {
        if (this.audiobookTotalKnown) return pagination.rangeText(this.audiobookTotal, this.audiobookPage, this.audiobookPageSize);
        if (!this.audiobookItems.length) return "0";
        const start = (this.audiobookPage - 1) * this.audiobookPageSize + 1;
        return `${start}-${start + this.audiobookItems.length - 1}`;
      },
      setAudiobookViewMode(mode) {
        this.audiobookViewMode = mode === "list" ? "list" : "grid";
      },
      async openAudiobookCollection(item, type) {
        const id = entityID(item) || String(item && (item.name || item.title) || "").trim();
        if (!id) return;
        const sourceModule = type === "author" ? "authors" : "series";
        this.audiobookCollectionFilter = {
          type,
          id,
          label: this.audiobookItemTitle(item),
          sourceModule,
        };
        this.audiobookModule = "library";
        this.audiobookQuery = "";
        this.resetAudiobookPaging();
        this.audiobookItems = [];
        this.audiobookListLoaded = false;
        await this.loadAudiobookList({ quiet: true });
      },
      async clearAudiobookCollectionFilter() {
        const sourceModule = this.audiobookCollectionFilter && this.audiobookCollectionFilter.sourceModule || "library";
        this.audiobookCollectionFilter = null;
        this.audiobookModule = sourceModule;
        this.audiobookQuery = "";
        this.resetAudiobookPaging();
        this.audiobookItems = [];
        this.audiobookListLoaded = false;
        await this.loadAudiobookList({ quiet: true });
      },
      openAudiobookItem(item) {
        if (this.audiobookModule === "authors") return this.openAudiobookCollection(item, "author");
        if (this.audiobookModule === "series") return this.openAudiobookCollection(item, "series");
        return this.openAudiobookDetails(item);
      },
      audiobookBookID(item) {
        return entityID(item);
      },
      audiobookItemKey(item, index) {
        return entityID(item) || `${this.audiobookModule}-${this.audiobookItemTitle(item)}-${index}`;
      },
      audiobookItemTitle(item) {
        return item && (item.title || item.name || item.display_name) || "未命名";
      },
      audiobookNames(value) {
        if (Array.isArray(value)) {
          const names = value.map((item) => typeof item === "string" ? item : item && (item.name || item.title)).filter(Boolean);
          return names.join(" / ");
        }
        return String(value || "");
      },
      audiobookAuthors(item) {
        if (!item) return "作者未知";
        return this.audiobookNames(item.authors) || item.author_name || this.audiobookNames(item.author) || "作者未知";
      },
      audiobookNarrators(item) {
        if (!item) return "";
        return this.audiobookNames(item.narrators) || item.narrator || item.narrator_name || "";
      },
      audiobookSeriesName(item) {
        if (!item) return "";
        if (typeof item.series === "string") return item.series;
        return item.series_name || item.series && (item.series.name || item.series.title) || "";
      },
      audiobookCoverURL(item) {
        if (!item) return "";
        const cover = item.cover_url || item.image_url || item.avatar_url || item.cover;
        if (typeof cover === "string" && cover) return cover;
        if (cover && (cover.url || cover.src)) return cover.url || cover.src;
        const coverBookID = String(item.cover_book_id || "").trim();
        return coverBookID ? `${audiobookAPI}/books/${encodeURIComponent(coverBookID)}/cover` : "";
      },
      audiobookSeriesBookCount(item) {
        const books = Number(item && (item.book_count == null ? item.books_count : item.book_count));
        return Number.isFinite(books) ? books : 0;
      },
      audiobookItemSubtitle(item) {
        if (this.audiobookModule === "authors") {
          const books = Number(item && (item.book_count == null ? item.books_count : item.book_count));
          return Number.isFinite(books) ? `${books} 本` : "作者";
        }
        if (this.audiobookModule === "series") {
          const books = this.audiobookSeriesBookCount(item);
          return books ? `${books} 本` : "系列";
        }
        return this.audiobookAuthors(item);
      },
      audiobookItemMeta(item) {
        if (!item) return "";
        if (this.audiobookModule === "authors") {
          const duration = Number(item.total_duration_seconds) || Number(item.total_duration_ms) / 1000;
          return this.audiobookDuration(duration);
        }
        if (this.audiobookModule === "series") return item.sequence || item.status || "";
        const parts = [];
        const series = this.audiobookSeriesName(item);
        if (series) parts.push(series);
        if (item.year || item.published_year) parts.push(String(item.year || item.published_year));
        const duration = this.audiobookDuration(this.audiobookMediaDuration(item));
        if (duration) parts.push(duration);
        return parts.join(" · ");
      },
      audiobookMediaDuration(item) {
        if (!item) return 0;
        const seconds = Number(item.duration_seconds);
        if (Number.isFinite(seconds) && seconds > 0) return seconds;
        const milliseconds = Number(item.duration_ms);
        if (Number.isFinite(milliseconds) && milliseconds > 0) return milliseconds / 1000;
        return Math.max(0, Number(item.duration) || 0);
      },
      audiobookDuration(value) {
        const seconds = Math.max(0, Math.round(Number(value) || 0));
        if (!seconds) return "";
        const hours = Math.floor(seconds / 3600);
        const minutes = Math.floor((seconds % 3600) / 60);
        if (hours) return `${hours} 小时${minutes ? ` ${minutes} 分钟` : ""}`;
        return `${Math.max(1, minutes)} 分钟`;
      },
      audiobookClock(value) {
        const seconds = Math.max(0, Math.floor(Number(value) || 0));
        const hours = Math.floor(seconds / 3600);
        const minutes = Math.floor((seconds % 3600) / 60);
        const remainder = seconds % 60;
        return hours
          ? `${hours}:${String(minutes).padStart(2, "0")}:${String(remainder).padStart(2, "0")}`
          : `${minutes}:${String(remainder).padStart(2, "0")}`;
      },
      audiobookDateTime(value, fallback = "-") {
        const text = String(value || "").trim();
        if (!text || text.startsWith("0001-01-01")) return fallback;
        const date = new Date(text);
        return Number.isNaN(date.getTime()) ? text : date.toLocaleString("zh-CN", { hour12: false });
      },
      audiobookProgressPercent(item) {
        if (!item) return 0;
        const progress = item.progress && typeof item.progress === "object" ? item.progress : {};
        const direct = item.progress_percent == null
          ? progress.percent == null ? progress.percentage : progress.percent
          : item.progress_percent;
        if (Number.isFinite(Number(direct))) return clamp(Number(direct), 0, 100);
        const position = finiteNumber(
          progress.position_seconds,
          progress.current_time,
          Number(progress.position_ms) / 1000,
          item.position_seconds,
          Number(item.position_ms) / 1000,
        );
        const duration = finiteNumber(progress.duration_seconds, Number(progress.duration_ms) / 1000, this.audiobookMediaDuration(item));
        return duration > 0 ? clamp(position / duration * 100, 0, 100) : 0;
      },
      audiobookProgressText(item) {
        const percent = this.audiobookProgressPercent(item);
        return percent > 0 ? `${Math.round(percent)}%` : "";
      },

      audiobookManagerTabs() {
        return [
          { key: "details", label: "详情" },
          { key: "cover", label: "封面" },
          { key: "chapters", label: "章节" },
          { key: "files", label: "文件" },
          { key: "tools", label: "工具" },
        ];
      },
      setAudiobookManagerError(error, fallback) {
        const message = error && error.message || fallback || "操作失败";
        this.audiobookManagerError = message;
        this.showNotice(message, "warning");
      },
      audiobookManagerFormFromBook(book) {
        const source = book && typeof book === "object" ? book : {};
        const author = this.audiobookNames(source.authors) || source.author || source.author_name || "";
        const narrator = this.audiobookNames(source.narrators) || source.narrator || source.narrator_name || "";
        const series = typeof source.series === "string"
          ? source.series
          : source.series_name || source.series && (source.series.name || source.series.title) || "";
        const year = source.published_year == null || source.published_year === "" ? source.year : source.published_year;
        const seriesIndex = Math.max(0, Number(source.series_index) || 0);
        return {
          title: String(source.title || source.name || ""),
          subtitle: String(source.subtitle || ""),
          author: String(author || ""),
          year: Number(year) > 0 ? String(Math.floor(Number(year))) : "",
          series: String(series || ""),
          series_index: String(seriesIndex),
          description: String(source.description || source.summary || source.overview || ""),
          genres: splitAudiobookValues(source.genres || source.genre).join(", "),
          tags: splitAudiobookValues(source.tags).join(", "),
          narrator: String(narrator || ""),
          isbn: String(source.isbn || source.ISBN || ""),
          asin: String(source.asin || source.ASIN || ""),
          publisher: String(source.publisher || ""),
          language: String(source.language || ""),
          adult: !!(source.adult || source.is_adult || source.explicit),
          abridged: !!(source.abridged || source.is_abridged),
        };
      },
      audiobookManagerFormPayload(form = this.audiobookManagerForm) {
        const source = form || defaultAudiobookManagerForm();
        const yearText = String(source.year || "").trim();
        const year = yearText ? Math.floor(Number(yearText)) : 0;
        const series = String(source.series || "").trim();
        const seriesIndex = Number(source.series_index);
        return {
          title: String(source.title || "").trim(),
          subtitle: String(source.subtitle || "").trim(),
          author: String(source.author || "").trim(),
          published_year: Number.isFinite(year) ? year : 0,
          year: Number.isFinite(year) ? year : 0,
          series,
          series_index: series && Number.isFinite(seriesIndex) ? Math.max(0, seriesIndex) : 0,
          description: String(source.description || "").trim(),
          genres: splitAudiobookValues(source.genres),
          tags: splitAudiobookValues(source.tags),
          narrator: String(source.narrator || "").trim(),
          isbn: String(source.isbn || "").trim(),
          asin: String(source.asin || "").trim(),
          publisher: String(source.publisher || "").trim(),
          language: String(source.language || "").trim(),
          explicit: !!source.adult,
          abridged: !!source.abridged,
        };
      },
      setAudiobookManagerForm(book) {
        const form = this.audiobookManagerFormFromBook(book);
        this.audiobookManagerForm = form;
        this.audiobookManagerFormBaseline = JSON.stringify(this.audiobookManagerFormPayload(form));
      },
      handleAudiobookManagerSeriesChange(value = this.audiobookManagerForm.series) {
        const series = String(value || "").trim();
        if (!series) {
          this.audiobookManagerForm.series_index = "0";
          return;
        }
        if (series !== this.audiobookSeriesName(this.audiobookSelectedBook)) {
          this.audiobookManagerForm.series_index = "";
        }
      },
      audiobookManagerDetailsDirty() {
        return JSON.stringify(this.audiobookManagerFormPayload()) !== this.audiobookManagerFormBaseline;
      },
      audiobookManagerChapterDraftKey(chapter, index) {
        return entityID(chapter) || `row-${this.audiobookManagerChapterGlobalIndex(index)}`;
      },
      audiobookManagerChapterGlobalIndex(index) {
        return (Math.max(1, Number(this.audiobookManagerChapterPage) || 1) - 1) * audiobookManagerChapterPageSize + index;
      },
      resetAudiobookManagerChapterDrafts() {
        const drafts = {};
        this.audiobookManagerChapters.forEach((chapter, index) => {
          drafts[this.audiobookManagerChapterDraftKey(chapter, index)] = this.audiobookChapterTitle(
            chapter,
            this.audiobookManagerChapterGlobalIndex(index),
          );
        });
        this.audiobookManagerChapterDrafts = drafts;
      },
      audiobookManagerChapterDraft(chapter, index) {
        const key = this.audiobookManagerChapterDraftKey(chapter, index);
        return Object.prototype.hasOwnProperty.call(this.audiobookManagerChapterDrafts, key)
          ? this.audiobookManagerChapterDrafts[key]
          : this.audiobookChapterTitle(chapter, this.audiobookManagerChapterGlobalIndex(index));
      },
      setAudiobookManagerChapterDraft(chapter, index, title) {
        const key = this.audiobookManagerChapterDraftKey(chapter, index);
        this.audiobookManagerChapterDrafts = { ...this.audiobookManagerChapterDrafts, [key]: title };
      },
      audiobookManagerChapterChanges() {
        const changes = [];
        this.audiobookManagerChapters.forEach((chapter, index) => {
          const title = String(this.audiobookManagerChapterDraft(chapter, index) || "").trim();
          const original = this.audiobookChapterTitle(chapter, this.audiobookManagerChapterGlobalIndex(index));
          const sourceTrackNumber = chapter.track_number == null
            ? chapter.order == null ? this.audiobookManagerChapterGlobalIndex(index) + 1 : chapter.order
            : chapter.track_number;
          if (title !== original) changes.push({
            track_id: entityID(chapter),
            title,
            track_number: Math.max(0, Math.floor(Number(sourceTrackNumber))),
          });
        });
        return changes;
      },
      audiobookManagerHasChanges() {
        return this.audiobookManagerDetailsDirty() || this.audiobookManagerChapterChanges().length > 0;
      },
      audiobookManagerSaving() {
        return this.isAudiobookBusy("managerSave") || this.isAudiobookBusy("managerChapterSave");
      },
      audiobookManagerBusy() {
        return this.audiobookManagerSaving()
          || this.isAudiobookBusy("managerCover")
          || this.isAudiobookBusy("managerRescan")
          || this.isAudiobookBusy("managerPlay");
      },
      revokeAudiobookManagerCoverPreview() {
        if (this.audiobookManagerCoverPreview) URL.revokeObjectURL(this.audiobookManagerCoverPreview);
        this.audiobookManagerCoverPreview = "";
      },
      prepareAudiobookManager(book) {
        this.audiobookManagerRequestID += 1;
        this.revokeAudiobookManagerCoverPreview();
        this.audiobookDetailDialogOpen = false;
        this.audiobookBookDialogOpen = true;
        this.audiobookSelectedBook = book;
        this.audiobookManagerTab = "details";
        this.audiobookManagerError = "";
        this.setAudiobookManagerForm(book);
        this.audiobookManagerChapters = [];
        this.audiobookManagerChapterDrafts = {};
        this.audiobookManagerChapterPage = 1;
        this.audiobookManagerChapterTotal = 0;
        this.audiobookManagerChapterTotalKnown = false;
        this.audiobookManagerChapterHasNext = false;
        this.audiobookManagerChaptersLoaded = false;
        this.audiobookManagerFiles = [];
        this.audiobookManagerFilePage = 1;
        this.audiobookManagerFileTotal = 0;
        this.audiobookManagerFileTotalKnown = false;
        this.audiobookManagerFileHasNext = false;
        this.audiobookManagerFilesLoaded = false;
        this.audiobookManagerShowFullPaths = false;
        this.audiobookManagerCoverFile = null;
        this.audiobookManagerCoverURL = "";
        this.audiobookManagerCoverVersion = 0;
        ["managerChapters", "managerFiles", "managerSave", "managerChapterSave", "managerCover", "managerRescan", "managerPlay"].forEach((key) => this.setAudiobookBusy(key, false));
      },
      async setAudiobookManagerTab(tab) {
        if (this.audiobookManagerSaving()) return;
        if (!this.audiobookManagerTabs().some((item) => item.key === tab)) return;
        this.audiobookManagerTab = tab;
        this.audiobookManagerError = "";
        if (tab === "chapters" && !this.audiobookManagerChaptersLoaded) await this.loadAudiobookManagerChapters(1);
        if (tab === "files" && !this.audiobookManagerFilesLoaded) await this.loadAudiobookManagerFiles(1);
      },
      audiobookManagerEndpoint(action) {
        const id = this.audiobookBookID(this.audiobookSelectedBook);
        return id ? `${audiobookAPI}/books/${encodeURIComponent(id)}${action ? `/${action}` : ""}` : "";
      },
      audiobookManagerResultBook(data, fallback) {
        if (data && data.book && typeof data.book === "object") return data.book;
        if (data && data.item && typeof data.item === "object") return data.item;
        if (data && typeof data === "object" && !Array.isArray(data) && (data.id || data.title || data.cover_url)) return data;
        return fallback || null;
      },
      applyAudiobookManagerBook(book) {
        if (!book || !this.audiobookSelectedBook) return;
        const merged = { ...this.audiobookSelectedBook, ...book };
        const id = this.audiobookBookID(merged);
        this.audiobookSelectedBook = merged;
        this.audiobookItems = this.audiobookItems.map((item) => this.audiobookBookID(item) === id ? { ...item, ...merged } : item);
        if (this.audiobookBookID(this.audiobookCurrentBook) === id) this.audiobookCurrentBook = { ...this.audiobookCurrentBook, ...merged };
      },
      async persistAudiobookManagerDetails() {
        const endpoint = this.audiobookManagerEndpoint();
        if (!endpoint) throw new Error("书籍 ID 无效");
        const payload = this.audiobookManagerFormPayload();
        const submitted = JSON.stringify(payload);
        if (!payload.title) {
          this.audiobookManagerTab = "details";
          throw new Error("标题不能为空");
        }
        const rawYear = String(this.audiobookManagerForm.year || "").trim();
        const numericYear = Number(rawYear);
        if (rawYear && (!Number.isFinite(numericYear) || numericYear < 0 || numericYear > 9999)) {
          this.audiobookManagerTab = "details";
          throw new Error("年份必须在 0 到 9999 之间");
        }
        const rawSeriesIndex = String(this.audiobookManagerForm.series_index == null ? "" : this.audiobookManagerForm.series_index).trim();
        if (payload.series && !rawSeriesIndex) {
          this.audiobookManagerTab = "details";
          throw new Error("请填写系列序号，未知可填 0");
        }
        const numericSeriesIndex = Number(rawSeriesIndex);
        if (payload.series && (!Number.isFinite(numericSeriesIndex) || numericSeriesIndex < 0)) {
          this.audiobookManagerTab = "details";
          throw new Error("系列序号必须是大于或等于 0 的数字");
        }
        const data = responseOK(await this.requestJSON(endpoint, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(payload),
        }), "保存书籍详情失败");
        const current = JSON.stringify(this.audiobookManagerFormPayload());
        this.applyAudiobookManagerBook(this.audiobookManagerResultBook(data, payload));
        if (current === submitted) this.setAudiobookManagerForm(this.audiobookSelectedBook);
        else this.audiobookManagerFormBaseline = JSON.stringify(this.audiobookManagerFormPayload(this.audiobookManagerFormFromBook(this.audiobookSelectedBook)));
      },
      applyAudiobookManagerChapterTitles(changes) {
        const currentDrafts = { ...this.audiobookManagerChapterDrafts };
        const titles = new Map(changes.filter((item) => item.track_id || item.id).map((item) => [String(item.track_id || item.id), item.title]));
        const update = (items) => asArray(items).map((item) => {
          const title = titles.get(entityID(item));
          return title == null ? item : { ...item, title };
        });
        this.audiobookManagerChapters = update(this.audiobookManagerChapters);
        this.audiobookSelectedChapters = update(this.audiobookSelectedChapters);
        this.audiobookPlayerChapters = update(this.audiobookPlayerChapters);
        if (this.audiobookCurrentChapter && titles.has(entityID(this.audiobookCurrentChapter))) {
          this.audiobookCurrentChapter = { ...this.audiobookCurrentChapter, title: titles.get(entityID(this.audiobookCurrentChapter)) };
        }
        this.resetAudiobookManagerChapterDrafts();
        const drafts = { ...this.audiobookManagerChapterDrafts };
        this.audiobookManagerChapters.forEach((chapter, index) => {
          const savedTitle = titles.get(entityID(chapter));
          const key = this.audiobookManagerChapterDraftKey(chapter, index);
          if (savedTitle != null && currentDrafts[key] != null && String(currentDrafts[key]).trim() !== String(savedTitle).trim()) {
            drafts[key] = currentDrafts[key];
          }
        });
        this.audiobookManagerChapterDrafts = drafts;
      },
      async persistAudiobookManagerChapters(changes = this.audiobookManagerChapterChanges()) {
        if (!changes.length) return false;
        if (changes.some((item) => !item.track_id)) throw new Error("章节缺少 ID，无法保存标题");
        const endpoint = this.audiobookManagerEndpoint("chapters");
        if (!endpoint) throw new Error("书籍 ID 无效");
        responseOK(await this.requestJSON(endpoint, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ items: changes }),
        }), "保存章节标题失败");
        this.applyAudiobookManagerChapterTitles(changes);
        return true;
      },
      async saveAudiobookManager(closeAfterSave = false) {
        if (this.audiobookManagerBusy()) return false;
        this.setAudiobookBusy("managerSave", true);
        this.audiobookManagerError = "";
        try {
          const detailsDirty = this.audiobookManagerDetailsDirty();
          const chapterChanges = this.audiobookManagerChapterChanges();
          const chaptersDirty = chapterChanges.length > 0;
          if (detailsDirty) await this.persistAudiobookManagerDetails();
          if (chaptersDirty) await this.persistAudiobookManagerChapters(chapterChanges);
          this.showNotice(detailsDirty || chaptersDirty ? "书籍更改已保存" : "没有需要保存的更改", detailsDirty || chaptersDirty ? "success" : "warning");
          if (closeAfterSave) this.closeAudiobookBook(true);
          return true;
        } catch (error) {
          this.setAudiobookManagerError(error, "保存书籍失败");
          return false;
        } finally {
          this.setAudiobookBusy("managerSave", false);
        }
      },
      async saveAudiobookManagerChapters() {
        if (this.audiobookManagerBusy()) return false;
        this.setAudiobookBusy("managerChapterSave", true);
        this.audiobookManagerError = "";
        try {
          const saved = await this.persistAudiobookManagerChapters(this.audiobookManagerChapterChanges());
          this.showNotice(saved ? "章节标题已保存" : "本页章节没有更改", saved ? "success" : "warning");
          return true;
        } catch (error) {
          this.setAudiobookManagerError(error, "保存章节标题失败");
          return false;
        } finally {
          this.setAudiobookBusy("managerChapterSave", false);
        }
      },
      async loadAudiobookManagerChapters(page = this.audiobookManagerChapterPage) {
        if (this.isAudiobookBusy("managerChapters")) return;
        const endpoint = this.audiobookManagerEndpoint("chapters");
        if (!endpoint) return;
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        const requestID = this.audiobookManagerRequestID;
        const bookID = this.audiobookBookID(this.audiobookSelectedBook);
        this.setAudiobookBusy("managerChapters", true);
        this.audiobookManagerError = "";
        try {
          const params = new URLSearchParams({ offset: String((nextPage - 1) * audiobookManagerChapterPageSize), limit: String(audiobookManagerChapterPageSize) });
          const data = responseOK(await this.requestJSON(`${endpoint}?${params}`), "读取章节失败");
          if (requestID !== this.audiobookManagerRequestID || bookID !== this.audiobookBookID(this.audiobookSelectedBook)) return;
          const result = audiobookManagerPage(data, ["items", "chapters", "tracks"], nextPage, audiobookManagerChapterPageSize);
          this.audiobookManagerChapters = result.items;
          this.audiobookManagerChapterPage = result.page;
          this.audiobookManagerChapterTotal = result.total;
          this.audiobookManagerChapterTotalKnown = result.totalKnown;
          this.audiobookManagerChapterHasNext = result.hasNext;
          this.audiobookManagerChaptersLoaded = true;
          this.resetAudiobookManagerChapterDrafts();
        } catch (error) {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookManagerError(error, "读取章节失败");
        } finally {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookBusy("managerChapters", false);
        }
      },
      audiobookManagerChapterTotalPages() {
        if (!this.audiobookManagerChapterTotalKnown) return this.audiobookManagerChapterPage + (this.audiobookManagerChapterHasNext ? 1 : 0);
        return Math.max(1, Math.ceil(this.audiobookManagerChapterTotal / audiobookManagerChapterPageSize));
      },
      audiobookManagerChapterRange() {
        const count = Math.max(0, Math.floor(Number(this.audiobookManagerChapterTotal) || 0));
        if (!this.audiobookManagerChapters.length) return `0 / ${count} 章`;
        const start = this.audiobookManagerChapterGlobalIndex(0) + 1;
        const end = start + this.audiobookManagerChapters.length - 1;
        return `${start}-${end} / ${Math.max(count, end)} 章`;
      },
      async setAudiobookManagerChapterPage(page) {
        const next = Math.max(1, Math.floor(Number(page) || 1));
        if (next === this.audiobookManagerChapterPage || next > this.audiobookManagerChapterTotalPages()) return;
        if (this.audiobookManagerChapterChanges().length) {
          this.setAudiobookManagerError(null, "请先保存本页章节修改");
          return;
        }
        await this.loadAudiobookManagerChapters(next);
      },
      async playAudiobookManagerChapter(chapter) {
        if (this.isAudiobookBusy("managerPlay")) return false;
        const chapterID = entityID(chapter);
        const managerIndex = this.audiobookManagerChapters.findIndex((item) => entityID(item) === chapterID);
        if (!chapterID || managerIndex < 0) return false;
        const playerPage = Math.floor(this.audiobookManagerChapterGlobalIndex(managerIndex) / audiobookChapterPageSize) + 1;
        const requestID = this.audiobookManagerRequestID;
        const bookID = this.audiobookBookID(this.audiobookSelectedBook);
        this.setAudiobookBusy("managerPlay", true);
        this.audiobookManagerError = "";
        try {
          const selectedChapter = this.audiobookSelectedChapters.find((item) => entityID(item) === chapterID);
          const selectedPageReady = this.audiobookChapterPage === playerPage
            && selectedChapter
            && this.audiobookChapterStreamURL(selectedChapter, this.audiobookSelectedBook);
          const result = selectedPageReady
            ? { book: this.audiobookSelectedBook, chapters: this.audiobookSelectedChapters, next: this.audiobookChapterNextCursor }
            : await this.requestAudiobookChapterPage(this.audiobookSelectedBook, "", playerPage);
          if (!result || requestID !== this.audiobookManagerRequestID || bookID !== this.audiobookBookID(this.audiobookSelectedBook)) return false;

          const managerTitles = new Map(this.audiobookManagerChapters.map((item, index) => [
            entityID(item),
            this.audiobookManagerChapterDraft(item, index),
          ]));
          const chapters = result.chapters.map((item) => managerTitles.has(entityID(item))
            ? { ...item, title: managerTitles.get(entityID(item)) }
            : item);
          const playable = chapters.find((item) => entityID(item) === chapterID);
          if (!playable || !this.audiobookChapterStreamURL(playable, result.book)) throw new Error("当前章节没有可用播放地址");

          this.audiobookSelectedBook = result.book;
          this.audiobookSelectedChapters = chapters;
          this.audiobookChapterPage = playerPage;
          this.audiobookChapterTotal = this.audiobookChapterPageTotal(
            result.book,
            playerPage,
            chapters.length,
            result.next,
            this.audiobookManagerChapterTotal,
          );
          this.audiobookChapterNextCursor = result.next;
          this.audiobookChapterPageCursors = this.audiobookChapterCursors({ 1: "" }, playerPage, result.next);
          return this.playAudiobookChapter(playable, result.book, chapters, { fromSelectedPage: true });
        } catch (error) {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookManagerError(error, "播放章节失败");
          return false;
        } finally {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookBusy("managerPlay", false);
        }
      },
      async loadAudiobookManagerFiles(page = this.audiobookManagerFilePage) {
        if (this.isAudiobookBusy("managerFiles")) return;
        const endpoint = this.audiobookManagerEndpoint("files");
        if (!endpoint) return;
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        const requestID = this.audiobookManagerRequestID;
        const bookID = this.audiobookBookID(this.audiobookSelectedBook);
        this.setAudiobookBusy("managerFiles", true);
        this.audiobookManagerError = "";
        try {
          const params = new URLSearchParams({ offset: String((nextPage - 1) * audiobookManagerFilePageSize), limit: String(audiobookManagerFilePageSize) });
          const data = responseOK(await this.requestJSON(`${endpoint}?${params}`), "读取文件失败");
          if (requestID !== this.audiobookManagerRequestID || bookID !== this.audiobookBookID(this.audiobookSelectedBook)) return;
          const result = audiobookManagerPage(data, ["items", "files", "tracks"], nextPage, audiobookManagerFilePageSize);
          this.audiobookManagerFiles = result.items;
          this.audiobookManagerFilePage = result.page;
          this.audiobookManagerFileTotal = result.total;
          this.audiobookManagerFileTotalKnown = result.totalKnown;
          this.audiobookManagerFileHasNext = result.hasNext;
          this.audiobookManagerFilesLoaded = true;
        } catch (error) {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookManagerError(error, "读取文件失败");
        } finally {
          if (requestID === this.audiobookManagerRequestID) this.setAudiobookBusy("managerFiles", false);
        }
      },
      audiobookManagerFileTotalPages() {
        if (!this.audiobookManagerFileTotalKnown) return this.audiobookManagerFilePage + (this.audiobookManagerFileHasNext ? 1 : 0);
        return Math.max(1, Math.ceil(this.audiobookManagerFileTotal / audiobookManagerFilePageSize));
      },
      audiobookManagerFileRange() {
        if (!this.audiobookManagerFiles.length) return `0 / ${this.audiobookManagerFileTotal} 个文件`;
        const start = (this.audiobookManagerFilePage - 1) * audiobookManagerFilePageSize + 1;
        const end = start + this.audiobookManagerFiles.length - 1;
        return `${start}-${end} / ${Math.max(this.audiobookManagerFileTotal, end)} 个文件`;
      },
      async setAudiobookManagerFilePage(page) {
        const next = Math.max(1, Math.floor(Number(page) || 1));
        if (next === this.audiobookManagerFilePage || next > this.audiobookManagerFileTotalPages()) return;
        await this.loadAudiobookManagerFiles(next);
      },
      audiobookFileName(file) {
        const path = String(file && (file.filename || file.name || file.rel_path || file.relative_path || file.path) || "");
        return file && (file.filename || file.name) || path.split(/[\\/]/).pop() || "-";
      },
      audiobookFilePath(file) {
        if (!file) return "-";
        const relative = file.rel_path || file.relative_path || file.relative || file.filename || file.name || "";
        const full = file.full_path || file.absolute_path || file.path || relative;
        return String(this.audiobookManagerShowFullPaths ? full : relative || full || "-");
      },
      audiobookFileSize(file) {
        const bytes = Math.max(0, finiteNumber(file && file.size, file && file.size_bytes));
        if (!bytes) return "-";
        const units = ["B", "KB", "MB", "GB", "TB"];
        const index = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
        const value = bytes / Math.pow(1024, index);
        return `${value >= 10 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`;
      },
      audiobookFileFormat(file) {
        if (!file) return "-";
        const name = this.audiobookFileName(file);
        const dot = name.lastIndexOf(".");
        if (dot >= 0) return name.slice(dot + 1).toUpperCase();
        const direct = file.format || file.codec || file.extension || file.ext;
        return direct ? String(direct).replace(/^\./, "").toUpperCase() : "-";
      },
      audiobookFileDuration(file) {
        return this.audiobookClock(finiteNumber(file && file.duration_seconds, Number(file && file.duration_ms) / 1000, file && file.duration)) || "-";
      },
      handleAudiobookCoverFile(event) {
        const file = event && event.target && event.target.files && event.target.files[0] || null;
        this.revokeAudiobookManagerCoverPreview();
        this.audiobookManagerCoverFile = null;
        if (!file) return;
        if (file.type && !file.type.startsWith("image/")) {
          this.setAudiobookManagerError(null, "请选择图片文件");
          event.target.value = "";
          return;
        }
        this.audiobookManagerCoverFile = file;
        this.audiobookManagerCoverPreview = URL.createObjectURL(file);
        this.audiobookManagerError = "";
      },
      audiobookManagerCurrentCover() {
        if (this.audiobookManagerCoverPreview) return this.audiobookManagerCoverPreview;
        const cover = this.audiobookCoverURL(this.audiobookSelectedBook);
        if (!cover || !this.audiobookManagerCoverVersion || /^(blob:|data:)/i.test(cover) || cover.includes("audiobook_cover_v=")) return cover;
        const separator = cover.includes("?") ? "&" : "?";
        return `${cover}${separator}audiobook_cover_v=${this.audiobookManagerCoverVersion}`;
      },
      applyAudiobookManagerCover(data, fallbackURL) {
        const returned = this.audiobookManagerResultBook(data, null);
        const book = { ...this.audiobookSelectedBook, ...(returned || {}) };
        if (!this.audiobookCoverURL(book) && fallbackURL) book.cover_url = fallbackURL;
        this.audiobookManagerCoverVersion = Date.now();
        const cover = this.audiobookCoverURL(book);
        if (cover && !/^(blob:|data:)/i.test(cover)) {
          const separator = cover.includes("?") ? "&" : "?";
          book.cover_url = `${cover}${separator}audiobook_cover_v=${this.audiobookManagerCoverVersion}`;
        }
        this.applyAudiobookManagerBook(book);
      },
      async uploadAudiobookManagerCover() {
        if (this.isAudiobookBusy("managerCover")) return;
        const endpoint = this.audiobookManagerEndpoint("cover");
        if (!endpoint || !this.audiobookManagerCoverFile) {
          this.setAudiobookManagerError(null, "请先选择封面图片");
          return;
        }
        this.setAudiobookBusy("managerCover", true);
        this.audiobookManagerError = "";
        try {
          const body = new FormData();
          body.append("file", this.audiobookManagerCoverFile, this.audiobookManagerCoverFile.name);
          const data = responseOK(await this.requestJSON(endpoint, { method: "POST", body }), "上传封面失败");
          this.applyAudiobookManagerCover(data);
          this.revokeAudiobookManagerCoverPreview();
          this.audiobookManagerCoverFile = null;
          if (this.$refs.audiobookCoverFile) this.$refs.audiobookCoverFile.value = "";
          this.showNotice("封面已上传", "success");
        } catch (error) {
          this.setAudiobookManagerError(error, "上传封面失败");
        } finally {
          this.setAudiobookBusy("managerCover", false);
        }
      },
      validAudiobookCoverURL(value) {
        try {
          const url = new URL(String(value || "").trim());
          return /^https?:$/.test(url.protocol) ? url.href : "";
        } catch (_) {
          return "";
        }
      },
      async importAudiobookManagerCover() {
        if (this.isAudiobookBusy("managerCover")) return;
        const endpoint = this.audiobookManagerEndpoint("cover");
        const url = this.validAudiobookCoverURL(this.audiobookManagerCoverURL);
        if (!endpoint || !url) {
          this.setAudiobookManagerError(null, "请输入有效的 HTTP(S) 封面地址");
          return;
        }
        this.setAudiobookBusy("managerCover", true);
        this.audiobookManagerError = "";
        try {
          const data = responseOK(await this.requestJSON(endpoint, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ url }),
          }), "导入封面失败");
          this.applyAudiobookManagerCover(data, url);
          this.audiobookManagerCoverURL = "";
          this.showNotice("封面已导入", "success");
        } catch (error) {
          this.setAudiobookManagerError(error, "导入封面失败");
        } finally {
          this.setAudiobookBusy("managerCover", false);
        }
      },
      async rescanAudiobookManagerBook() {
        if (this.isAudiobookBusy("managerRescan")) return;
        const endpoint = this.audiobookManagerEndpoint("rescan");
        if (!endpoint) return;
        this.setAudiobookBusy("managerRescan", true);
        this.audiobookManagerError = "";
        try {
          responseOK(await this.requestJSON(endpoint, { method: "POST" }), "重新扫描根目录失败");
          this.showNotice("根目录扫描任务已提交，将扫描该书所属的整个书库目录", "success");
        } catch (error) {
          this.setAudiobookManagerError(error, "重新扫描根目录失败");
        } finally {
          this.setAudiobookBusy("managerRescan", false);
        }
      },

      resetAudiobookChapterPaging(item) {
        const total = Number(item && item.track_count);
        this.audiobookChapterPage = 1;
        this.audiobookChapterTotal = Number.isFinite(total) && total >= 0 ? Math.floor(total) : 0;
        this.audiobookChapterNextCursor = "";
        this.audiobookChapterPageCursors = { 1: "" };
      },
      audiobookChapterPageData(data, fallbackBook) {
        const source = data && typeof data === "object" ? data : {};
        const value = source.book || source.item || fallbackBook;
        const book = value && typeof value === "object" ? value : fallbackBook;
        let chapters = [];
        if (Array.isArray(source.tracks)) chapters = source.tracks;
        else if (Array.isArray(source.chapters)) chapters = source.chapters;
        else if (Array.isArray(book && book.tracks)) chapters = book.tracks;
        else if (Array.isArray(book && book.chapters)) chapters = book.chapters;
        return {
          book,
          chapters: chapters.slice(0, audiobookChapterPageSize),
          next: String(source.next || ""),
        };
      },
      requestAudiobookChapterPage(book, cursor, page = 1) {
        const id = this.audiobookBookID(book);
        if (!id) return Promise.resolve(null);
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        const nextCursor = String(cursor || "");
        const requestKey = JSON.stringify([id, nextCursor, nextPage]);
        const pending = audiobookChapterRequests.get(requestKey);
        if (pending) return pending;
        const params = new URLSearchParams();
        if (nextCursor) params.set("after", nextCursor);
        else if (nextPage > 1) params.set("offset", String((nextPage - 1) * audiobookChapterPageSize));
        const query = params.toString();
        const request = Promise.resolve()
          .then(() => this.requestJSON(`${audiobookAPI}/books/${encodeURIComponent(id)}${query ? `?${query}` : ""}`))
          .then((data) => this.audiobookChapterPageData(responseOK(data, "读取书籍详情失败"), book));
        audiobookChapterRequests.set(requestKey, request);
        const clear = () => {
          if (audiobookChapterRequests.get(requestKey) === request) audiobookChapterRequests.delete(requestKey);
        };
        request.then(clear, clear);
        return request;
      },
      audiobookChapterPageTotal(book, page, count, nextCursor, currentTotal) {
        const visible = (page - 1) * audiobookChapterPageSize + count;
        const total = Number(book && book.track_count);
        if (Number.isFinite(total) && total >= 0) return Math.max(Math.floor(total), visible);
        return Math.max(currentTotal, visible + (nextCursor ? 1 : 0));
      },
      audiobookChapterCursors(cursors, page, nextCursor) {
        const next = { ...cursors };
        if (nextCursor) next[page + 1] = nextCursor;
        else delete next[page + 1];
        return next;
      },
      async loadAudiobookChapterPage(page, options = {}) {
        const book = options.book || this.audiobookSelectedBook;
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        const cursor = this.audiobookChapterPageCursors[nextPage] || "";
        if (!this.audiobookBookID(book)) return null;
        const requestID = this.audiobookDetailRequestID + 1;
        this.audiobookDetailRequestID = requestID;
        this.audiobookDetailLoading = true;
        try {
          const result = await this.requestAudiobookChapterPage(book, cursor, nextPage);
          if (!result || requestID !== this.audiobookDetailRequestID) return null;
          this.audiobookSelectedBook = result.book;
          this.audiobookSelectedChapters = result.chapters;
          this.audiobookChapterPage = nextPage;
          this.audiobookChapterTotal = this.audiobookChapterPageTotal(
            result.book,
            nextPage,
            result.chapters.length,
            result.next,
            this.audiobookChapterTotal,
          );
          this.audiobookChapterNextCursor = result.next;
          this.audiobookChapterPageCursors = this.audiobookChapterCursors(this.audiobookChapterPageCursors, nextPage, result.next);
          this.audiobookDetailLoaded = true;
          return { book: result.book, chapters: result.chapters };
        } catch (error) {
          if (requestID !== this.audiobookDetailRequestID) return null;
          if (!this.audiobookSelectedChapters.length) this.audiobookDetailLoaded = false;
          if (!options.quiet) this.showNotice(error.message || "读取书籍详情失败", "warning");
          return null;
        } finally {
          if (requestID === this.audiobookDetailRequestID) this.audiobookDetailLoading = false;
        }
      },
      async setAudiobookChapterPage(page) {
        if (this.audiobookDetailLoading) return;
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        if (nextPage === this.audiobookChapterPage) return;
        if (nextPage > this.audiobookChapterPage && (nextPage !== this.audiobookChapterPage + 1 || !this.audiobookChapterNextCursor)) return;
        if (nextPage < this.audiobookChapterPage - 1) return;
        await this.loadAudiobookChapterPage(nextPage);
      },
      async loadAudiobookBook(item, options = {}) {
        if (!item) return null;
        const id = this.audiobookBookID(item);
        if (options.open !== false) this.audiobookBookDialogOpen = true;
        this.audiobookDetailRequestID += 1;
        this.audiobookSelectedBook = item;
        const embedded = asArray(item.tracks).length ? item.tracks : asArray(item.chapters);
        this.audiobookSelectedChapters = embedded.slice(0, audiobookChapterPageSize);
        this.resetAudiobookChapterPaging(item);
        this.audiobookDetailLoading = !!id;
        this.audiobookDetailLoaded = !id;
        if (!id) {
          this.audiobookChapterTotal = Math.max(this.audiobookChapterTotal, this.audiobookSelectedChapters.length);
          return { book: item, chapters: this.audiobookSelectedChapters };
        }
        const detail = await this.loadAudiobookChapterPage(1, { book: item, quiet: options.quiet });
        if (!detail) return null;
        const progress = detail.book && detail.book.progress && typeof detail.book.progress === "object" ? detail.book.progress : {};
        const chapterIndex = Number(progress.chapter_index);
        const total = Number(detail.book && detail.book.track_count);
        const targetPage = Number.isInteger(chapterIndex) && chapterIndex >= 0
          ? Math.floor(chapterIndex / audiobookChapterPageSize) + 1
          : 1;
        if (targetPage > 1 && (!Number.isFinite(total) || total <= 0 || chapterIndex < total)) {
          return this.loadAudiobookChapterPage(targetPage, { book: detail.book, quiet: options.quiet });
        }
        return detail;
      },
      async openAudiobookBook(item) {
        if (!item) return null;
        this.prepareAudiobookManager(item);
        const requestID = this.audiobookManagerRequestID;
        const bookID = this.audiobookBookID(item);
        const detail = await this.loadAudiobookBook(item, { open: false });
        if (!detail || requestID !== this.audiobookManagerRequestID || !this.audiobookBookDialogOpen) return detail;
        if (bookID && bookID !== this.audiobookBookID(detail.book)) return detail;
        this.setAudiobookManagerForm(detail.book);
        return detail;
      },
      async openAudiobookDetails(item) {
        if (!item) return null;
        this.audiobookBookDialogOpen = false;
        this.audiobookDetailDialogOpen = true;
        const detail = await this.loadAudiobookBook(item, { open: false });
        if (!detail && this.audiobookDetailDialogOpen) this.audiobookDetailDialogOpen = false;
        return detail;
      },
      openAudiobookEditor(item) {
        this.audiobookDetailDialogOpen = false;
        return this.openAudiobookBook(item);
      },
      closeAudiobookDetails() {
        this.audiobookDetailRequestID += 1;
        this.audiobookDetailDialogOpen = false;
      },
      closeAudiobookBook(force = false) {
        if (!force && this.audiobookManagerBusy()) return;
        if (!force && this.audiobookManagerHasChanges()) {
          this.setAudiobookManagerError(null, "有未保存更改，请先保存");
          return;
        }
        this.audiobookManagerRequestID += 1;
        this.revokeAudiobookManagerCoverPreview();
        this.audiobookBookDialogOpen = false;
      },
      audiobookDescription(item) {
        return item && (item.description || item.summary || item.overview) || "";
      },
      audiobookBookFacts(item) {
        if (!item) return [];
        const facts = [];
        const add = (label, value) => {
          const text = String(value || "").trim();
          if (text) facts.push({ label, value: text });
        };
        add("作者", this.audiobookAuthors(item));
        add("演播", this.audiobookNarrators(item));
        add("系列", this.audiobookSeriesName(item));
        add("序号", item.series_index);
        add("出版", item.publisher);
        add("年份", item.year || item.published_year);
        add("语言", item.language);
        add("分类", this.audiobookNames(item.genres));
        add("ISBN", item.isbn || item.ISBN);
        add("时长", this.audiobookDuration(this.audiobookMediaDuration(item)));
        return facts;
      },
      audiobookChapterKey(chapter, index) {
        return entityID(chapter) || `chapter-${index}`;
      },
      audiobookChapterTitle(chapter, index) {
        return chapter && (chapter.title || chapter.name) || `第 ${index + 1} 章`;
      },
      audiobookChapterGlobalIndex(index, page) {
        return (Math.max(1, Number(page) || 1) - 1) * audiobookChapterPageSize + index;
      },
      audiobookChapterRangeText(chapters, page, total) {
        const items = asArray(chapters);
        const count = Math.max(0, Math.floor(Number(total) || 0));
        if (!items.length) return `0 / ${count} 章`;
        const start = this.audiobookChapterGlobalIndex(0, page) + 1;
        const end = start + items.length - 1;
        return `${start}-${end} / ${Math.max(count, end)} 章`;
      },
      audiobookIsCurrentChapter(chapter, book) {
        if (!this.audiobookCurrentChapter) return false;
        const currentBookID = this.audiobookBookID(this.audiobookCurrentBook);
        const bookID = this.audiobookBookID(book);
        if (currentBookID && bookID && currentBookID !== bookID) return false;
        const currentID = entityID(this.audiobookCurrentChapter);
        return currentID ? entityID(chapter) === currentID : chapter === this.audiobookCurrentChapter;
      },
      audiobookChapterDuration(chapter, book) {
        if (chapter) {
          const start = finiteNumber(chapter.start_seconds, chapter.start_time);
          const end = finiteNumber(chapter.end_seconds, chapter.end_time);
          const duration = this.audiobookMediaDuration(chapter);
          if (duration > 0) return duration;
          if (end > start) return end - start;
        }
        return chapter ? 0 : this.audiobookMediaDuration(book);
      },
      audiobookChapterStreamURL(chapter, book) {
        const value = chapter && (chapter.stream_url || chapter.audio_url || chapter.media_url)
          || book && (book.stream_url || book.audio_url || book.media_url);
        return typeof value === "string" ? value : "";
      },
      audiobookChapterStart(chapter) {
        return Math.max(0, finiteNumber(
          chapter && chapter.start_seconds,
          chapter && chapter.start_time,
          Number(chapter && chapter.start_ms) / 1000,
        ));
      },
      audiobookChapterEnd(chapter) {
        const start = this.audiobookChapterStart(chapter);
        const explicit = finiteNumber(
          chapter && chapter.end_seconds,
          chapter && chapter.end_time,
          Number(chapter && chapter.end_ms) / 1000,
        );
        if (explicit > start) return explicit;
        const duration = this.audiobookChapterDuration(chapter, null);
        return duration > 0 ? start + duration : 0;
      },
      audiobookCanPlaySelectedBook() {
        if (!this.audiobookSelectedBook) return false;
        if (this.audiobookChapterStreamURL(null, this.audiobookSelectedBook)) return true;
        return this.audiobookSelectedChapters.some((chapter) => !!this.audiobookChapterStreamURL(chapter, this.audiobookSelectedBook));
      },
      audiobookResumePosition(book, chapter) {
        const chapterProgress = chapter && chapter.progress && typeof chapter.progress === "object" ? chapter.progress : {};
        const direct = finiteNumber(
          chapter && chapter.position_seconds,
          chapter && chapter.progress_seconds,
          chapterProgress.position_seconds,
          chapterProgress.current_time,
          Number(chapter && chapter.position_ms) / 1000,
          Number(chapterProgress.position_ms) / 1000,
        );
        if (direct > 0) return direct;
        const progress = book && book.progress && typeof book.progress === "object" ? book.progress : {};
        const progressChapterValue = progress.chapter_id == null ? progress.track_id : progress.chapter_id;
        const progressChapterID = progressChapterValue == null ? "" : String(progressChapterValue);
        const currentChapterID = entityID(chapter);
        if (!chapter || !progressChapterID || progressChapterID === currentChapterID) {
          return Math.max(0, finiteNumber(
            progress.position_seconds,
            progress.current_time,
            Number(progress.position_ms) / 1000,
            book && book.position_seconds,
            Number(book && book.position_ms) / 1000,
          ));
        }
        return 0;
      },
      audiobookPreferredChapter(book, chapters) {
        if (!chapters.length) return null;
        const progress = book && book.progress && typeof book.progress === "object" ? book.progress : {};
        const chapterValue = progress.chapter_id == null ? progress.track_id : progress.chapter_id;
        const chapterID = chapterValue == null ? "" : String(chapterValue);
        if (chapterID) {
          const match = chapters.find((chapter) => entityID(chapter) === chapterID);
          if (match) return match;
        }
        const chapterIndex = Number(progress.chapter_index);
        const pageIndex = chapterIndex - this.audiobookChapterGlobalIndex(0, this.audiobookChapterPage);
        return Number.isInteger(pageIndex) && chapters[pageIndex] ? chapters[pageIndex] : chapters[0];
      },
      async startAudiobook(item) {
        let detail = null;
        if (this.audiobookDetailLoaded && this.audiobookSelectedBook && this.audiobookBookID(this.audiobookSelectedBook) === this.audiobookBookID(item)) {
          detail = { book: this.audiobookSelectedBook, chapters: this.audiobookSelectedChapters };
        } else {
          detail = await this.loadAudiobookBook(item, { open: false });
        }
        if (!detail) return;
        const chapter = this.audiobookPreferredChapter(detail.book, detail.chapters);
        this.playAudiobookChapter(chapter, detail.book, detail.chapters, {
          fromSelectedPage: true,
          position: this.audiobookResumePosition(detail.book, chapter),
        });
      },
      playSelectedAudiobook() {
        if (!this.audiobookSelectedBook) return;
        const chapter = this.audiobookPreferredChapter(this.audiobookSelectedBook, this.audiobookSelectedChapters);
        this.playAudiobookChapter(chapter, this.audiobookSelectedBook, this.audiobookSelectedChapters, {
          fromSelectedPage: true,
          position: this.audiobookResumePosition(this.audiobookSelectedBook, chapter),
        });
      },
      playAudiobookChapter(chapter, book, chapters, options = {}) {
        const nextBook = book || this.audiobookSelectedBook || this.audiobookCurrentBook;
        const chapterList = asArray(chapters).length ? chapters : this.audiobookSelectedChapters;
        const nextChapters = asArray(chapterList).slice(0, audiobookChapterPageSize);
        const source = this.audiobookChapterStreamURL(chapter, nextBook);
        if (!nextBook || !source) {
          this.showNotice("当前书籍没有可用播放地址", "warning");
          return false;
        }

        if (!options.skipProgressFlush) this.flushAudiobookProgress();
        const bookChanged = this.audiobookBookID(this.audiobookCurrentBook) !== this.audiobookBookID(nextBook);
        if (options.fromSelectedPage || bookChanged) {
          this.audiobookPlayerChapterRequestID += 1;
          this.audiobookPlayerChapterLoading = false;
          if (options.fromSelectedPage) {
            this.audiobookPlayerChapterPage = this.audiobookChapterPage;
            this.audiobookPlayerChapterTotal = this.audiobookChapterTotal;
            this.audiobookPlayerChapterNextCursor = this.audiobookChapterNextCursor;
            this.audiobookPlayerChapterPageCursors = { ...this.audiobookChapterPageCursors };
          } else {
            this.audiobookPlayerChapterPage = 1;
            this.audiobookPlayerChapterTotal = this.audiobookChapterPageTotal(nextBook, 1, nextChapters.length, "", 0);
            this.audiobookPlayerChapterNextCursor = "";
            this.audiobookPlayerChapterPageCursors = { 1: "" };
          }
        }
        const sourceChanged = source !== this.audiobookPlayerSource;
        const resume = Math.max(0, Number(options.position) || 0);
        this.audiobookPlaybackAccount = this.audiobookProgressAccount();
        this.audiobookCurrentBook = nextBook;
        this.audiobookCurrentChapter = chapter || null;
        this.audiobookPlayerChapters = asArray(nextChapters);
        this.audiobookPlayerSource = source;
        this.audiobookPlayerCurrentTime = resume;
        this.audiobookPlayerDuration = this.audiobookChapterDuration(chapter, nextBook);
        this.audiobookPlayerPendingSeek = this.audiobookChapterStart(chapter) + resume;
        this.audiobookPlayerShouldPlay = true;
        this.audiobookPlayerNeedsManualPlay = false;
        this.audiobookPlayerLoading = sourceChanged;

        this.$nextTick(() => {
          const audio = this.$refs.audiobookAudio;
          if (!audio) return;
          audio.playbackRate = this.audiobookPlaybackRate;
          if (sourceChanged) {
            audio.load();
            return;
          }
          this.applyAudiobookPendingSeek(audio);
          this.requestAudiobookPlayback(audio, true);
        });
        return true;
      },
      async loadAudiobookPlayerChapterPage(page) {
        if (this.audiobookPlayerChapterLoading) return null;
        const book = this.audiobookCurrentBook;
        const bookID = this.audiobookBookID(book);
        const nextPage = Math.max(1, Math.floor(Number(page) || 1));
        const cursor = this.audiobookPlayerChapterPageCursors[nextPage] || "";
        if (!bookID) return null;
        const requestID = this.audiobookPlayerChapterRequestID + 1;
        this.audiobookPlayerChapterRequestID = requestID;
        this.audiobookPlayerChapterLoading = true;
        try {
          const result = await this.requestAudiobookChapterPage(book, cursor, nextPage);
          if (!result || requestID !== this.audiobookPlayerChapterRequestID || bookID !== this.audiobookBookID(this.audiobookCurrentBook)) return null;
          this.audiobookCurrentBook = result.book;
          this.audiobookPlayerChapters = result.chapters;
          this.audiobookPlayerChapterPage = nextPage;
          this.audiobookPlayerChapterTotal = this.audiobookChapterPageTotal(
            result.book,
            nextPage,
            result.chapters.length,
            result.next,
            this.audiobookPlayerChapterTotal,
          );
          this.audiobookPlayerChapterNextCursor = result.next;
          this.audiobookPlayerChapterPageCursors = this.audiobookChapterCursors(this.audiobookPlayerChapterPageCursors, nextPage, result.next);
          return result.chapters;
        } catch (error) {
          if (requestID === this.audiobookPlayerChapterRequestID) this.showNotice(error.message || "读取章节失败", "warning");
          return null;
        } finally {
          if (requestID === this.audiobookPlayerChapterRequestID) this.audiobookPlayerChapterLoading = false;
        }
      },
      applyAudiobookPendingSeek(audio) {
        if (!audio || this.audiobookPlayerPendingSeek == null) return;
        const maximum = Number.isFinite(audio.duration) ? audio.duration : this.audiobookPlayerPendingSeek;
        audio.currentTime = clamp(Number(this.audiobookPlayerPendingSeek) || 0, 0, Math.max(0, maximum));
        this.audiobookPlayerPendingSeek = null;
      },
      handleAudiobookPlaybackRejection(error, automatic) {
        if (!error || error.name !== "NotAllowedError") return false;
        const firstRejection = !this.audiobookPlayerNeedsManualPlay;
        this.audiobookPlayerNeedsManualPlay = true;
        this.audiobookPlayerShouldPlay = false;
        this.audiobookPlayerPlaying = false;
        if (automatic && firstRejection) this.showNotice("浏览器已阻止自动播放，请点击播放", "warning");
        return false;
      },
      requestAudiobookPlayback(audio, automatic = false) {
        if (!audio) return Promise.resolve(false);
        try {
          return Promise.resolve(audio.play()).then(() => {
            this.audiobookPlayerNeedsManualPlay = false;
            return true;
          }, (error) => this.handleAudiobookPlaybackRejection(error, automatic));
        } catch (error) {
          return Promise.resolve(this.handleAudiobookPlaybackRejection(error, automatic));
        }
      },
      handleAudiobookMetadata(event) {
        const audio = event && event.currentTarget || this.$refs.audiobookAudio;
        if (!audio) return;
        this.audiobookPlayerLoading = false;
        this.audiobookPlayerDuration = this.audiobookChapterDuration(this.audiobookCurrentChapter, this.audiobookCurrentBook)
          || Math.max(0, Number(audio.duration) - this.audiobookChapterStart(this.audiobookCurrentChapter));
        audio.playbackRate = this.audiobookPlaybackRate;
        this.applyAudiobookPendingSeek(audio);
        this.syncAudiobookPlayerState({ currentTarget: audio });
        if (this.audiobookPlayerShouldPlay) this.requestAudiobookPlayback(audio, true);
      },
      syncAudiobookPlayerState(event) {
        const audio = event && event.currentTarget || this.$refs.audiobookAudio;
        if (!audio) return;
        const start = this.audiobookChapterStart(this.audiobookCurrentChapter);
        const end = this.audiobookChapterEnd(this.audiobookCurrentChapter);
        const duration = this.audiobookChapterDuration(this.audiobookCurrentChapter, this.audiobookCurrentBook)
          || Math.max(0, Number(audio.duration) - start);
        this.audiobookPlayerCurrentTime = clamp(Number(audio.currentTime) - start, 0, duration || Number(audio.currentTime));
        this.audiobookPlayerDuration = duration;
        this.audiobookPlayerPlaying = !audio.paused;
        if (!audio.paused) this.queueAudiobookProgress();

        if (end > start && audio.currentTime >= end - 0.12 && !this.audiobookChapterTransitioning) {
          this.audiobookChapterTransitioning = true;
          window.setTimeout(async () => {
            try {
              if (this.audiobookHasAdjacentChapter(1)) await this.playAdjacentAudiobookChapter(1);
              else audio.pause();
            } finally {
              this.audiobookChapterTransitioning = false;
            }
          }, 0);
        }
      },
      handleAudiobookPlay(event) {
        this.audiobookPlayerNeedsManualPlay = false;
        this.audiobookPlayerShouldPlay = true;
        this.syncAudiobookPlayerState(event);
      },
      handleAudiobookPause(event) {
        this.syncAudiobookPlayerState(event);
        if (this.audiobookPlayerLoading) return;
        this.audiobookPlayerShouldPlay = false;
        this.queueAudiobookProgress(true);
      },
      handleAudiobookEnded() {
        this.audiobookPlayerPlaying = false;
        if (this.audiobookChapterTransitioning) return;
        if (this.audiobookHasAdjacentChapter(1)) void this.playAdjacentAudiobookChapter(1);
        else this.queueAudiobookProgress(true);
      },
      handleAudiobookError() {
        this.audiobookPlayerLoading = false;
        this.audiobookPlayerShouldPlay = false;
        this.audiobookPlayerNeedsManualPlay = false;
        this.audiobookPlayerPlaying = false;
        this.showNotice("有声书音频加载失败", "warning");
      },
      toggleAudiobookPlayback() {
        const audio = this.$refs.audiobookAudio;
        if (!audio || !this.audiobookPlayerSource) return;
        if (audio.paused) this.requestAudiobookPlayback(audio);
        else audio.pause();
      },
      seekAudiobookBy(seconds) {
        const audio = this.$refs.audiobookAudio;
        if (!audio) return;
        const start = this.audiobookChapterStart(this.audiobookCurrentChapter);
        const duration = this.audiobookPlayerSeekMax();
        const next = clamp(this.audiobookPlayerCurrentTime + Number(seconds || 0), 0, duration);
        audio.currentTime = start + next;
        this.syncAudiobookPlayerState({ currentTarget: audio });
        this.queueAudiobookProgress();
      },
      seekAudiobookPlayer(event) {
        const audio = this.$refs.audiobookAudio;
        if (!audio) return;
        const next = clamp(Number(event.target.value) || 0, 0, this.audiobookPlayerSeekMax());
        audio.currentTime = this.audiobookChapterStart(this.audiobookCurrentChapter) + next;
        this.syncAudiobookPlayerState({ currentTarget: audio });
        this.queueAudiobookProgress();
      },
      audiobookPlayerSeekMax() {
        return Math.max(1, Number(this.audiobookPlayerDuration) || 0);
      },
      setAudiobookPlaybackRate(value) {
        const rate = [0.75, 1, 1.25, 1.5, 1.75, 2].includes(Number(value)) ? Number(value) : 1;
        this.audiobookPlaybackRate = rate;
        const audio = this.$refs.audiobookAudio;
        if (audio) audio.playbackRate = rate;
        this.queueAudiobookProgress();
      },
      audiobookCurrentChapterPageIndex() {
        if (!this.audiobookCurrentChapter) return -1;
        const currentID = entityID(this.audiobookCurrentChapter);
        return this.audiobookPlayerChapters.findIndex((chapter) => {
          if (currentID) return entityID(chapter) === currentID;
          return chapter === this.audiobookCurrentChapter;
        });
      },
      audiobookCurrentChapterIndex() {
        const index = this.audiobookCurrentChapterPageIndex();
        return index < 0 ? -1 : this.audiobookChapterGlobalIndex(index, this.audiobookPlayerChapterPage);
      },
      audiobookCurrentChapterKey() {
        if (!this.audiobookCurrentChapter) return "";
        const id = entityID(this.audiobookCurrentChapter);
        if (id) return id;
        const index = this.audiobookCurrentChapterIndex();
        return index >= 0 ? this.audiobookChapterKey(this.audiobookCurrentChapter, index) : "";
      },
      audiobookHasAdjacentChapter(offset) {
        if (this.audiobookPlayerChapterLoading) return false;
        const index = this.audiobookCurrentChapterPageIndex();
        const next = index < 0 && offset > 0 ? 0 : index + offset;
        if (next >= 0 && next < this.audiobookPlayerChapters.length) return true;
        if (offset > 0) return index >= 0 && !!this.audiobookPlayerChapterNextCursor;
        return offset < 0 && index === 0 && this.audiobookPlayerChapterPage > 1;
      },
      async playAdjacentAudiobookChapter(offset) {
        if (this.audiobookPlayerChapterLoading) return false;
        const index = this.audiobookCurrentChapterPageIndex();
        const next = index < 0 && offset > 0 ? 0 : index + offset;
        if (next >= 0 && next < this.audiobookPlayerChapters.length) {
          return this.playAudiobookChapter(
            this.audiobookPlayerChapters[next],
            this.audiobookCurrentBook,
            this.audiobookPlayerChapters,
          );
        }
        if (offset > 0 && this.audiobookPlayerChapterNextCursor) {
          this.flushAudiobookProgress();
          const chapters = await this.loadAudiobookPlayerChapterPage(this.audiobookPlayerChapterPage + 1);
          return chapters && chapters.length
            ? this.playAudiobookChapter(chapters[0], this.audiobookCurrentBook, chapters, { skipProgressFlush: true })
            : false;
        }
        if (offset < 0 && index === 0 && this.audiobookPlayerChapterPage > 1) {
          this.flushAudiobookProgress();
          const chapters = await this.loadAudiobookPlayerChapterPage(this.audiobookPlayerChapterPage - 1);
          return chapters && chapters.length
            ? this.playAudiobookChapter(chapters[chapters.length - 1], this.audiobookCurrentBook, chapters, { skipProgressFlush: true })
            : false;
        }
        return false;
      },
      selectAudiobookChapter(event) {
        const key = String(event.target.value || "");
        const index = this.audiobookPlayerChapters.findIndex((chapter, chapterIndex) => this.audiobookChapterKey(chapter, this.audiobookChapterGlobalIndex(chapterIndex, this.audiobookPlayerChapterPage)) === key);
        if (index >= 0) {
          this.playAudiobookChapter(this.audiobookPlayerChapters[index], this.audiobookCurrentBook, this.audiobookPlayerChapters);
        }
      },
      openAudiobookPlayer() {
        if (this.audiobookCurrentBook) this.audiobookPlayerOpen = true;
      },
      closeAudiobookPlayer() {
        this.audiobookPlayerOpen = false;
      },
      toggleAudiobookPlayerCollapsed() {
        this.audiobookPlayerCollapsed = !this.audiobookPlayerCollapsed;
      },
      audiobookProgressPayload() {
        const account = this.audiobookProgressAccount();
        if (!account || account !== this.audiobookPlaybackAccount) return null;
        const bookID = entityID(this.audiobookCurrentBook);
        if (!bookID) return null;
        const chapterIndex = this.audiobookCurrentChapterIndex();
        const positionSeconds = Math.max(0, Number(this.audiobookPlayerCurrentTime) || 0);
        const durationSeconds = Math.max(0, Number(this.audiobookPlayerDuration) || 0);
        return {
          book_id: bookID,
          chapter_id: entityID(this.audiobookCurrentChapter) || null,
          track_id: entityID(this.audiobookCurrentChapter) || "",
          chapter_index: chapterIndex >= 0 ? chapterIndex : null,
          position_seconds: positionSeconds,
          duration_seconds: durationSeconds,
          position_ms: Math.round(positionSeconds * 1000),
          duration_ms: Math.round(durationSeconds * 1000),
          playback_rate: this.audiobookPlaybackRate,
          completed: this.audiobookPlayerDuration > 0 && this.audiobookPlayerCurrentTime >= this.audiobookPlayerDuration - 1,
        };
      },
      queueAudiobookProgress(force = false) {
        const payload = this.audiobookProgressPayload();
        if (!payload) return;
        const elapsed = Date.now() - this.audiobookProgressLastSavedAt;
        this.saveAudiobookProgress(payload, force ? 0 : Math.max(0, 5000 - elapsed));
      },
      flushAudiobookProgress() {
        const payload = this.audiobookProgressPayload();
        if (!payload) return;
        this.saveAudiobookProgress(payload);
      },
      audiobookProgressAccount() {
        return this.auth && this.auth.authenticated ? String(this.auth.username || "") : "";
      },
      getAudiobookProgressQueue() {
        if (!this.audiobookProgressQueue) {
          this.audiobookProgressQueue = window.FlowpanAudiobookProgress.create({
            account: () => this.audiobookProgressAccount(),
            send: async (payload) => {
              this.audiobookProgressLastSavedAt = Date.now();
              responseOK(await this.requestJSON(`${audiobookAPI}/progress`, {
                method: "POST", strictCode: true, keepalive: true, timeoutMs: 15000,
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify(payload),
              }), "保存播放进度失败");
            },
          });
        }
        return this.audiobookProgressQueue;
      },
      syncAudiobookProgressAccount() {
        const account = this.audiobookProgressAccount();
        if (this.audiobookPlaybackAccount && this.audiobookPlaybackAccount !== account) {
          const audio = this.$refs.audiobookAudio;
          if (audio) audio.pause();
        }
        this.getAudiobookProgressQueue().resume();
      },
      saveAudiobookProgress(payload, delay = 0) {
        this.getAudiobookProgressQueue().enqueue(payload, delay);
      },

      async loadAudiobookServicePage(options = {}) {
        await Promise.all([
          this.loadAudiobookConfig(options),
          this.loadAudiobookStatus({ quiet: true }),
        ]);
      },
      async loadAudiobookConfig(options = {}) {
        if (this.isAudiobookBusy("config") || this.isAudiobookBusy("configSave")) return;
        const requestID = this.audiobookConfigRequestID + 1;
        this.audiobookConfigRequestID = requestID;
        this.setAudiobookBusy("config", true);
        try {
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/config`), "读取有声书服务配置失败");
          if (requestID !== this.audiobookConfigRequestID) return;
          this.audiobookServiceConfig = normalizeAudiobookConfig(data);
          this.ensureAudiobookAuthorVisibility();
          this.audiobookConfigLoaded = true;
        } catch (error) {
          if (requestID !== this.audiobookConfigRequestID) return;
          this.audiobookConfigLoaded = false;
          if (!options.quiet) this.showNotice(error.message || "读取有声书服务配置失败", "warning");
        } finally {
          if (requestID === this.audiobookConfigRequestID) this.setAudiobookBusy("config", false);
        }
      },
      normalizeAudiobookScanInterval() {
        const minutes = Math.round(Number(this.audiobookServiceConfig.scan_interval_minutes));
        this.audiobookServiceConfig.scan_interval_minutes = Number.isFinite(minutes) ? clamp(minutes, 5, 1440) : 20;
      },
      openAudiobookRootPicker() {
        if (typeof this.openDirPicker !== "function") return;
        this.openDirPicker("audiobook", "local", "选择有声书库目录", "root", this.audiobookServiceConfig.root || "");
      },
      audiobookCloudState() { return this.audiobookStatus && this.audiobookStatus.cloud || {}; },
      openAudiobookCloudPicker() {
 this.openDirPicker("audiobook", "cloud", "选择有声书网盘目录", "cloud_path", this.audiobookServiceConfig.cloud_path || "/");
 },
 async syncAudiobookCloud(full) {
 if (this.isAudiobookBusy("cloudSync")) return;
 if (!(await this.saveAudiobookConfig({quiet:true}))) return;
 this.setAudiobookBusy("cloudSync",true);
 try { responseOK(await this.requestJSON(`${audiobookAPI}/cloud/sync`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({full})}),"启动网盘同步失败"); this.showNotice(full ? "有声书全量同步已启动" : "共用事件增量已启动", "success"); await this.loadAudiobookStatus({quiet:true,force:true});this.scheduleAudiobookStatusPoll(true); }
 catch(error) {this.showNotice(error.message,"warning");} finally {this.setAudiobookBusy("cloudSync",false);}
 },
 async saveAudiobookConfig(options = {}) {
        if (this.isAudiobookBusy("configSave")) return false;
        this.audiobookConfigRequestID += 1;
        this.setAudiobookBusy("config", false);
        this.setAudiobookBusy("configSave", true);
        try {
          this.normalizeAudiobookScanInterval();
          const body = {
            enabled: !!this.audiobookServiceConfig.enabled,
            root: this.audiobookServiceConfig.root.trim(),
 cloud_enabled: !!this.audiobookServiceConfig.cloud_enabled, cloud_path: this.audiobookServiceConfig.cloud_path.trim(),
            scan_interval_minutes: this.audiobookServiceConfig.scan_interval_minutes,
            show_authors: this.audiobookServiceConfig.show_authors !== false,
          };
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/config`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
          }), "保存有声书服务配置失败");
          this.audiobookServiceConfig = normalizeAudiobookConfig(data);
          this.ensureAudiobookAuthorVisibility();
          this.audiobookConfigLoaded = true;
          if (!options.quiet) this.showNotice("有声书服务配置已保存", "success");
          return true;
        } catch (error) {
          if (!options.quiet) this.showNotice(error.message || "保存有声书服务配置失败", "warning");
          return false;
        } finally {
          this.setAudiobookBusy("configSave", false);
        }
      },
      async loadAudiobookStatus(options = {}) {
        if (this.isAudiobookBusy("status") && !options.force) return;
        const requestID = this.audiobookStatusRequestID + 1;
        this.audiobookStatusRequestID = requestID;
        this.setAudiobookBusy("status", true);
        try {
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/status`), "读取有声书扫描状态失败");
          if (requestID !== this.audiobookStatusRequestID) return;
          this.audiobookStatus = data;
          this.audiobookStatusLoaded = true;
          this.scheduleAudiobookStatusPoll(this.audiobookScanRunning(data) || !!(data.cloud && data.cloud.running));
        } catch (error) {
          if (requestID !== this.audiobookStatusRequestID) return;
          this.audiobookStatusLoaded = false;
          if (!options.quiet) this.showNotice(error.message || "读取有声书扫描状态失败", "warning");
        } finally {
          if (requestID === this.audiobookStatusRequestID) this.setAudiobookBusy("status", false);
        }
      },
      scheduleAudiobookStatusPoll(enabled) {
        if (this.audiobookStatusPollTimer) window.clearTimeout(this.audiobookStatusPollTimer);
        this.audiobookStatusPollTimer = null;
        if (!enabled || this.activeNav !== "audiobook" || this.audiobookModule !== "service") return;
        this.audiobookStatusPollTimer = window.setTimeout(() => {
          this.audiobookStatusPollTimer = null;
          if (this.activeNav !== "audiobook" || this.audiobookModule !== "service") return;
          if (document.hidden) {
            this.scheduleAudiobookStatusPoll(true);
            return;
          }
          void this.loadAudiobookStatus({ quiet: true });
        }, 3000);
      },
      audiobookStatusMetric(key) {
        if (!this.audiobookStatusLoaded || !this.audiobookStatus) return "-";
        const library = this.audiobookStatus.library && typeof this.audiobookStatus.library === "object"
          ? this.audiobookStatus.library
          : this.audiobookStatus.stats && typeof this.audiobookStatus.stats === "object"
            ? this.audiobookStatus.stats
            : {};
        const aliases = {
          books: ["books", "book_count", "books_seen"],
          authors: ["authors", "author_count"],
          series: ["series", "series_count"],
          chapters: ["chapters", "tracks", "track_count", "files_seen"],
        };
        for (const name of aliases[key] || [key]) {
          if (Object.prototype.hasOwnProperty.call(library, name)) return library[name];
          if (Object.prototype.hasOwnProperty.call(this.audiobookStatus, name)) return this.audiobookStatus[name];
        }
        return "-";
      },
      audiobookScanRecord(status) {
        const value = status || this.audiobookStatus || {};
        if (value.running === true || value.status === "running") return value;
        return value.current_scan || value.scan || value.latest_scan || value.latest_run || value;
      },
      audiobookScanRunning(status) {
        const value = this.audiobookScanRecord(status);
        return !!(value && (value.running === true || value.status === "running"));
      },
      audiobookScanProcessed() {
        const scan = this.audiobookScanRecord();
        return finiteNumber(
          scan.processed,
          scan.files_processed,
        );
      },
      audiobookScanTotal() {
        const scan = this.audiobookScanRecord();
        return finiteNumber(
          scan.total,
          scan.files_total,
        );
      },
      audiobookScanTimestamp() {
        const scan = this.audiobookScanRecord();
        const stats = this.audiobookStatus && (this.audiobookStatus.stats || this.audiobookStatus.library) || {};
        return this.audiobookStatus && this.audiobookStatus.latest_scan_at
          || stats.latest_scan_at
          || scan.last_scan_at || scan.finished_at || scan.started_at || "";
      },
      audiobookScanPhase() {
        const scan = this.audiobookScanRecord();
        return scan.phase || "扫描中";
      },
      audiobookScanCurrent() {
        const scan = this.audiobookScanRecord();
        return scan.current || scan.current_path || scan.root_path || "正在读取书库";
      },
      audiobookScanProgress() {
        if (!this.audiobookScanRunning()) return 0;
        const total = this.audiobookScanTotal();
        const processed = this.audiobookScanProcessed();
        return total > 0 ? clamp(processed / total * 100, 0, 100) : 0;
      },
      audiobookScanStatusText() {
        if (!this.audiobookStatusLoaded) return "未读取";
        if (this.audiobookScanRunning()) return "扫描中";
        if (this.audiobookScanRecord().status === "failed") return "上次失败";
        return this.audiobookServiceConfig.enabled ? "待命" : "未启用";
      },
      async runAudiobookScan() {
        if (!(await this.saveAudiobookConfig({ quiet: true }))) return;
        this.audiobookStatusRequestID += 1;
        this.setAudiobookBusy("status", false);
        this.setAudiobookBusy("scan", true);
        try {
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/scan`, { method: "POST" }), "启动有声书扫描失败");
          this.audiobookStatus = { ...(this.audiobookStatus || {}), ...data };
          this.audiobookStatusLoaded = true;
          this.showNotice("有声书扫描任务已提交", "success");
          await this.loadAudiobookStatus({ quiet: true, force: true });
        } catch (error) {
          this.showNotice(error.message || "启动有声书扫描失败", "warning");
        } finally {
          this.setAudiobookBusy("scan", false);
        }
      },
      async stopAudiobookScan() {
        this.audiobookStatusRequestID += 1;
        this.setAudiobookBusy("status", false);
        this.setAudiobookBusy("scanStop", true);
        try {
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/scan/stop`, { method: "POST" }), "停止有声书扫描失败");
          if (this.audiobookStatus) this.audiobookStatus = { ...this.audiobookStatus, ...data };
          this.showNotice(data.stopped === false ? "当前没有运行中的扫描任务" : "已请求停止有声书扫描", data.stopped === false ? "warning" : "success");
          await this.loadAudiobookStatus({ quiet: true, force: true });
        } catch (error) {
          this.showNotice(error.message || "停止有声书扫描失败", "warning");
        } finally {
          this.setAudiobookBusy("scanStop", false);
        }
      },
      async loadAudiobookLogs(options = {}) {
        const page = this.audiobookLogPage;
        const requestKey = `${page}:${this.audiobookLogPageSize}`;
        if (this.isAudiobookBusy("logs") && this.audiobookLogRequestKey === requestKey) return;
        const requestID = this.audiobookLogRequestID + 1;
        this.audiobookLogRequestID = requestID;
        this.audiobookLogRequestKey = requestKey;
        this.setAudiobookBusy("logs", true);
        try {
          const params = new URLSearchParams({ page: String(page), limit: String(this.audiobookLogPageSize) });
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/logs?${params}`), "读取有声书扫描日志失败");
          if (requestID !== this.audiobookLogRequestID) return;
          this.audiobookScanLogs = asArray(data.items).length ? data.items : asArray(data.logs);
          this.audiobookLogTotal = Number.isFinite(Number(data.total)) ? Number(data.total) : this.audiobookScanLogs.length;
          this.audiobookLogPage = Number(data.page) > 0 ? Number(data.page) : page;
          this.audiobookLogsLoaded = true;
        } catch (error) {
          if (requestID !== this.audiobookLogRequestID) return;
          this.audiobookLogsLoaded = false;
          if (!options.quiet) this.showNotice(error.message || "读取有声书扫描日志失败", "warning");
        } finally {
          if (requestID === this.audiobookLogRequestID) {
            this.audiobookLogRequestKey = "";
            this.setAudiobookBusy("logs", false);
          }
        }
      },
      async clearAudiobookLogs() {
        if (this.isAudiobookBusy("logsClear")) return;
        this.setAudiobookBusy("logsClear", true);
        try {
          const data = responseOK(await this.requestJSON(`${audiobookAPI}/logs`, { method: "DELETE" }), "清理有声书扫描日志失败");
          this.audiobookLogPage = 1;
          this.audiobookScanLogs = [];
          this.audiobookLogTotal = 0;
          this.audiobookLogsLoaded = true;
          this.showNotice(`已清理 ${data.deleted || 0} 条扫描日志`, "success");
          await this.loadAudiobookLogs({ quiet: true });
        } catch (error) {
          this.showNotice(error.message || "清理有声书扫描日志失败", "warning");
        } finally {
          this.setAudiobookBusy("logsClear", false);
        }
      },
      audiobookLogTotalPages() {
        return pagination.totalPages(this.audiobookLogTotal, this.audiobookLogPageSize);
      },
      audiobookLogRangeText() {
        return pagination.rangeText(this.audiobookLogTotal, this.audiobookLogPage, this.audiobookLogPageSize);
      },
      async setAudiobookLogPage(page) {
        await pagination.setPage(this, "audiobookLogPage", page, this.audiobookLogTotal, this.audiobookLogPageSize, {
          hasData: this.audiobookScanLogs.length,
          load() { return this.loadAudiobookLogs({ quiet: true }); },
        });
      },
      audiobookLogStatusText(status) {
        return ({ queued: "等待", running: "扫描中", success: "完成", completed: "完成", failed: "失败", skipped: "跳过", stopped: "已停止" })[status] || status || "-";
      },
      audiobookLogIsCloud(item) {
        const path = String(item && (item.path || item.root_path) || "").replace(/\\/g, "/");
        return /(?:^|\/)audiobook-cloud\/account-[^/]+\/[^/]+\/catalog(?:\/|$)/.test(path);
      },
      audiobookLogTitle(item) {
        if (!item) return "-";
        const title = item.title || item.book_title || item.name;
        if (title) return title;
        if (this.audiobookLogIsCloud(item)) return "网盘音频入库";
        const path = String(item.path || item.root_path || "").replace(/[\\/]+$/, "");
        return path.split(/[\\/]/).pop() || item.path || item.root_path || "-";
      },
      audiobookLogChanges(item) {
        const labels = { added_tracks: "新增", updated_tracks: "更新", renamed_tracks: "改名", unchanged_tracks: "复用", missing_tracks: "缺失" };
        return Object.entries(labels).filter(([key]) => Number(item && item[key]) > 0).map(([key, label]) => `${label} ${item[key]}`).join(" · ");
      },
      audiobookLogProcessed(item) {
        if (!item) return "-";
        if (item.processed != null || item.total != null) return `${item.processed == null ? "-" : item.processed}${item.total == null ? "" : ` / ${item.total}`}`;
        const parts = [];
        if (item.files_seen != null) parts.push(`${item.files_seen} 文件`);
        if (item.books_seen != null) parts.push(`${item.books_seen} 本`);
        return parts.join(" · ") || "-";
      },
    },
    sectionTemplate: `
          <section v-else-if="activeNav === 'audiobook'" class="config-panel audiobook-panel" :class="{ 'audiobook-library-panel': audiobookIsCollectionModule() }">
            <div class="audiobook-shell">
              <div class="audiobook-module-bar">
                <div class="audiobook-module-tabs" role="tablist" aria-label="有声书模块">
                  <button
                    v-for="tab in audiobookTabs()"
                    :key="tab.key"
                    class="button"
                    :class="{ active: audiobookTabIsActive(tab) }"
                    type="button"
                    :disabled="tab.disabled"
                    :title="tab.label"
                    @click="setAudiobookModule(tab.key)"
                  >{{ tab.label }}</button>
                </div>
              </div>

              <article v-if="audiobookIsCollectionModule()" class="audiobook-library-card">
                <header class="audiobook-content-head">
                  <div class="audiobook-heading-copy">
                    <button v-if="audiobookCollectionFilter" class="audiobook-back-button" type="button" aria-label="返回上一级" title="返回上一级" @click="clearAudiobookCollectionFilter()"><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m12 5-7 7 7 7M5 12h14"/></svg></button>
                    <span><strong>{{ audiobookModuleHeading() }}</strong><small>{{ audiobookModuleSummary() }}</small></span>
                  </div>
                  <div class="audiobook-content-actions" :class="{ 'has-library-search': audiobookModule === 'library' }">
                    <form v-if="audiobookModule === 'library'" novalidate class="audiobook-inline-search" :class="{ 'is-open': audiobookSearchOpen }" @submit.prevent="searchAudiobooks()" @focusout="collapseAudiobookSearch($event)">
                      <button class="button audiobook-search-toggle" type="button" aria-label="搜索有声书" title="搜索有声书" :aria-expanded="audiobookSearchOpen" aria-controls="audiobook-search-input" @click="audiobookSearchOpen ? searchAudiobooks() : openAudiobookSearch()"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4 4"/></svg></button>
                      <div v-if="audiobookSearchOpen" class="audiobook-inline-search-field">
                        <input id="audiobook-search-input" ref="audiobookSearchInput" v-model="audiobookQuery" class="input" type="search" :placeholder="audiobookSearchPlaceholder()" aria-label="搜索有声书" @keydown.esc.prevent="closeAudiobookSearch()">
                        <button v-if="audiobookQuery" class="audiobook-search-clear" type="button" title="清空搜索" aria-label="清空搜索" @click="clearAudiobookSearch()">&#215;</button>
                      </div>
                    </form>
                    <label class="audiobook-page-size"><span>每页</span><select v-model.number="audiobookPageSize" class="input" aria-label="每页数量" @change="setAudiobookPageSize()"><option :value="12">12</option><option :value="24">24</option><option :value="48">48</option></select></label>
                    <div class="audiobook-view-toggle" role="group" aria-label="显示方式">
                      <button class="button" :class="{ active: audiobookViewMode === 'grid' }" type="button" title="封面网格" aria-label="封面网格" @click="setAudiobookViewMode('grid')"><span class="audiobook-grid-icon" aria-hidden="true"></span></button>
                      <button class="button" :class="{ active: audiobookViewMode === 'list' }" type="button" title="列表" aria-label="列表" @click="setAudiobookViewMode('list')"><span class="audiobook-list-icon" aria-hidden="true"></span></button>
                    </div>
                    <button class="button primary" type="button" :disabled="isAudiobookBusy('list')" @click="loadAudiobookList()">刷新</button>
                  </div>
                </header>

                <form v-if="audiobookModule !== 'authors' && audiobookModule !== 'library'" novalidate class="audiobook-search" @submit.prevent="searchAudiobooks()">
                  <input ref="audiobookSearchInput" v-model="audiobookQuery" class="input" type="search" :placeholder="audiobookSearchPlaceholder()" aria-label="搜索有声书" @keydown.esc.prevent="closeAudiobookSearch()">
                  <button v-if="audiobookQuery" class="audiobook-search-clear" type="button" title="清空搜索" aria-label="清空搜索" @click="clearAudiobookSearch()">&#215;</button>
                  <button class="button primary" type="submit" :disabled="isAudiobookBusy('list')">搜索</button>
                </form>

                <div class="audiobook-catalog" :class="['is-' + audiobookViewMode, { loading: isAudiobookBusy('list'), 'is-book-covers': audiobookModule === 'library' || audiobookModule === 'listening' || audiobookModule === 'authors' || !!audiobookCollectionFilter, 'is-series-summary': audiobookModule === 'series' && !audiobookCollectionFilter && audiobookViewMode === 'grid' }]">
                  <div v-if="!audiobookItems.length && isAudiobookBusy('list')" class="audiobook-empty-state">读取中...</div>
                  <div v-else-if="!audiobookItems.length" class="audiobook-empty-state">{{ audiobookQuery ? '没有匹配结果' : (audiobookListLoaded ? '暂无有声书数据' : '尚未读取有声书数据') }}</div>
                  <article
                    v-for="(item, index) in audiobookItems"
                    :key="audiobookItemKey(item, index)"
                    class="audiobook-catalog-item"
                    :class="{ 'is-series-summary': audiobookModule === 'series' && !audiobookCollectionFilter && audiobookViewMode === 'grid', 'is-author-summary': audiobookModule === 'authors' && !audiobookCollectionFilter, 'is-collection-summary': (audiobookModule === 'authors' || audiobookModule === 'series') && !audiobookCollectionFilter }"
                    :role="(audiobookModule === 'authors' || audiobookModule === 'series') && !audiobookCollectionFilter ? 'button' : null"
                    :tabindex="(audiobookModule === 'authors' || audiobookModule === 'series') && !audiobookCollectionFilter ? 0 : null"
                    @click="(audiobookModule === 'authors' || audiobookModule === 'series') && !audiobookCollectionFilter && openAudiobookItem(item)"
                    @keydown.enter.prevent="(audiobookModule === 'authors' || audiobookModule === 'series') && !audiobookCollectionFilter && openAudiobookItem(item)"
                  >
                    <button v-if="audiobookModule !== 'series' || audiobookCollectionFilter || audiobookCoverURL(item)" class="audiobook-cover-button" type="button" @click.stop="openAudiobookItem(item)">
                      <span class="audiobook-cover" :class="{ 'audiobook-series-cover': audiobookModule === 'series' && !audiobookCollectionFilter && audiobookViewMode === 'grid' }">
                        <img v-if="audiobookCoverURL(item)" :src="audiobookCoverURL(item)" :alt="audiobookItemTitle(item) + '封面'" loading="lazy">
                        <span v-else-if="audiobookModule !== 'series' || audiobookCollectionFilter" class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(item).slice(0, 1) }}</span></span>
                        <span v-if="audiobookModule === 'series' && !audiobookCollectionFilter && audiobookViewMode === 'grid'" class="audiobook-series-count">{{ audiobookSeriesBookCount(item) }}</span>
                      </span>
                    </button>
                    <div class="audiobook-item-copy">
                      <button type="button" @click.stop="openAudiobookItem(item)"><strong>{{ audiobookItemTitle(item) }}</strong></button>
                      <small>{{ audiobookItemSubtitle(item) }}</small>
                      <span v-if="audiobookItemMeta(item)">{{ audiobookItemMeta(item) }}</span>
                      <div v-if="audiobookProgressPercent(item) > 0" class="audiobook-item-progress" :title="'播放进度 ' + audiobookProgressText(item)"><i :style="{ width: audiobookProgressPercent(item) + '%' }"></i><small>{{ audiobookProgressText(item) }}</small></div>
                    </div>
                    <button v-if="audiobookModule !== 'authors' && audiobookModule !== 'series'" class="audiobook-item-edit" type="button" title="编辑书籍" aria-label="编辑书籍" @click.stop="openAudiobookEditor(item)"><span class="audiobook-edit-icon" aria-hidden="true"></span></button>
                    <button v-if="audiobookModule !== 'authors' && audiobookModule !== 'series'" class="audiobook-item-play" type="button" title="播放" aria-label="播放" :disabled="isAudiobookBusy('play-' + audiobookItemKey(item, index))" @click.stop="startAudiobook(item)"><span class="music-control-icon play" aria-hidden="true"></span></button>
                  </article>
                </div>

                <div class="transfer-pager audiobook-pager">
                  <span>{{ audiobookRangeText() }}</span>
                  <div><button class="button transfer-secondary-button" type="button" :disabled="audiobookPage <= 1" @click="setAudiobookPage(audiobookPage - 1)">上一页</button><strong>{{ audiobookPage }} / {{ audiobookTotalPages() }}</strong><button class="button transfer-secondary-button" type="button" :disabled="audiobookPage >= audiobookTotalPages()" @click="setAudiobookPage(audiobookPage + 1)">下一页</button></div>
                </div>
              </article>

              <div v-else-if="audiobookModule === 'service'" class="audiobook-service-grid">
                <article class="audiobook-surface audiobook-service-config">
                  <div class="audiobook-surface-head">
                    <div><strong>有声书服务</strong><small>{{ audiobookConfigLoaded ? '配置已读取' : '等待配置' }}</small></div>
                    <button class="button primary" type="button" :disabled="isAudiobookBusy('configSave')" @click="saveAudiobookConfig()">保存配置</button>
                  </div>
                  <div class="audiobook-service-form">
                    <label class="audiobook-switch-row">
                      <input v-model="audiobookServiceConfig.enabled" type="checkbox">
                      <span aria-hidden="true"></span>
                      <strong>{{ audiobookServiceConfig.enabled ? '服务已启用' : '服务未启用' }}</strong>
                    </label>
                    <div class="audiobook-field audiobook-client-address"><span>客户端连接</span><strong>使用 Flowpan 地址连接 Audiobookshelf 官方客户端</strong><small>在客户端手动填写当前 Flowpan 地址即可，无需添加子路径；不会自动侦测或改写地址。</small></div>
                    <label class="audiobook-field audiobook-root-field"><span>本地入库</span><div class="audiobook-root-picker"><input v-model.trim="audiobookServiceConfig.root" class="input" placeholder="本地有声书目录"><button class="button transfer-secondary-button" type="button" @click="openAudiobookRootPicker()">选择目录</button></div><small>支持音频与 STRM 文件</small></label>
                    <label class="audiobook-switch-row"><input v-model="audiobookServiceConfig.cloud_enabled" type="checkbox"><span aria-hidden="true"></span><strong>网盘直接入库</strong></label>
                    <label v-if="audiobookServiceConfig.cloud_enabled" class="audiobook-field audiobook-root-field"><span>有声书网盘目录</span><div class="audiobook-root-picker"><input v-model.trim="audiobookServiceConfig.cloud_path" class="input" placeholder="/有声书"><button class="button transfer-secondary-button" type="button" @click="openAudiobookCloudPicker()">选择目录</button></div><small>独立音频基线，共用项目事件，不生成 STRM</small></label>
                    <div class="audiobook-service-options">
                      <label class="audiobook-field"><span>扫描间隔</span><div class="audiobook-number-field"><input v-model.number="audiobookServiceConfig.scan_interval_minutes" class="input" type="number" min="5" max="1440" step="1" inputmode="numeric" @change="normalizeAudiobookScanInterval()"><small>分钟</small></div></label>
                      <label class="audiobook-switch-row">
                        <input v-model="audiobookServiceConfig.show_authors" type="checkbox">
                        <span aria-hidden="true"></span>
                        <strong>Web 前端显示作者</strong>
                      </label>
                    </div>
                  </div>
                </article>

                <article class="audiobook-surface audiobook-scan-status">
                  <div class="audiobook-surface-head">
                    <div><strong>扫描状态</strong><small>{{ audiobookDateTime(audiobookScanTimestamp(), '尚未扫描') }}</small></div>
                    <span class="status-pill" :class="{ live: audiobookScanRunning() }">{{ audiobookScanStatusText() }}</span>
                  </div>
                  <div class="audiobook-status-stats">
                    <div><span>书籍</span><strong>{{ audiobookStatusMetric('books') }}</strong></div>
                    <div><span>作者</span><strong>{{ audiobookStatusMetric('authors') }}</strong></div>
                    <div><span>系列</span><strong>{{ audiobookStatusMetric('series') }}</strong></div>
                    <div><span>章节</span><strong>{{ audiobookStatusMetric('chapters') }}</strong></div>
                  </div>
                  <div v-if="audiobookScanRunning()" class="audiobook-scan-progress">
                    <div><span>{{ audiobookScanPhase() }}</span><strong>{{ audiobookScanProcessed() }} / {{ audiobookScanTotal() }}</strong></div>
                    <span><i :style="{ width: audiobookScanProgress() + '%' }"></i></span>
                    <small :title="audiobookScanCurrent()">{{ audiobookScanCurrent() }}</small>
                  </div>
                  <div v-if="audiobookServiceConfig.cloud_enabled" class="audiobook-cloud-status">
                    <div><strong>网盘基线</strong><span class="status-pill" :class="{live: audiobookCloudState() && audiobookCloudState().baseline_ready}">{{ audiobookCloudState() && audiobookCloudState().running ? '同步中' : (audiobookCloudState() && audiobookCloudState().baseline_ready ? '已建立' : '未建立') }}</span></div>
                    <small v-if="audiobookCloudState()">{{ audiobookDateTime(audiobookCloudState().baseline_at, '尚未全量同步') }} · {{ audiobookCloudState().entries || 0 }} 项 · 待处理 {{ audiobookCloudState().pending || 0 }} 项</small>
                    <p v-if="audiobookCloudState() && audiobookCloudState().last_error" class="audiobook-cloud-error">{{ audiobookCloudState().last_error }}</p>
                    <div class="audiobook-scan-actions"><button class="button" type="button" :disabled="isAudiobookBusy('cloudSync') || !!(audiobookCloudState() && audiobookCloudState().running)" @click="syncAudiobookCloud(true)">全量同步</button><button class="button" type="button" :disabled="isAudiobookBusy('cloudSync') || !(audiobookCloudState() && audiobookCloudState().baseline_ready) || audiobookCloudState().running" @click="syncAudiobookCloud(false)">事件增量</button></div>
                  </div>
                  <div class="audiobook-scan-actions">
                    <button class="button success" type="button" :disabled="isAudiobookBusy('scan') || audiobookScanRunning()" @click="runAudiobookScan()">扫描本地书库</button>
                    <button class="button warning" type="button" :disabled="isAudiobookBusy('scanStop') || !audiobookScanRunning()" @click="stopAudiobookScan()">停止</button>
                    <button class="button transfer-secondary-button" type="button" :disabled="isAudiobookBusy('status')" @click="loadAudiobookStatus()">刷新状态</button>
                  </div>
                </article>

              </div>

              <article v-else-if="audiobookModule === 'logs'" class="audiobook-surface audiobook-log-surface">
                <div class="audiobook-surface-head">
                  <div><strong>扫描日志</strong><small>{{ audiobookLogsLoaded ? audiobookLogTotal + ' 条记录' : '等待读取' }}</small></div>
                  <div class="button-row tight"><button class="button danger" type="button" :disabled="isAudiobookBusy('logs') || isAudiobookBusy('logsClear')" @click="clearAudiobookLogs()">清理</button><button class="button primary" type="button" :disabled="isAudiobookBusy('logs') || isAudiobookBusy('logsClear')" @click="loadAudiobookLogs()">刷新</button></div>
                </div>
                <div class="audiobook-log-table-wrap">
                  <table class="audiobook-log-table">
                    <thead><tr><th>时间</th><th>状态</th><th>扫描范围</th><th>处理结果</th></tr></thead>
                    <tbody>
                      <tr v-if="!audiobookScanLogs.length"><td colspan="4" class="audiobook-log-empty">{{ isAudiobookBusy('logs') ? '读取中...' : (audiobookLogsLoaded ? '暂无扫描日志' : '尚未读取扫描日志') }}</td></tr>
                      <tr v-for="(item, index) in audiobookScanLogs" :key="item.id || item.created_at || item.started_at || item.path || index">
                        <td class="audiobook-log-time" data-label="时间">{{ audiobookDateTime(item.updated_at || item.finished_at || item.created_at || item.started_at) }}</td>
                        <td class="audiobook-log-state" data-label="状态"><span class="audiobook-log-status" :data-status="item.status">{{ audiobookLogStatusText(item.status) }}</span></td>
                        <td class="audiobook-log-target" data-label="扫描范围"><strong :title="item.path || item.root_path">{{ audiobookLogTitle(item) }}</strong><small v-if="!audiobookLogIsCloud(item) && (item.path || item.root_path) && (item.path || item.root_path) !== audiobookLogTitle(item)" :title="item.path || item.root_path">{{ item.path || item.root_path }}</small></td>
                        <td class="audiobook-log-result" data-label="处理结果"><span>{{ audiobookLogProcessed(item) }}</span><small v-if="audiobookLogChanges(item)">{{ audiobookLogChanges(item) }}</small><p v-if="item.error || item.message" class="audiobook-log-message" :class="{ 'is-error': item.error }">{{ item.error || item.message }}</p></td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <div v-if="audiobookLogTotalPages() > 1" class="transfer-pager audiobook-pager audiobook-log-pager"><span>{{ audiobookLogRangeText() }}</span><div><button class="button transfer-secondary-button" type="button" :disabled="audiobookLogPage <= 1" @click="setAudiobookLogPage(audiobookLogPage - 1)">上一页</button><strong>{{ audiobookLogPage }} / {{ audiobookLogTotalPages() }}</strong><button class="button transfer-secondary-button" type="button" :disabled="audiobookLogPage >= audiobookLogTotalPages()" @click="setAudiobookLogPage(audiobookLogPage + 1)">下一页</button></div></div>
              </article>
            </div>

            <div v-if="audiobookDetailDialogOpen && audiobookSelectedBook" class="modal-mask audiobook-detail-mask" @click.self="closeAudiobookDetails()">
              <section class="audiobook-detail-dialog" role="dialog" aria-modal="true" :aria-label="audiobookItemTitle(audiobookSelectedBook) + '详情'">
                <header class="audiobook-detail-head">
                  <div><strong>书籍详情</strong><small>{{ audiobookDetailLoading ? '读取中' : audiobookItemTitle(audiobookSelectedBook) }}</small></div>
                  <div class="button-row tight"><button class="button" type="button" :disabled="audiobookDetailLoading" @click="openAudiobookEditor(audiobookSelectedBook)">编辑</button><button class="modal-close" type="button" aria-label="关闭书籍详情" @click="closeAudiobookDetails()">&#215;</button></div>
                </header>
                <div class="audiobook-detail-body">
                  <article class="audiobook-detail-overview">
                    <span class="audiobook-detail-cover audiobook-cover"><img v-if="audiobookCoverURL(audiobookSelectedBook)" :src="audiobookCoverURL(audiobookSelectedBook)" :alt="audiobookItemTitle(audiobookSelectedBook) + '封面'"><span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookSelectedBook).slice(0, 1) }}</span></span></span>
                    <div class="audiobook-detail-copy">
                      <h2>{{ audiobookItemTitle(audiobookSelectedBook) }}</h2>
                      <div class="audiobook-detail-facts"><span v-for="fact in audiobookBookFacts(audiobookSelectedBook)" :key="fact.label"><small>{{ fact.label }}</small><strong>{{ fact.value }}</strong></span></div>
                      <p v-if="audiobookDescription(audiobookSelectedBook)">{{ audiobookDescription(audiobookSelectedBook) }}</p>
                      <div class="audiobook-detail-actions"><button class="button primary" type="button" :disabled="audiobookDetailLoading || !audiobookCanPlaySelectedBook()" @click="playSelectedAudiobook()"><span class="music-control-icon play" aria-hidden="true"></span> 播放</button></div>
                    </div>
                  </article>
                  <aside class="audiobook-chapter-panel">
                    <div class="audiobook-chapter-head">
                      <div><strong>章节</strong><small>{{ audiobookChapterRangeText(audiobookSelectedChapters, audiobookChapterPage, audiobookChapterTotal) }}</small></div>
                      <div class="audiobook-chapter-page-buttons"><button class="button" type="button" :disabled="audiobookDetailLoading || audiobookChapterPage <= 1" @click="setAudiobookChapterPage(audiobookChapterPage - 1)">上一页</button><button class="button" type="button" :disabled="audiobookDetailLoading || !audiobookChapterNextCursor" @click="setAudiobookChapterPage(audiobookChapterPage + 1)">下一页</button></div>
                    </div>
                    <div class="audiobook-chapter-list">
                      <div v-if="!audiobookSelectedChapters.length" class="audiobook-chapter-empty">{{ audiobookDetailLoading ? '读取中...' : '暂无章节数据' }}</div>
                      <button v-for="(chapter, index) in audiobookSelectedChapters" :key="audiobookChapterKey(chapter, audiobookChapterGlobalIndex(index, audiobookChapterPage))" type="button" @click="playAudiobookChapter(chapter, audiobookSelectedBook, audiobookSelectedChapters)"><span>{{ String(audiobookChapterGlobalIndex(index, audiobookChapterPage) + 1).padStart(2, '0') }}</span><strong>{{ audiobookChapterTitle(chapter, audiobookChapterGlobalIndex(index, audiobookChapterPage)) }}</strong><small>{{ audiobookClock(audiobookChapterDuration(chapter, audiobookSelectedBook)) }}</small></button>
                    </div>
                  </aside>
                </div>
              </section>
            </div>

            <div v-if="audiobookBookDialogOpen && audiobookSelectedBook" class="modal-mask audiobook-detail-mask" @click.self="closeAudiobookBook()">
              <section class="audiobook-detail-dialog audiobook-manager-dialog" role="dialog" aria-modal="true" :aria-label="'管理 ' + audiobookItemTitle(audiobookSelectedBook)">
                <header class="audiobook-detail-head">
                  <div><strong>书籍管理</strong><small>{{ audiobookDetailLoading ? '读取中' : audiobookItemTitle(audiobookSelectedBook) }}</small></div>
                  <button class="modal-close" type="button" aria-label="关闭书籍管理" :disabled="audiobookManagerBusy()" @click="closeAudiobookBook()">&#215;</button>
                </header>

                <nav class="audiobook-manager-tabs" role="tablist" aria-label="书籍管理功能">
                  <button
                    v-for="tab in audiobookManagerTabs()"
                    :key="tab.key"
                    class="button"
                    :class="{ active: audiobookManagerTab === tab.key }"
                    type="button"
                    role="tab"
                    :aria-selected="audiobookManagerTab === tab.key"
                    :disabled="audiobookManagerSaving()"
                    @click="setAudiobookManagerTab(tab.key)"
                  >{{ tab.label }}</button>
                </nav>

                <fieldset class="audiobook-manager-stage" :disabled="audiobookManagerSaving()" :aria-busy="audiobookManagerSaving()">
                  <div v-if="audiobookManagerError" class="audiobook-manager-error" role="status">{{ audiobookManagerError }}</div>
                  <div class="audiobook-manager-content">
                    <section v-if="audiobookManagerTab === 'details'" class="audiobook-manager-pane audiobook-manager-detail-pane" role="tabpanel">
                      <aside class="audiobook-manager-summary">
                        <span class="audiobook-manager-summary-cover audiobook-cover">
                          <img v-if="audiobookManagerCurrentCover()" :src="audiobookManagerCurrentCover()" :alt="audiobookItemTitle(audiobookSelectedBook) + '封面'">
                          <span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookSelectedBook).slice(0, 1) }}</span></span>
                        </span>
                        <div><h2>{{ audiobookItemTitle(audiobookSelectedBook) }}</h2><p>{{ audiobookAuthors(audiobookSelectedBook) }}</p></div>
                        <button class="button primary" type="button" :disabled="audiobookDetailLoading || !audiobookCanPlaySelectedBook()" @click="playSelectedAudiobook()"><span class="music-control-icon play" aria-hidden="true"></span> 播放</button>
                      </aside>
                      <div class="audiobook-manager-form">
                        <label class="audiobook-manager-field"><span>标题</span><input v-model="audiobookManagerForm.title" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>副标题</span><input v-model="audiobookManagerForm.subtitle" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>作者</span><input v-model="audiobookManagerForm.author" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>年份</span><input v-model="audiobookManagerForm.year" class="input" type="number" min="0" max="9999" inputmode="numeric" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>系列</span><input v-model="audiobookManagerForm.series" class="input" type="text" :disabled="audiobookDetailLoading" @input="handleAudiobookManagerSeriesChange($event.target.value)"></label>
                        <label class="audiobook-manager-field"><span>系列序号</span><input v-model="audiobookManagerForm.series_index" class="input" type="number" min="0" step="any" inputmode="decimal" placeholder="未知可填 0" :disabled="audiobookDetailLoading || !audiobookManagerForm.series.trim()"></label>
                        <label class="audiobook-manager-field audiobook-manager-field-wide"><span>简介</span><textarea v-model="audiobookManagerForm.description" class="input" rows="5" :disabled="audiobookDetailLoading"></textarea></label>
                        <label class="audiobook-manager-field"><span>流派</span><input v-model="audiobookManagerForm.genres" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>标签</span><input v-model="audiobookManagerForm.tags" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>演播者</span><input v-model="audiobookManagerForm.narrator" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>ISBN</span><input v-model="audiobookManagerForm.isbn" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>ASIN</span><input v-model="audiobookManagerForm.asin" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>出版社</span><input v-model="audiobookManagerForm.publisher" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <label class="audiobook-manager-field"><span>语言</span><input v-model="audiobookManagerForm.language" class="input" type="text" :disabled="audiobookDetailLoading"></label>
                        <div class="audiobook-manager-checks">
                          <label><input v-model="audiobookManagerForm.adult" type="checkbox" :disabled="audiobookDetailLoading"><span>成人内容</span></label>
                          <label><input v-model="audiobookManagerForm.abridged" type="checkbox" :disabled="audiobookDetailLoading"><span>删节版</span></label>
                        </div>
                      </div>
                    </section>

                    <section v-else-if="audiobookManagerTab === 'cover'" class="audiobook-manager-pane audiobook-manager-cover-pane" role="tabpanel">
                      <div class="audiobook-manager-current-cover">
                        <strong>当前封面</strong>
                        <span class="audiobook-cover">
                          <img v-if="audiobookManagerCurrentCover()" :src="audiobookManagerCurrentCover()" :alt="audiobookItemTitle(audiobookSelectedBook) + '封面'">
                          <span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookSelectedBook).slice(0, 1) }}</span></span>
                        </span>
                      </div>
                      <div class="audiobook-manager-cover-actions">
                        <div class="audiobook-manager-action-group">
                          <strong>上传</strong>
                          <input ref="audiobookCoverFile" class="input" type="file" accept="image/*" @change="handleAudiobookCoverFile($event)">
                          <small v-if="audiobookManagerCoverFile">{{ audiobookManagerCoverFile.name }}</small>
                          <button class="button primary" type="button" :disabled="isAudiobookBusy('managerCover') || !audiobookManagerCoverFile" @click="uploadAudiobookManagerCover()">上传封面</button>
                        </div>
                        <div class="audiobook-manager-action-group">
                          <strong>URL 导入</strong>
                          <div class="audiobook-manager-inline-action"><input v-model.trim="audiobookManagerCoverURL" class="input" type="url" placeholder="https://"><button class="button primary" type="button" :disabled="isAudiobookBusy('managerCover') || !audiobookManagerCoverURL" @click="importAudiobookManagerCover()">导入</button></div>
                        </div>
                      </div>
                    </section>

                    <section v-else-if="audiobookManagerTab === 'chapters'" class="audiobook-manager-pane audiobook-manager-data-pane" role="tabpanel">
                      <header class="audiobook-manager-data-head">
                        <div><strong>章节</strong><small>{{ audiobookManagerChapterRange() }}</small></div>
                        <button class="button primary" type="button" :disabled="isAudiobookBusy('managerChapterSave') || !audiobookManagerChapterChanges().length" @click="saveAudiobookManagerChapters()">保存本页</button>
                      </header>
                      <div class="audiobook-manager-chapter-rows">
                        <div v-if="isAudiobookBusy('managerChapters')" class="audiobook-manager-empty">读取中...</div>
                        <div v-else-if="!audiobookManagerChapters.length" class="audiobook-manager-empty">{{ audiobookManagerChaptersLoaded ? '暂无章节数据' : '尚未读取章节' }}</div>
                        <div v-for="(chapter, index) in audiobookManagerChapters" :key="audiobookManagerChapterDraftKey(chapter, index)" class="audiobook-manager-chapter-row">
                          <span>{{ audiobookManagerChapterGlobalIndex(index) + 1 }}</span>
                          <button type="button" title="播放章节" aria-label="播放章节" :disabled="isAudiobookBusy('managerPlay')" @click="playAudiobookManagerChapter(chapter)"><span class="music-control-icon play" aria-hidden="true"></span></button>
                          <input class="input" type="text" :aria-label="'第 ' + (audiobookManagerChapterGlobalIndex(index) + 1) + ' 章标题'" :value="audiobookManagerChapterDraft(chapter, index)" @input="setAudiobookManagerChapterDraft(chapter, index, $event.target.value)">
                          <small>{{ audiobookClock(audiobookChapterDuration(chapter, audiobookSelectedBook)) }}</small>
                        </div>
                      </div>
                      <div class="audiobook-manager-pager"><span>{{ audiobookManagerChapterRange() }}</span><div><button class="button transfer-secondary-button" type="button" :disabled="isAudiobookBusy('managerChapters') || audiobookManagerChapterPage <= 1" @click="setAudiobookManagerChapterPage(audiobookManagerChapterPage - 1)">上一页</button><strong>{{ audiobookManagerChapterPage }} / {{ audiobookManagerChapterTotalPages() }}</strong><button class="button transfer-secondary-button" type="button" :disabled="isAudiobookBusy('managerChapters') || audiobookManagerChapterPage >= audiobookManagerChapterTotalPages()" @click="setAudiobookManagerChapterPage(audiobookManagerChapterPage + 1)">下一页</button></div></div>
                    </section>

                    <section v-else-if="audiobookManagerTab === 'files'" class="audiobook-manager-pane audiobook-manager-data-pane" role="tabpanel">
                      <header class="audiobook-manager-data-head">
                        <div><strong>文件</strong><small>{{ audiobookManagerFileRange() }}</small></div>
                        <button class="button" :class="{ active: audiobookManagerShowFullPaths }" type="button" :aria-pressed="audiobookManagerShowFullPaths" @click="audiobookManagerShowFullPaths = !audiobookManagerShowFullPaths">完整路径</button>
                      </header>
                      <div class="audiobook-manager-file-table">
                        <div class="audiobook-manager-file-head"><span>名称</span><span>{{ audiobookManagerShowFullPaths ? '完整路径' : '相对路径' }}</span><span>大小</span><span>格式</span><span>时长</span></div>
                        <div v-if="isAudiobookBusy('managerFiles')" class="audiobook-manager-empty">读取中...</div>
                        <div v-else-if="!audiobookManagerFiles.length" class="audiobook-manager-empty">{{ audiobookManagerFilesLoaded ? '暂无文件数据' : '尚未读取文件' }}</div>
                        <div v-for="(file, index) in audiobookManagerFiles" :key="file.id || file.file_id || file.path || file.rel_path || index" class="audiobook-manager-file-row">
                          <strong data-label="名称" :title="audiobookFileName(file)">{{ audiobookFileName(file) }}</strong>
                          <span :data-label="audiobookManagerShowFullPaths ? '完整路径' : '相对路径'" :title="audiobookFilePath(file)">{{ audiobookFilePath(file) }}</span>
                          <span data-label="大小">{{ audiobookFileSize(file) }}</span>
                          <span data-label="格式">{{ audiobookFileFormat(file) }}</span>
                          <span data-label="时长">{{ audiobookFileDuration(file) }}</span>
                        </div>
                      </div>
                      <div class="audiobook-manager-pager"><span>{{ audiobookManagerFileRange() }}</span><div><button class="button transfer-secondary-button" type="button" :disabled="isAudiobookBusy('managerFiles') || audiobookManagerFilePage <= 1" @click="setAudiobookManagerFilePage(audiobookManagerFilePage - 1)">上一页</button><strong>{{ audiobookManagerFilePage }} / {{ audiobookManagerFileTotalPages() }}</strong><button class="button transfer-secondary-button" type="button" :disabled="isAudiobookBusy('managerFiles') || audiobookManagerFilePage >= audiobookManagerFileTotalPages()" @click="setAudiobookManagerFilePage(audiobookManagerFilePage + 1)">下一页</button></div></div>
                    </section>


                    <section v-else class="audiobook-manager-pane audiobook-manager-tools-pane" role="tabpanel">
                      <div><strong>重新扫描书库根目录</strong><small>会扫描《{{ audiobookItemTitle(audiobookSelectedBook) }}》所属的整个根目录，不只扫描当前书籍</small></div>
                      <button class="button primary" type="button" :disabled="isAudiobookBusy('managerRescan')" @click="rescanAudiobookManagerBook()">扫描根目录</button>
                    </section>
                  </div>
                </fieldset>

                <footer class="audiobook-manager-footer">
                  <small v-if="audiobookManagerHasChanges()">有未保存更改</small><span v-else></span>
                  <div><button class="button transfer-secondary-button" type="button" :disabled="audiobookManagerBusy()" @click="saveAudiobookManager(false)">保存</button><button class="button primary" type="button" :disabled="audiobookManagerBusy()" @click="saveAudiobookManager(true)">保存并关闭</button></div>
                </footer>
              </section>
            </div>
          </section>`,
    playerTemplate: `
          <div v-if="audiobookCurrentBook" class="audiobook-mini-player" :class="{ collapsed: audiobookPlayerCollapsed }">
            <audio
              ref="audiobookAudio"
              class="audiobook-audio"
              preload="metadata"
              :src="audiobookPlayerSource"
              @loadedmetadata="handleAudiobookMetadata"
              @timeupdate="syncAudiobookPlayerState"
              @play="handleAudiobookPlay"
              @pause="handleAudiobookPause"
              @ended="handleAudiobookEnded"
              @error="handleAudiobookError"
            ></audio>
            <button v-if="audiobookPlayerCollapsed" class="audiobook-player-fab" type="button" title="展开有声书播放器" aria-label="展开有声书播放器" :aria-expanded="!audiobookPlayerCollapsed" @click="toggleAudiobookPlayerCollapsed()">
              <span class="audiobook-player-fab-cover audiobook-cover"><img v-if="audiobookCoverURL(audiobookCurrentBook)" :src="audiobookCoverURL(audiobookCurrentBook)" :alt="audiobookItemTitle(audiobookCurrentBook) + '封面'"><span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookCurrentBook).slice(0, 1) }}</span></span></span>
              <span class="audiobook-player-fab-icon music-control-icon" :class="audiobookPlayerPlaying ? 'pause' : 'play'" aria-hidden="true"></span>
            </button>
            <template v-else>
              <button class="audiobook-mini-track" type="button" title="展开播放器" @click="openAudiobookPlayer()">
                <span class="audiobook-mini-cover audiobook-cover"><img v-if="audiobookCoverURL(audiobookCurrentBook)" :src="audiobookCoverURL(audiobookCurrentBook)" :alt="audiobookItemTitle(audiobookCurrentBook) + '封面'"><span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookCurrentBook).slice(0, 1) }}</span></span></span>
                <span><strong>{{ audiobookItemTitle(audiobookCurrentBook) }}</strong><small>{{ audiobookCurrentChapter ? audiobookChapterTitle(audiobookCurrentChapter, Math.max(0, audiobookCurrentChapterIndex())) : audiobookAuthors(audiobookCurrentBook) }}</small></span>
              </button>
              <div class="audiobook-mini-controls">
                <button class="audiobook-control-button chapter" type="button" title="上一章" aria-label="上一章" :disabled="!audiobookHasAdjacentChapter(-1)" @click="playAdjacentAudiobookChapter(-1)"><span class="music-control-icon skip-back" aria-hidden="true"></span></button>
                <button class="audiobook-control-button jump" type="button" title="后退 15 秒" aria-label="后退 15 秒" @click="seekAudiobookBy(-15)"><span class="audiobook-control-icon jump-back" aria-hidden="true"></span><small>15</small></button>
                <button v-if="audiobookPlayerNeedsManualPlay" class="button primary audiobook-manual-play" type="button" title="点击播放" aria-label="点击播放当前章节" @click="toggleAudiobookPlayback()"><span class="music-control-icon play" aria-hidden="true"></span> 点击播放</button>
                <button v-else class="audiobook-control-button primary" type="button" :title="audiobookPlayerPlaying ? '暂停' : '播放'" :aria-label="audiobookPlayerPlaying ? '暂停' : '播放'" @click="toggleAudiobookPlayback()"><span class="music-control-icon" :class="audiobookPlayerPlaying ? 'pause' : 'play'" aria-hidden="true"></span></button>
                <button class="audiobook-control-button jump" type="button" title="前进 30 秒" aria-label="前进 30 秒" @click="seekAudiobookBy(30)"><span class="audiobook-control-icon jump-forward" aria-hidden="true"></span><small>30</small></button>
                <button class="audiobook-control-button chapter" type="button" title="下一章" aria-label="下一章" :disabled="!audiobookHasAdjacentChapter(1)" @click="playAdjacentAudiobookChapter(1)"><span class="music-control-icon skip-forward" aria-hidden="true"></span></button>
              </div>
              <div class="audiobook-mini-timeline">
                <input type="range" min="0" :max="audiobookPlayerSeekMax()" step="0.1" :value="audiobookPlayerCurrentTime" :style="{ '--audiobook-progress': Math.min(100, Math.max(0, audiobookPlayerCurrentTime / audiobookPlayerSeekMax() * 100)) + '%' }" aria-label="播放进度" @input="seekAudiobookPlayer($event)">
                <span><small>{{ audiobookClock(audiobookPlayerCurrentTime) }}</small><small>{{ audiobookClock(audiobookPlayerDuration) }}</small></span>
              </div>
              <label class="audiobook-speed-select" title="播放速度"><select :value="audiobookPlaybackRate" aria-label="播放速度" @change="setAudiobookPlaybackRate($event.target.value)"><option :value="0.75">0.75x</option><option :value="1">1x</option><option :value="1.25">1.25x</option><option :value="1.5">1.5x</option><option :value="1.75">1.75x</option><option :value="2">2x</option></select></label>
              <button class="audiobook-player-collapse-button" type="button" title="收起有声书播放器" aria-label="收起有声书播放器" @click="toggleAudiobookPlayerCollapsed()"><span class="music-control-icon collapse" aria-hidden="true"></span></button>
            </template>
          </div>

          <div v-if="audiobookPlayerOpen && audiobookCurrentBook" class="modal-mask audiobook-player-mask" @click.self="closeAudiobookPlayer()">
            <section class="audiobook-expanded-player" role="dialog" aria-modal="true" aria-label="有声书播放器">
              <header class="audiobook-player-head">
                <div><strong>正在收听</strong><small>{{ audiobookCurrentChapter ? audiobookChapterTitle(audiobookCurrentChapter, Math.max(0, audiobookCurrentChapterIndex())) : audiobookItemTitle(audiobookCurrentBook) }}</small></div>
                <button class="modal-close" type="button" aria-label="收起播放器" @click="closeAudiobookPlayer()">&#215;</button>
              </header>
              <div class="audiobook-player-body">
                <div class="audiobook-player-primary">
                  <span class="audiobook-player-cover audiobook-cover"><img v-if="audiobookCoverURL(audiobookCurrentBook)" :src="audiobookCoverURL(audiobookCurrentBook)" :alt="audiobookItemTitle(audiobookCurrentBook) + '封面'"><span v-else class="audiobook-cover-placeholder" aria-hidden="true"><span>{{ audiobookItemTitle(audiobookCurrentBook).slice(0, 1) }}</span></span></span>
                  <div class="audiobook-player-copy"><h2>{{ audiobookItemTitle(audiobookCurrentBook) }}</h2><p>{{ audiobookAuthors(audiobookCurrentBook) }}</p><small v-if="audiobookSeriesName(audiobookCurrentBook)">{{ audiobookSeriesName(audiobookCurrentBook) }}</small></div>
                  <div class="audiobook-player-controls">
                    <button class="audiobook-control-button chapter" type="button" title="上一章" aria-label="上一章" :disabled="!audiobookHasAdjacentChapter(-1)" @click="playAdjacentAudiobookChapter(-1)"><span class="music-control-icon skip-back" aria-hidden="true"></span></button>
                    <button class="audiobook-control-button jump" type="button" title="后退 15 秒" aria-label="后退 15 秒" @click="seekAudiobookBy(-15)"><span class="audiobook-control-icon jump-back" aria-hidden="true"></span><small>15</small></button>
                    <button v-if="audiobookPlayerNeedsManualPlay" class="button primary audiobook-manual-play" type="button" title="点击播放" aria-label="点击播放当前章节" @click="toggleAudiobookPlayback()"><span class="music-control-icon play" aria-hidden="true"></span> 点击播放</button>
                    <button v-else class="audiobook-control-button primary large" type="button" :title="audiobookPlayerPlaying ? '暂停' : '播放'" :aria-label="audiobookPlayerPlaying ? '暂停' : '播放'" @click="toggleAudiobookPlayback()"><span class="music-control-icon" :class="audiobookPlayerPlaying ? 'pause' : 'play'" aria-hidden="true"></span></button>
                    <button class="audiobook-control-button jump" type="button" title="前进 30 秒" aria-label="前进 30 秒" @click="seekAudiobookBy(30)"><span class="audiobook-control-icon jump-forward" aria-hidden="true"></span><small>30</small></button>
                    <button class="audiobook-control-button chapter" type="button" title="下一章" aria-label="下一章" :disabled="!audiobookHasAdjacentChapter(1)" @click="playAdjacentAudiobookChapter(1)"><span class="music-control-icon skip-forward" aria-hidden="true"></span></button>
                  </div>
                  <div class="audiobook-player-timeline"><input type="range" min="0" :max="audiobookPlayerSeekMax()" step="0.1" :value="audiobookPlayerCurrentTime" :style="{ '--audiobook-progress': Math.min(100, Math.max(0, audiobookPlayerCurrentTime / audiobookPlayerSeekMax() * 100)) + '%' }" aria-label="播放进度" @input="seekAudiobookPlayer($event)"><span><small>{{ audiobookClock(audiobookPlayerCurrentTime) }}</small><small>{{ audiobookClock(audiobookPlayerDuration) }}</small></span></div>
                  <div class="audiobook-player-selects">
                    <label><span>章节</span><select :value="audiobookCurrentChapterKey()" :disabled="audiobookPlayerChapterLoading || !audiobookPlayerChapters.length" @change="selectAudiobookChapter($event)"><option v-for="(chapter, index) in audiobookPlayerChapters" :key="audiobookChapterKey(chapter, audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage))" :value="audiobookChapterKey(chapter, audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage))">{{ audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage) + 1 }}. {{ audiobookChapterTitle(chapter, audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage)) }}</option></select></label>
                    <label><span>倍速</span><select :value="audiobookPlaybackRate" @change="setAudiobookPlaybackRate($event.target.value)"><option :value="0.75">0.75x</option><option :value="1">1x</option><option :value="1.25">1.25x</option><option :value="1.5">1.5x</option><option :value="1.75">1.75x</option><option :value="2">2x</option></select></label>
                  </div>
                </div>
                <aside class="audiobook-player-chapters">
                  <div class="audiobook-chapter-head"><strong>章节列表</strong><small>{{ audiobookChapterRangeText(audiobookPlayerChapters, audiobookPlayerChapterPage, audiobookPlayerChapterTotal) }}</small></div>
                  <div class="audiobook-player-chapter-list">
                    <div v-if="!audiobookPlayerChapters.length" class="audiobook-chapter-empty">暂无章节数据</div>
                    <button v-for="(chapter, index) in audiobookPlayerChapters" :key="audiobookChapterKey(chapter, audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage))" type="button" :class="{ active: audiobookIsCurrentChapter(chapter, audiobookCurrentBook) }" @click="playAudiobookChapter(chapter, audiobookCurrentBook, audiobookPlayerChapters)"><span>{{ String(audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage) + 1).padStart(2, '0') }}</span><strong>{{ audiobookChapterTitle(chapter, audiobookChapterGlobalIndex(index, audiobookPlayerChapterPage)) }}</strong><small>{{ audiobookClock(audiobookChapterDuration(chapter, audiobookCurrentBook)) }}</small></button>
                  </div>
                </aside>
              </div>
            </section>
          </div>`,
  };
})();
