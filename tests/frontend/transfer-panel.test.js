const { readSource } = require('../helpers/source');
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.resolve(__dirname, "..", "..", "web", "assets");
const transferPanelSource = readSource(path.join(assetsDir, "features", "transfer", "panel.js"), "utf8");

function newTransferPanelState(overrides = {}) {
  const window = {
    FlowpanPanelUtils: {
      responseOK(payload, fallback) {
        if (!payload || payload.code !== 200) {
          throw new Error((payload && payload.msg) || fallback || "request failed");
        }
        return payload.data || {};
      },
      pagination: {
        totalPages: () => 1,
        rangeText: () => "",
        setPage: () => {},
      },
    },
  };
  vm.runInNewContext(transferPanelSource, { window }, { filename: "transfer-panel.js" });
  const panel = window.FlowpanTransferPanel;
  const state = {
    ...panel.data(),
    showNotice() {},
    ...overrides,
  };
  for (const [name, method] of Object.entries(panel.methods)) {
    state[name] = method.bind(state);
  }
  return state;
}

test("transfer target path save preserves cid for unchanged path", async () => {
  let requestBody = null;
  const state = newTransferPanelState({
    async requestJSON(_url, options) {
      requestBody = JSON.parse(options.body);
      return {
        code: 200,
        data: {
          target_path: requestBody.target_path,
          target_cid: requestBody.target_cid,
          remove_repeat: requestBody.remove_repeat,
          auto_organize: requestBody.auto_organize,
        },
      };
    },
  });
  state.transferTargetPath = "/Flowpan/整理目录";
  state.setTransferTargetCID("123456", "/Flowpan/整理目录");

  await state.saveTransferTargetPath();

  assert.equal(requestBody.target_path, "/Flowpan/整理目录");
  assert.equal(requestBody.target_cid, "123456");
  assert.equal(state.transferTargetCID, "123456");
});

test("transfer target path save reuses cached cid for selected path", async () => {
  let requestBody = null;
  const state = newTransferPanelState({
    dirPickerCachedData(type, targetPath, options) {
      if (type === "cloud" && targetPath === "/Flowpan/新目录" && options.allowCIDOnly) {
        return { current_id_text: "789000" };
      }
      return null;
    },
    async requestJSON(_url, options) {
      requestBody = JSON.parse(options.body);
      return {
        code: 200,
        data: {
          target_path: requestBody.target_path,
          target_cid: requestBody.target_cid,
          remove_repeat: requestBody.remove_repeat,
          auto_organize: requestBody.auto_organize,
        },
      };
    },
  });
  state.transferTargetPath = "/Flowpan/新目录";
  state.setTransferTargetCID("123456", "/Flowpan/旧目录");

  await state.saveTransferTargetPath();

  assert.equal(requestBody.target_path, "/Flowpan/新目录");
  assert.equal(requestBody.target_cid, "789000");
  assert.equal(state.transferTargetCID, "789000");
  assert.equal(state.transferTargetCIDPath, "/Flowpan/新目录");
});

test("transfer offline quota text uses backend summary", () => {
  const state = newTransferPanelState();
  state.transferOfflineQuota = {
    summary: {
      total: 1000,
      used: 320,
      remaining: 680,
      text: "剩余 680 / 1000，已用 320",
    },
  };

  assert.equal(state.transferOfflineQuotaText(), "剩余 680 / 1000，已用 320");
});

test("transfer offline quota is loaded through Flowpan backend", async () => {
  const calls = [];
  const state = newTransferPanelState({
    async requestJSON(url) {
      calls.push(url);
      return {
        code: 200,
        data: {
          summary: {
            total: 100,
            used: 3,
            remaining: 97,
            text: "剩余 97 / 100，已用 3",
          },
        },
      };
    },
  });

  await state.loadTransferOfflineQuota();

  assert.deepEqual(calls, ["/api/plugins/115/offline/quota"]);
  assert.equal(state.transferOfflineQuotaText(), "剩余 97 / 100，已用 3");
});
