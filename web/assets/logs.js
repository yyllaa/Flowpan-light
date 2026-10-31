(function () {
  const view = document.getElementById("logs-view");
  const statusDot = document.getElementById("logs-status-dot");
  const statusText = document.getElementById("logs-status-text");
  const pinBtn = document.getElementById("logs-pin");
  const reconnectBtn = document.getElementById("logs-reconnect");
  const clearBtn = document.getElementById("logs-clear");
  const backBtn = document.getElementById("logs-back");

  let eventSource = null;
  let rawText = "";
  let pinned = false;
  let pinnedText = "";
  let renderQueued = false;
  let manualClose = false;
  let authBlocked = false;
  const maxClientLogChars = 800000;

  function csrfHeaders(method) {
    if (["GET", "HEAD", "OPTIONS"].includes(String(method || "GET").toUpperCase())) {
      return {};
    }
    const prefix = "flowpan_csrf=";
    const entry = document.cookie.split(";").map((value) => value.trim()).find((value) => value.startsWith(prefix));
    if (!entry) {
      return {};
    }
    return { "X-Flowpan-CSRF": decodeURIComponent(entry.slice(prefix.length)) };
  }

  function setStatus(ok, text) {
    statusDot.classList.toggle("ok", !!ok);
    statusText.textContent = text;
  }

  function notifyAuthRequired() {
    authBlocked = true;
    if (eventSource) {
      eventSource.close();
      eventSource = null;
    }
    if (window.parent && window.parent !== window) {
      window.parent.postMessage({ type: "flowpan:auth-required" }, window.location.origin);
    }
  }

  function renderText() {
    renderQueued = false;
    view.value = (pinned ? pinnedText : rawText) || "\u6682\u65e0\u65e5\u5fd7\u3002";
    if (!pinned) {
      view.scrollTop = view.scrollHeight;
    }
  }

  function scheduleRender() {
    if (document.hidden || pinned || renderQueued) {
      return;
    }
    renderQueued = true;
    window.requestAnimationFrame(renderText);
  }

  function setPinned(nextPinned) {
    pinned = nextPinned;
    if (pinned) {
      pinnedText = rawText || view.value || "";
      pinBtn.textContent = "\u89e3\u9664\u56fa\u5b9a";
      pinBtn.classList.add("active");
      setStatus(true, "\u65e5\u5fd7\u5df2\u56fa\u5b9a");
    } else {
      pinnedText = "";
      pinBtn.textContent = "\u56fa\u5b9a\u65e5\u5fd7";
      pinBtn.classList.remove("active");
      setStatus(!!eventSource && eventSource.readyState === EventSource.OPEN, "\u5df2\u89e3\u9664\u56fa\u5b9a");
    }
    renderText();
  }

  function trimClientLogText(text) {
    if (!text || text.length <= maxClientLogChars) {
      return text || "";
    }
    let start = text.length - maxClientLogChars;
    const newline = text.indexOf("\n", start);
    if (newline >= 0 && newline + 1 < text.length) {
      start = newline + 1;
    }
    return "...\n" + text.slice(start);
  }

  function appendLogText(delta) {
    if (!delta) {
      return;
    }
    if (rawText && !rawText.endsWith("\n") && !delta.startsWith("\n")) {
      rawText += "\n";
    }
    rawText = trimClientLogText(rawText + delta);
  }

  function applyLogEventData(data) {
    if (typeof data !== "string") {
      return;
    }
    try {
      const payload = JSON.parse(data);
      if (!payload || typeof payload !== "object" || !payload.type) {
        rawText = data;
        scheduleRender();
        return;
      }
      if (payload.type === "init") {
        rawText = trimClientLogText(payload.text || "");
        scheduleRender();
        return;
      }
      if (payload.type === "append") {
        appendLogText(payload.text || "");
        scheduleRender();
        return;
      }
      if (payload.type === "heartbeat") {
        setStatus(true, "已连接");
        return;
      }
    } catch (error) {
      rawText = data || "";
      scheduleRender();
    }
  }

  async function loadInitialLogs() {
    try {
      const response = await fetch("/api/logs");
      const payload = await response.json();
      if (response.status === 401 || payload.code === 401) {
        notifyAuthRequired();
        rawText = payload.msg || "请先登录";
        renderText();
        setStatus(false, "登录已失效，请重新登录");
        return false;
      }
      if (payload.code === 200 && payload.data) {
        authBlocked = false;
        rawText = payload.data.text || "";
      } else {
        rawText = payload.msg || "\u8bfb\u53d6\u65e5\u5fd7\u5931\u8d25";
        renderText();
        return false;
      }
    } catch (error) {
      rawText = error.message || "\u8bfb\u53d6\u65e5\u5fd7\u5931\u8d25";
      renderText();
      return false;
    }
    renderText();
    return true;
  }

  async function startLiveLogs() {
    if (document.hidden || manualClose || authBlocked) {
      return;
    }
    await loadInitialLogs();
    if (document.hidden || manualClose || authBlocked) {
      return;
    }
    connect();
  }

  function connect() {
    if (eventSource) {
      eventSource.onopen = null;
      eventSource.onmessage = null;
      eventSource.onerror = null;
      eventSource.close();
    }
    manualClose = false;
    const nextSource = new EventSource("/api/logs/ws");
    eventSource = nextSource;
    setStatus(false, "\u8fde\u63a5\u4e2d...");
    nextSource.onopen = function () {
      setStatus(true, "\u5df2\u8fde\u63a5");
    };
    nextSource.onmessage = function (event) {
      applyLogEventData(event.data || "");
    };
    nextSource.onerror = function () {
      if (eventSource !== nextSource || manualClose || authBlocked) {
        return;
      }
      setStatus(false, "\u8fde\u63a5\u5f02\u5e38\uff0c\u51c6\u5907\u91cd\u8fde");
      if (nextSource.readyState === EventSource.CLOSED) {
        eventSource = null;
        void loadInitialLogs();
        window.setTimeout(() => {
          if (!document.hidden && !manualClose && !authBlocked && !eventSource) {
            connect();
          }
        }, 1500);
      }
    };
  }

  function disconnect() {
    manualClose = true;
    if (!eventSource) {
      setStatus(false, "\u5df2\u6682\u505c");
      return;
    }
    eventSource.onopen = null;
    eventSource.onmessage = null;
    eventSource.onerror = null;
    eventSource.close();
    eventSource = null;
    setStatus(false, "\u5df2\u6682\u505c");
  }

  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) {
      renderQueued = false;
      manualClose = false;
      startLiveLogs();
      scheduleRender();
    } else {
      disconnect();
    }
  });

  reconnectBtn.addEventListener("click", function () {
    manualClose = false;
    authBlocked = false;
    startLiveLogs();
  });

  pinBtn.addEventListener("click", function () {
    setPinned(!pinned);
  });

  clearBtn.addEventListener("click", async function () {
    try {
      const response = await fetch("/api/logs/clear", { method: "POST", headers: csrfHeaders("POST") });
      const payload = await response.json();
      if (response.status === 401 || payload.code === 401) {
        notifyAuthRequired();
        throw new Error(payload.msg || "请先登录");
      }
      if (payload.code !== 200) {
        throw new Error(payload.msg || "\u6e05\u7a7a\u65e5\u5fd7\u5931\u8d25");
      }
      rawText = "";
      setPinned(false);
      renderText();
      setStatus(true, "\u65e5\u5fd7\u5df2\u6e05\u7a7a");
    } catch (error) {
      setStatus(false, error.message || "\u6e05\u7a7a\u65e5\u5fd7\u5931\u8d25");
    }
  });

  backBtn.addEventListener("click", function () {
    if (window.parent && window.parent !== window) {
      window.parent.postMessage({ type: "flowpan:logs-back" }, window.location.origin);
      return;
    }
    window.location.href = "/";
  });

  startLiveLogs();
})();
