(function () {
  function responseOK(payload, fallback) {
    if (!payload || payload.code !== 200) {
      throw new Error((payload && payload.msg) || fallback || "\u8bf7\u6c42\u5931\u8d25");
    }
    return payload.data || {};
  }

  function clonePlain(value) {
    if (value == null) {
      return {};
    }
    if (typeof window.structuredClone === "function") {
      try {
        return window.structuredClone(value);
      } catch (error) {
        // JSON fallback covers the plain config objects used by panels.
      }
    }
    return JSON.parse(JSON.stringify(value));
  }

  function normalizeAIStatus(value, options = {}) {
    const allowed = new Set(options.allowed || ["disabled", "assist_use"]);
    let normalized = String(value || "").trim();
    if (normalized === "force") {
      normalized = "force_use";
    }
    if (normalized === "force_use" && options.forceAsAssist) {
      normalized = "assist_use";
    }
    const fallback = allowed.has(options.fallback) ? options.fallback : "disabled";
    return allowed.has(normalized) ? normalized : fallback;
  }

  function readCachedAIStatus(key, options = {}) {
    try {
      return normalizeAIStatus(window.localStorage.getItem(key), options);
    } catch (_) {
      return normalizeAIStatus("", options);
    }
  }

  function cacheAIStatus(key, value, options = {}) {
    try {
      window.localStorage.setItem(key, normalizeAIStatus(value, options));
    } catch (_) {
      // Local storage may be unavailable; the server config still wins after load.
    }
  }

  function readLocalState(key, fallback = "") {
    try {
      const value = window.localStorage.getItem(key);
      return value == null ? fallback : value;
    } catch (_) {
      return fallback;
    }
  }

  function writeLocalState(key, value) {
    try {
      window.localStorage.setItem(key, value);
    } catch (_) {
      // Local storage may be unavailable; server state and current UI still work.
    }
  }

  function readLocalJSON(key, fallback = {}) {
    try {
      const raw = window.localStorage.getItem(key);
      return raw ? JSON.parse(raw) : fallback;
    } catch (_) {
      return fallback;
    }
  }

  function writeLocalJSON(key, value) {
    writeLocalState(key, JSON.stringify(value));
  }

  function paginationCount(total) {
    const count = Number(total);
    return Number.isFinite(count) && count > 0 ? count : 0;
  }

  function paginationPageSize(pageSize) {
    const size = Math.floor(Number(pageSize));
    return Number.isFinite(size) && size > 0 ? size : 1;
  }

  function paginationTotalPages(total, pageSize) {
    return Math.max(1, Math.ceil(paginationCount(total) / paginationPageSize(pageSize)));
  }

  function paginationClampPage(page, total, pageSize) {
    const value = Math.floor(Number(page));
    const current = Number.isFinite(value) && value > 0 ? value : 1;
    return Math.min(Math.max(current, 1), paginationTotalPages(total, pageSize));
  }

  function paginationRangeText(total, page, pageSize) {
    const count = paginationCount(total);
    if (!count) {
      return "0 / 0";
    }
    const size = paginationPageSize(pageSize);
    const current = paginationClampPage(page, count, size);
    const start = (current - 1) * size + 1;
    const end = Math.min(count, current * size);
    return `${start}-${end} / ${count}`;
  }

  function paginationSlice(items, page, pageSize) {
    const list = Array.isArray(items) ? items : [];
    const size = paginationPageSize(pageSize);
    const current = paginationClampPage(page, list.length, size);
    const start = (current - 1) * size;
    return list.slice(start, start + size);
  }

  function paginationSetPage(context, pageKey, page, total, pageSize, options = {}) {
    const next = paginationClampPage(page, total, pageSize);
    if (context && next === context[pageKey] && options.hasData) {
      return undefined;
    }
    if (context) {
      context[pageKey] = next;
    }
    if (typeof options.load === "function") {
      return options.load.call(context);
    }
    return undefined;
  }

  const pagination = {
    totalPages: paginationTotalPages,
    clampPage: paginationClampPage,
    rangeText: paginationRangeText,
    slice: paginationSlice,
    setPage: paginationSetPage,
  };

  const deviceOptions = [
    { value: "alipaymini", label: "小程序" },
    { value: "android", label: "安卓" },
    { value: "harmony", label: "鸿蒙" },
    { value: "ios", label: "iOS" },
    { value: "ipad", label: "iPad" },
  ];
  const deviceValueSet = new Set(deviceOptions.map((item) => item.value));

  function normalizeLoginDevice(value) {
    return deviceValueSet.has(value) ? value : "alipaymini";
  }

  function optionValue(value, context) {
    return typeof value === "function" ? value.call(context) : value;
  }

  function assignValues(context, values) {
    if (!values) {
      return;
    }
    if (typeof values === "function") {
      values.call(context);
      return;
    }
    Object.keys(values).forEach((key) => {
      context[key] = optionValue(values[key], context);
    });
  }

  function showFlowNotice(context, message, type) {
    if (message && context && typeof context.showNotice === "function") {
      context.showNotice(message, type);
    }
  }

  function createQRCodeLoginFlow(options = {}) {
    const start = options.start || {};
    const poll = options.poll || {};
    const rawInterval = Number(options.intervalMs || 2000);
    const intervalMs = Number.isFinite(rawInterval) && rawInterval > 0 ? rawInterval : 2000;

    const flow = {
      async start(context) {
        flow.stopPolling(context);
        if (typeof start.prepare === "function") {
          await start.prepare.call(context);
        }
        assignValues(context, start.reset);
        if (start.statusKey) {
          context[start.statusKey] = optionValue(start.loadingStatus || "正在生成二维码", context);
        }
        if (start.loadingKey) {
          context[start.loadingKey] = true;
        }
        try {
          if (typeof start.beforeRequest === "function") {
            await start.beforeRequest.call(context);
          }
          const payload = await start.request.call(context);
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || start.errorStatus || "获取二维码失败");
          }
          if (start.tokenKey) {
            context[start.tokenKey] = payload.data;
          }
          if (start.statusKey && start.readyStatus != null) {
            context[start.statusKey] = optionValue(start.readyStatus, context);
          }
          if (typeof start.render === "function") {
            await start.render.call(context, payload.data, payload);
          }
          showFlowNotice(context, optionValue(start.successNotice, context), "success");
          flow.startPolling(context);
        } catch (error) {
          if (start.statusKey) {
            context[start.statusKey] = error.message || start.errorStatus || "获取二维码失败";
            showFlowNotice(context, context[start.statusKey], "warning");
          }
        } finally {
          if (start.loadingKey) {
            context[start.loadingKey] = false;
          }
        }
      },
      startPolling(context) {
        flow.stopPolling(context);
        if (!options.timerKey) {
          return;
        }
        context[options.timerKey] = window.setInterval(() => {
          if (document.hidden || (typeof options.intervalGuard === "function" && !options.intervalGuard.call(context))) {
            return;
          }
          if (options.pollMethod && typeof context[options.pollMethod] === "function") {
            context[options.pollMethod]();
          }
        }, intervalMs);
      },
      stopPolling(context) {
        if (options.timerKey && context[options.timerKey]) {
          window.clearInterval(context[options.timerKey]);
          context[options.timerKey] = null;
        }
      },
      async poll(context) {
        if (typeof poll.canRun === "function" && !poll.canRun.call(context)) {
          return;
        }
        if (poll.pollingKey) {
          context[poll.pollingKey] = true;
        }
        try {
          const payload = await poll.request.call(context);
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || poll.errorStatus || "二维码状态检查失败");
          }
          if (typeof poll.handle === "function") {
            await poll.handle.call(context, payload.data, payload);
          }
        } catch (error) {
          flow.stopPolling(context);
          if (poll.statusKey) {
            context[poll.statusKey] = error.message || poll.errorStatus || "获取二维码失败";
            showFlowNotice(context, context[poll.statusKey], "warning");
          }
        } finally {
          if (poll.pollingKey) {
            context[poll.pollingKey] = false;
          }
        }
      },
    };

    return flow;
  }

  const videoMediaExtOptions = [
    "mp4", "mkv", "avi", "mov", "wmv", "flv", "ts", "iso", "m2ts", "rmvb", "m4v",
  ];
  const audioMediaExtOptions = [
    "mp3", "flac", "m4a", "m4b", "aac",
  ];
  const mediaExtOptions = videoMediaExtOptions.concat(audioMediaExtOptions);
  const defaultMediaExts = videoMediaExtOptions.join(",");

  function normalizeMediaExtToken(value) {
    const text = String(value || "")
      .trim()
      .toLowerCase()
      .replace(/^\.+/, "");
    if (!text || /[\s,]/.test(text)) {
      return "";
    }
    return text;
  }

  function normalizeMediaExts(value) {
    const selected = String(value || "")
      .split(",")
      .map(normalizeMediaExtToken)
      .filter(Boolean);
    return selected.length ? Array.from(new Set(selected)).join(",") : defaultMediaExts;
  }

  function mediaExtsToArray(value) {
    return normalizeMediaExts(value).split(",");
  }

  function pluginCardStorageKey(key) {
    return "flowpan.plugin." + key + ".card.enabled";
  }

  function readPluginCardEnabled(key, fallback = false) {
    try {
      const value = window.localStorage.getItem(pluginCardStorageKey(key));
      if (value == null) {
        return !!fallback;
      }
      return value === "1" || value === "true";
    } catch (_) {
      return !!fallback;
    }
  }

  function writePluginCardEnabled(key, enabled) {
    try {
      window.localStorage.setItem(pluginCardStorageKey(key), enabled ? "1" : "0");
    } catch (_) {
      // localStorage may be unavailable; the server config still wins after load.
    }
  }

  window.FlowpanPanelUtils = {
    responseOK,
    clonePlain,
    normalizeAIStatus,
    readCachedAIStatus,
    cacheAIStatus,
    readLocalState,
    writeLocalState,
    readLocalJSON,
    writeLocalJSON,
    pagination,
    deviceOptions,
    normalizeLoginDevice,
    createQRCodeLoginFlow,
    mediaExtOptions,
    defaultMediaExts,
    normalizeMediaExtToken,
    normalizeMediaExts,
    mediaExtsToArray,
    readPluginCardEnabled,
    writePluginCardEnabled,
  };
})();
