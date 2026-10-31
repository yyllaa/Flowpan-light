(function () {
  "use strict";
  window.FlowpanDirectoryPicker = {
    create() {
      return {
        data() { return {
        dirPicker: {
          visible: false,
          type: "local",
          scope: "strm",
          title: "",
          field: "",
          current: "",
          currentId: "",
          parentId: "",
          parent: "",
          items: [],
          loading: false,
          actionLoading: false,
          error: "",
          requestId: 0,
          accountId: "",
        },
        dirPickerNameDialog: {
          visible: false,
          mode: "mkdir",
          title: "",
          name: "",
          item: null,
          error: "",
        },
        dirPickerCache: {},
        dirPickerCacheTtl: 5 * 60 * 1000,
        }; },
        computed: {
        },
        methods: {
      openLocalDirPicker() {
        this.openDirPicker("strm", "local", "选择本地输出目录", "local_path", this.strmForm.local_path);
      },
      openCloudDirPicker() {
        this.openDirPicker("strm", "cloud", "选择115网盘目录", "pan_path", this.strmForm.pan_path || "/");
      },
      async openDirPicker(scope, type, title, field, startPath) {
        if (this.dirPicker.actionLoading) return;
        this.cancelDirPickerNameDialog();
        const pickerType = type || "local";
        const requestId = (Number(this.dirPicker.requestId) || 0) + 1;
        this.dirPicker = {
          ...this.dirPicker,
          visible: true,
          scope,
          type: pickerType,
          title,
          field,
          current: "",
          currentId: "",
          parentId: "",
          parent: "",
          items: [],
          loading: true,
          error: "",
          accountId: pickerType === "sub115Pool" ? (this.dirPicker.accountId || "") : "",
          requestId,
        };
        const initialPath = pickerType === "local" ? this.normalizeLocalPickerStart(startPath) : (startPath || "");
        await this.loadDirPicker(initialPath, { fallbackPath: pickerType === "local" ? "" : "/", pickerType, requestId });
      },
      closeDirPicker() {
        if (this.dirPicker.actionLoading) return;
        if (this.dirPicker.scope === "files") {
          this.filesClipboard = null;
          this.$nextTick(() => this.filesFocusReturn?.focus());
        }
        this.cancelDirPickerNameDialog();
        this.dirPicker.visible = false;
        this.dirPicker.requestId = (Number(this.dirPicker.requestId) || 0) + 1;
      },
      dirPickerCacheKey(type, targetPath) {
        const normalized = type === "local" ? String(targetPath || "") : (targetPath || "/");
        const account = type === "sub115Pool" ? String(this.dirPicker.accountId || "") : "";
        return `${type}:${account}:${normalized}`;
      },
      dirPickerCachedData(type, targetPath, options = {}) {
        const cacheKey = this.dirPickerCacheKey(type, targetPath);
        const cached = this.dirPickerCache && this.dirPickerCache[cacheKey];
        if (!cached || Date.now() - cached.time >= this.dirPickerCacheTtl) {
          return null;
        }
        if (cached.cidOnly && !options.allowCIDOnly) {
          return null;
        }
        return this.cloneDirPickerData(cached.data || {});
      },
      cloneDirPickerData(data) {
        return {
          current: data.current || "",
          current_id: data.current_id || 0,
          current_id_text: data.current_id_text || (data.current_id ? String(data.current_id) : ""),
          parent_id: data.parent_id || 0,
          parent_id_text: data.parent_id_text || (data.parent_id ? String(data.parent_id) : ""),
          parent: data.parent || "",
          items: (data.items || []).map((item) => ({
            ...item,
            type: item.type || (item.is_dir === false ? "file" : "dir"),
            is_dir: item.is_dir !== false && item.type !== "file",
            id_text: item.id_text || (item.id ? String(item.id) : ""),
            parent_id_text: item.parent_id_text || (item.parent_id ? String(item.parent_id) : ""),
          })),
        };
      },
      cacheDirPickerData(type, targetPath, data) {
        const cacheKey = this.dirPickerCacheKey(type, targetPath);
        const cloned = this.cloneDirPickerData(data || {});
        this.dirPickerCache = {
          ...(this.dirPickerCache || {}),
          [cacheKey]: { time: Date.now(), data: cloned, cidOnly: false },
        };
        return cloned;
      },
      cacheDirCID(type, targetPath, cid) {
        const target = String(targetPath || "").trim();
        const value = String(cid || "").trim();
        if (!target || !value || value === "0") {
          return;
        }
        const cacheKey = this.dirPickerCacheKey(type, target);
        const cached = this.dirPickerCache && this.dirPickerCache[cacheKey];
        const keepFullList = cached && !cached.cidOnly && Date.now() - cached.time < this.dirPickerCacheTtl;
        const existing = keepFullList && cached.data ? cached.data : {};
        const data = this.cloneDirPickerData({
          ...existing,
          current: target,
          current_id_text: value,
          items: existing.items || [],
        });
        this.dirPickerCache = {
          ...(this.dirPickerCache || {}),
          [cacheKey]: { time: Date.now(), data, cidOnly: !keepFullList },
        };
      },
      cacheCloudDirCID(targetPath, cid) {
        return this.cacheDirCID("cloud", targetPath, cid);
      },
      cacheSub115DirCID(targetPath, cid) {
        return this.cacheDirCID("sub115", targetPath, cid);
      },      applyDirPickerData(data) {
        this.dirPicker.current = data.current || "";
        this.dirPicker.currentId = data.current_id_text || (data.current_id ? String(data.current_id) : "");
        this.dirPicker.parentId = data.parent_id_text || (data.parent_id ? String(data.parent_id) : "");
        this.dirPicker.parent = data.parent || "";
        this.dirPicker.items = (data.items || []).map((item) => ({ ...item }));
      },
      dirPickerRequestActive(type, requestId) {
        return this.dirPicker.visible && this.dirPicker.type === type && this.dirPicker.requestId === requestId;
      },
      async refreshDirPicker() {
        await this.loadDirPicker(this.dirPicker.current, { force: true, cid: this.dirPicker.currentId, parentCid: this.dirPicker.parentId });
      },
      normalizeDirPickerCID(value) {
        const text = String(value || "").trim();
        if (!text || text === "0" || !/^\d+$/.test(text)) {
          return "";
        }
        return text;
      },
      clearDirPickerCacheForCurrentType() {
        const type = this.dirPicker.type || "local";
        const account = type === "sub115Pool" ? String(this.dirPicker.accountId || "") : "";
        const prefix = `${type}:${account}:`;
        const next = {};
        for (const [key, value] of Object.entries(this.dirPickerCache || {})) {
          if (!key.startsWith(prefix)) {
            next[key] = value;
          }
        }
        this.dirPickerCache = next;
      },
      dirPickerCanCreateFolder() {
        if (!this.dirPicker.visible || this.dirPicker.loading || this.dirPicker.actionLoading) {
          return false;
        }
        if (this.dirPicker.type === "local") {
          return !!this.dirPicker.current;
        }
        return true;
      },
      dirPickerCanRenameItem(item) {
        if (!item || this.dirPicker.loading || this.dirPicker.actionLoading) {
          return false;
        }
        if (this.dirPicker.type === "local") {
          return !!item.path;
        }
        return !!(item.id || item.id_text);
      },
      dirPickerItemKind(item) {
        return item && item.is_dir === false ? "文件" : "目录";
      },
      dirPickerItemSizeText(item) {
        if (!item || item.is_dir !== false) return "";
        if (item.size_text) return item.size_text;
        const bytes = Number(item.size || 0);
        if (!bytes) return "0 B";
        const units = ["B", "KB", "MB", "GB", "TB"];
        let value = bytes;
        let unit = 0;
        while (value >= 1024 && unit < units.length - 1) {
          value /= 1024;
          unit += 1;
        }
        return unit === 0 ? `${bytes} ${units[unit]}` : `${value.toFixed(2)} ${units[unit]}`;
      },
      dirPickerItemMeta(item) {
        if (!item) return [];
        const parts = [this.dirPickerItemKind(item)];
        const size = this.dirPickerItemSizeText(item);
        if (size) parts.push(size);
        if (item.id_text || item.id) parts.push(`ID ${item.id_text || item.id}`);
        if (item.parent_id_text || item.parent_id) parts.push(`PID ${item.parent_id_text || item.parent_id}`);
        if (item.pickcode) parts.push(`Pickcode ${item.pickcode}`);
        if (item.sha1) parts.push(`SHA1 ${item.sha1}`);
        if (item.modified_at) parts.push(`修改 ${item.modified_at}`);
        return parts;
      },
      createDirPickerFolder() {
        if (!this.dirPickerCanCreateFolder()) return;
        this.openDirPickerNameDialog("mkdir", null);
      },
      renameDirPickerItem(item) {
        if (!this.dirPickerCanRenameItem(item)) return;
        this.openDirPickerNameDialog("rename", item);
      },
      openDirPickerNameDialog(mode, item) {
        const isRename = mode === "rename";
        const currentName = isRename ? String(item && item.name || "").trim() : "";
        this.dirPickerNameDialog = {
          visible: true,
          mode: isRename ? "rename" : "mkdir",
          title: isRename ? `修改${this.dirPickerItemKind(item)}名称` : "新建文件夹",
          name: currentName,
          item: item ? { ...item } : null,
          error: "",
        };
        if (typeof this.$nextTick === "function") {
          this.$nextTick(() => {
            const input = document.querySelector("[data-dir-picker-name-input]");
            if (input) {
              input.focus();
              input.select();
            }
          });
        }
      },
      cancelDirPickerNameDialog() {
        if (this.dirPicker.actionLoading) return;
        this.dirPickerNameDialog = {
          visible: false,
          mode: "mkdir",
          title: "",
          name: "",
          item: null,
          error: "",
        };
      },
      validateDirPickerName(name) {
        const cleaned = String(name || "").trim();
        if (!cleaned) {
          throw new Error("名称不能为空");
        }
        if (/[\\/]/.test(cleaned)) {
          throw new Error("名称不能包含路径分隔符");
        }
        return cleaned;
      },
      async submitDirPickerNameDialog() {
        if (!this.dirPickerNameDialog.visible || this.dirPicker.actionLoading) return;
        let name;
        try {
          name = this.validateDirPickerName(this.dirPickerNameDialog.name);
        } catch (error) {
          this.dirPickerNameDialog.error = error.message || "名称无效";
          return;
        }
        const mode = this.dirPickerNameDialog.mode;
        const item = this.dirPickerNameDialog.item || {};
        if (mode === "rename" && name === String(item.name || "").trim()) {
          this.cancelDirPickerNameDialog();
          return;
        }
        const ok = await this.runDirPickerAction(mode === "rename" ? "/api/dir-picker/rename" : "/api/dir-picker/mkdir", {
          type: this.dirPicker.type || "cloud",
          path: mode === "rename" ? (item.path || "") : (this.dirPicker.current || (this.dirPicker.type === "local" ? "" : "/")),
          id: mode === "rename" ? Number(item.id || item.id_text || 0) : 0,
          name,
          account_id: this.dirPicker.accountId || "",
        }, mode === "rename" ? "名称已修改" : "文件夹已创建");
        if (ok) {
          this.cancelDirPickerNameDialog();
        }
      },
      async runDirPickerAction(endpoint, payload, successMessage) {
        this.dirPicker.actionLoading = true;
        this.dirPicker.error = "";
        try {
          const response = await this.requestJSON(endpoint, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
            timeoutMs: 30000,
          });
          if (response.code !== 200) {
            throw new Error(response.msg || "目录操作失败");
          }
          this.clearDirPickerCacheForCurrentType();
          this.showNotice(response.msg || successMessage || "目录操作完成", "success");
          await this.loadDirPicker(this.dirPicker.current, { force: true });
          return true;
        } catch (error) {
          this.dirPicker.error = error.message || "目录操作失败";
          if (this.dirPickerNameDialog && this.dirPickerNameDialog.visible) {
            this.dirPickerNameDialog.error = this.dirPicker.error;
          }
          this.showNotice(this.dirPicker.error, "warning");
          return false;
        } finally {
          this.dirPicker.actionLoading = false;
        }
      },
      async loadDirPickerRoot() {
        await this.loadDirPicker(this.dirPicker.type === "local" || (this.dirPicker.filesLocalTarget && this.dirPicker.filesAccount === "local") ? "" : "/", { cid: "" });
      },
      async loadDirPicker(targetPath, options = {}) {
        if (this.dirPicker.scope === "files") return this.filesLoadPicker(this.dirPicker.filesLocalTarget && this.dirPicker.filesAccount === "local" ? (targetPath || "") : (targetPath || "/"), options);
        const pickerType = options.pickerType || this.dirPicker.type || "local";
        const requestId = options.requestId || ((Number(this.dirPicker.requestId) || 0) + 1);
        this.dirPicker.requestId = requestId;
        this.dirPicker.loading = true;
        this.dirPicker.error = "";
        this.dirPicker.current = targetPath || (pickerType === "local" ? "" : "/");
        this.dirPicker.currentId = "";
        this.dirPicker.parentId = "";
        this.dirPicker.parent = "";
        this.dirPicker.items = [];
        try {
          let endpoint = "/api/cloud/dirs";
          if (pickerType === "local") {
            endpoint = "/api/local/dirs";          } else if (pickerType === "sub115") {
            endpoint = "/api/sub115/dirs";
          } else if (pickerType === "sub115Pool") {
            endpoint = "/api/sub115/pool/dirs";
          }
          const cached = options.force ? null : this.dirPickerCachedData(pickerType, targetPath);
          if (cached) {
            if (this.dirPickerRequestActive(pickerType, requestId)) {
              this.applyDirPickerData(cached);
            }
            return;
          }
          const params = new URLSearchParams({ path: targetPath || "" });
          params.set("only_dirs", "1");
          const cid = this.normalizeDirPickerCID(options.cid);
          const parentCid = this.normalizeDirPickerCID(options.parentCid);
          if (cid && pickerType !== "local") {
            params.set("cid", cid);
          }
          if (parentCid && pickerType !== "local") {
            params.set("parent_cid", parentCid);
          }
          if (pickerType === "sub115Pool" && this.dirPicker.accountId) {
            params.set("account_id", this.dirPicker.accountId);
          }
          if (options.force) {
            params.set("refresh", "1");
          }
          const payload = await this.requestJSON(endpoint + "?" + params.toString(), { timeoutMs: 15000 });
          if (payload.code !== 200 || !payload.data) {
            throw new Error(payload.msg || "读取目录失败");
          }
          if (!this.dirPickerRequestActive(pickerType, requestId)) {
            return;
          }
          const data = this.cacheDirPickerData(pickerType, targetPath, payload.data);
          if (this.dirPickerRequestActive(pickerType, requestId)) {
            this.applyDirPickerData(data);
          }
        } catch (error) {
          if (!this.dirPickerRequestActive(pickerType, requestId)) {
            return;
          }
          if (Object.prototype.hasOwnProperty.call(options, "fallbackPath") && options.fallbackPath !== targetPath) {
            await this.loadDirPicker(options.fallbackPath, { force: options.force, pickerType, requestId });
            return;
          }
          this.dirPicker.error = error.message || "读取目录失败";
          this.dirPicker.items = [];
        } finally {
          if (this.dirPickerRequestActive(pickerType, requestId)) {
            this.dirPicker.loading = false;
          }
        }
      },
      normalizeLocalPickerStart(targetPath) {
        const text = String(targetPath || "").trim();
        if (!text) {
          return "";
        }
        if (/[?*<>|]/.test(text)) {
          return "";
        }
        return text;
      },
      useDirPickerCurrent() {
        if (!this.dirPicker.current) {
          return;
        }
        this.useDirPickerPath(this.dirPicker.current, {
          id: this.dirPicker.currentId,
          id_text: this.dirPicker.currentId,
          path: this.dirPicker.current,
          name: this.dirPicker.current ? this.dirPicker.current.split(/[\\/]/).filter(Boolean).pop() : "",
        });
      },
      useDirPickerPath(targetPath, item) {
        if (this.dirPicker.scope === "files") return this.filesUseTarget(targetPath, item);
        if (this.dirPicker.scope === "filesLocal") return this.filesApplyLocal(targetPath);
        if (!targetPath) {
          return;
        }
        if (this.dirPicker.scope === "sub115Pool" && typeof this.applySub115PoolReceiveDir === "function") {
          this.applySub115PoolReceiveDir(this.dirPicker.field, targetPath, item || {});
        } else if (this.dirPicker.scope === "audiobook" && this.audiobookServiceConfig) {
          this.audiobookServiceConfig[this.dirPicker.field] = targetPath;
        } else if (this.dirPicker.scope === "fuse" && this.fuseForm) {
          this.fuseForm[this.dirPicker.field] = targetPath;
        } else if (this.dirPicker.scope === "transfer") {
          this[this.dirPicker.field] = targetPath;
          if (typeof this.setTransferTargetCID === "function") {
            this.setTransferTargetCID(item && (item.id_text || item.id), targetPath);
          }
          if (typeof this.saveTransferSettings === "function") {
            this.saveTransferSettings();
          }
        } else if (this.dirPicker.scope === "organize" && this.organizeForm) {
          this.organizeForm[this.dirPicker.field] = targetPath;
          if (typeof this.setOrganizeDirCID === "function") {
            this.setOrganizeDirCID(this.dirPicker.field, item && (item.id_text || item.id));
          }        } else if (this.dirPicker.scope === "organizeCategoryRules" && typeof this.applyOrganizeCategoryDir === "function") {
          this.applyOrganizeCategoryDir(targetPath, item || {});
        } else if (this.dirPicker.scope === "interaction" && this.interactionForm) {
          const field = String(this.dirPicker.field || "");
          if (field === "workflow.transfer_target_path") {
            this.interactionForm.workflow.transfer_target_path = targetPath;
          }
        } else if (this.dirPicker.scope === "plugin115FolderClean" && typeof this.apply115FolderCleanDir === "function") {
          this.apply115FolderCleanDir(this.dirPicker.field, targetPath, item || {});
        } else {
          this.strmForm[this.dirPicker.field] = targetPath;
        }
        this.closeDirPicker();
      },
        },
      };
    },
    view(vm) {
      return window.FlowpanViewBindings(vm, ["dirPicker", "dirPickerNameDialog", "filesAccounts", "filesClipboard", "filesPickerCrumbs", "filesRecent"], ["openLocalDirPicker", "openCloudDirPicker", "openDirPicker", "closeDirPicker", "dirPickerCacheKey", "dirPickerCachedData", "cloneDirPickerData", "cacheDirPickerData", "cacheDirCID", "cacheCloudDirCID", "cacheSub115DirCID", "dirPickerRequestActive", "refreshDirPicker", "normalizeDirPickerCID", "clearDirPickerCacheForCurrentType", "dirPickerCanCreateFolder", "dirPickerCanRenameItem", "dirPickerItemKind", "dirPickerItemSizeText", "dirPickerItemMeta", "createDirPickerFolder", "renameDirPickerItem", "openDirPickerNameDialog", "cancelDirPickerNameDialog", "validateDirPickerName", "submitDirPickerNameDialog", "runDirPickerAction", "loadDirPickerRoot", "loadDirPicker", "normalizeLocalPickerStart", "useDirPickerCurrent", "useDirPickerPath", "filesChangeLocalTargetAccount", "filesPickerKey", "filesOpenPickerCrumb", "filesTargetBlocked", "filesOpenRecent", "filesLoadPicker"]);
    },
    Component: {
      props: { model: { type: Object, required: true } },
      setup(props) { return props.model; },
      template: `
        <div v-if="dirPicker.visible" class="modal-mask" :class="{ 'files-target-mask': dirPicker.scope === 'files', 'files-local-picker-mask': dirPicker.scope === 'filesLocal' }" @click.self="closeDirPicker">
          <section class="dir-modal" :class="{ 'files-target-picker': dirPicker.scope === 'files' }" role="dialog" aria-modal="true" aria-labelledby="dir-picker-title" @keydown="dirPicker.scope === 'files' && filesPickerKey($event)" @keydown.esc.stop.prevent="dirPickerNameDialog.visible ? cancelDirPickerNameDialog() : closeDirPicker()">
            <header class="dir-modal-head">
              <strong id="dir-picker-title">{{ dirPicker.title }}</strong>
            <label v-if="dirPicker.scope === 'files' && (dirPicker.filesLocalTarget || dirPicker.filesTargetAccounts)" class="files-target-account"><select class="select" aria-label="目标位置" :value="dirPicker.filesAccount" :disabled="dirPicker.actionLoading" @change="filesChangeLocalTargetAccount($event.target.value)"><option value="local">本机目录</option><option v-for="account in filesAccounts" :key="account.id" :value="account.id">{{ account.name }}</option></select></label>
              <button class="modal-close" type="button" aria-label="关闭" :disabled="dirPicker.actionLoading" @click="closeDirPicker">×</button>
            </header>
            <div v-if="dirPicker.scope === 'files'" class="files-target-navigation">
              <nav class="files-target-crumbs" aria-label="目标目录路径"><template v-for="(crumb, index) in filesPickerCrumbs" :key="crumb.id"><span v-if="index" class="files-target-separator" aria-hidden="true">/</span><button type="button" :title="crumb.path || '根目录'" :aria-label="index === 0 ? '根目录' : crumb.name" :aria-current="index === filesPickerCrumbs.length - 1 ? 'page' : null" :disabled="dirPicker.loading || dirPicker.actionLoading || index === filesPickerCrumbs.length - 1" @click="filesOpenPickerCrumb(crumb)"><span v-if="index === 0" aria-hidden="true">⌂</span><template v-else>{{ crumb.name }}</template></button></template></nav>
              <button class="button" type="button" title="刷新" aria-label="刷新" :disabled="dirPicker.loading || dirPicker.actionLoading" @click="refreshDirPicker()"><span class="dir-action-symbol plugin-action-icon refresh" aria-hidden="true"></span><span class="dir-action-label">刷新</span></button>
            </div>
            <div v-if="dirPicker.scope !== 'files'" class="dir-current">{{ dirPicker.current || "根目录" }}</div>
            <div v-if="dirPicker.scope === 'files' && !dirPicker.filesLocalTarget && filesRecent.length" class="files-target-recent"><span>最近使用</span><button v-for="recent in filesRecent" :key="recent.id_text" class="button ghost" :disabled="filesTargetBlocked(recent)" @click="filesOpenRecent(recent)">{{ recent.name }}</button></div>
            <div v-if="dirPicker.error" class="alert warning">{{ dirPicker.error }}</div>
            <div v-if="dirPicker.scope !== 'files'" class="dir-actions dir-picker-actions">
              <button class="button primary" type="button" title="上级目录" aria-label="上级目录" :disabled="!dirPicker.parent || dirPicker.loading || dirPicker.actionLoading" @click="loadDirPicker(dirPicker.parent, { cid: dirPicker.parentId })"><span class="dir-action-symbol" aria-hidden="true">↑</span><span class="dir-action-label">上级目录</span></button>
              <button class="button" type="button" title="根目录" aria-label="根目录" :disabled="dirPicker.loading" @click="loadDirPickerRoot()"><span class="dir-action-symbol" aria-hidden="true">⌂</span><span class="dir-action-label">根目录</span></button>
              <button class="button" type="button" title="刷新" aria-label="刷新" :disabled="dirPicker.loading" @click="refreshDirPicker()"><span class="dir-action-symbol plugin-action-icon refresh" aria-hidden="true"></span><span class="dir-action-label">刷新</span></button>
              <button v-if="dirPicker.scope !== 'files'" class="button" type="button" title="新建文件夹" aria-label="新建文件夹" :disabled="!dirPickerCanCreateFolder()" @click="createDirPickerFolder()"><span class="dir-action-symbol" aria-hidden="true">+</span><span class="dir-action-label">新建文件夹</span></button>
              <button v-if="dirPicker.scope !== 'files'" class="button success" type="button" :disabled="!dirPicker.current || dirPicker.loading" @click="useDirPickerCurrent()">使用当前目录</button>
            </div>
            <div class="dir-list">
              <div
                v-for="item in dirPicker.items"
                :key="(item.id_text || item.id || item.path) + ':' + item.name"
                class="dir-item"
                :class="{ 'dir-file-item': item.is_dir === false }"
              >
                <button class="dir-enter" type="button" :disabled="item.is_dir === false || (dirPicker.scope === 'files' && (dirPicker.actionLoading || (!dirPicker.filesLocalTarget && filesClipboard?.items.some(x => x.type === 'dir' && x.file_id_text === item.id_text))))" @click="item.is_dir !== false && loadDirPicker(item.path, { cid: item.id_text || item.id, parentCid: item.parent_id_text || item.parent_id })">
                  <span class="dir-kind">{{ dirPickerItemKind(item) }}</span>
                  <span class="dir-name">{{ item.name }}</span>
                  <small class="dir-meta">
                    <template v-for="part in dirPickerItemMeta(item)" :key="part"><span>{{ part }}</span></template>
                  </small>
                </button>
                <div class="dir-item-actions">
                  <button v-if="dirPicker.scope !== 'files'" class="dir-rename" type="button" :disabled="!dirPickerCanRenameItem(item)" @click="renameDirPickerItem(item)">改名</button>
                  <button v-if="item.is_dir !== false && dirPicker.scope !== 'files'" class="dir-pick" type="button" @click="useDirPickerPath(item.path, item)">选择</button>
                </div>
              </div>
              <div v-if="!dirPicker.loading && !dirPicker.items.length" class="empty-state dir-empty-state">当前目录为空。</div>
              <div v-if="dirPicker.loading" class="empty-state dir-empty-state">读取中...</div>
              <button v-if="dirPicker.scope === 'files' && dirPicker.filesOffset < dirPicker.filesTotal" class="button ghost files-target-more" :disabled="dirPicker.loading || dirPicker.actionLoading" @click="filesLoadPicker(dirPicker.current, {cid: dirPicker.currentId, append: true})">加载更多</button>
            </div>
            <footer v-if="dirPicker.scope === 'files'" class="files-target-footer"><span>已选 {{ dirPicker.filesOrigin === 'local' ? dirPicker.filesLocalPaths.length : (filesClipboard?.items.length || 0) }} 项</span><button class="button ghost" :disabled="dirPicker.actionLoading" @click="closeDirPicker">取消</button><button class="button primary" :disabled="filesTargetBlocked()" @click="useDirPickerCurrent()">{{ dirPicker.actionLoading ? '处理中' : (dirPicker.filesLocalTarget ? (dirPicker.filesLocalAction === 'move' ? '移动到这里' : '复制到这里') : (filesClipboard?.action === 'copy' ? '复制到这里' : '移动到这里')) }}</button></footer>
            <div v-if="dirPickerNameDialog.visible" class="dir-name-dialog-backdrop" @click.self="cancelDirPickerNameDialog">
              <form novalidate class="dir-name-dialog" role="dialog" aria-modal="true" aria-labelledby="dir-picker-name-title" @submit.prevent="submitDirPickerNameDialog">
                <header class="dir-name-dialog-head">
                  <strong id="dir-picker-name-title">{{ dirPickerNameDialog.title }}</strong>
                  <button class="modal-close" type="button" aria-label="关闭" :disabled="dirPicker.actionLoading" @click="cancelDirPickerNameDialog">×</button>
                </header>
                <label class="plugin-modal-field">
                  <span>名称</span>
                  <input
                    v-model.trim="dirPickerNameDialog.name"
                    class="input"
                    type="text"
                    autocomplete="off"
                    data-dir-picker-name-input
                    placeholder="请输入名称"
                  />
                </label>
                <div v-if="dirPickerNameDialog.error" class="alert warning dir-name-dialog-error">{{ dirPickerNameDialog.error }}</div>
                <div class="dir-name-dialog-actions">
                  <button class="button transfer-secondary-button" type="button" :disabled="dirPicker.actionLoading" @click="cancelDirPickerNameDialog">取消</button>
                  <button class="button primary" type="submit" :disabled="dirPicker.actionLoading">{{ dirPicker.actionLoading ? "处理中" : "确认" }}</button>
                </div>
              </form>
            </div>
          </section>
        </div>
      `,
    },
  };
})();
