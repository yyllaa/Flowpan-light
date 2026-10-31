(function () {
  const { responseOK } = window.FlowpanPanelUtils;
  const taskID = () => Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, "0")).join("");
  const root = () => [{ id: "0", name: "主号网盘" }];
  const localCrumbs = path => {
    if (!path) return [{id:"",name:"根目录",path:""}];
    const windows=/^[A-Za-z]:[\\/]/.test(path),unc=/^[\\]{2}/.test(path);
    const crumbs=[{id:windows || unc ? "" : "/",name:"根目录",path:windows || unc ? "" : "/"}];
    if (windows) {
      let current=path.slice(0,2)+"\\";crumbs.push({id:current,name:path.slice(0,2),path:current});
      for(const name of path.slice(3).split(/[\\/]/).filter(Boolean)){current=current.replace(/[\\/]$/,"")+"\\"+name;crumbs.push({id:current,name,path:current});}
    } else if (unc) {
      const parts=path.slice(2).split(/[\\/]/).filter(Boolean);let current="\\\\"+parts.splice(0,2).join("\\");crumbs.push({id:current,name:current,path:current});
      for(const name of parts){current+="\\"+name;crumbs.push({id:current,name,path:current});}
    } else {
      let current="";for(const name of path.split("/").filter(Boolean)){current+="/"+name;crumbs.push({id:current,name,path:current});}
    }
    return crumbs;
  };
  const icon = path => `<svg class="files-action-icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${path}"/></svg>`;
  const icons = {
    open: icon("M3 7h6l2 2h10l-2 11H3z M3 7V4h6l2 3h7v2"), download: icon("M12 3v12 m-5-5 5 5 5-5 M4 16v5h16v-5"),
    rename: icon("m15 4 5 5 M4 20l4-1L21 6l-5-5L3 14z"), copy: icon("M9 9h12v12H9z M15 9V3H3v12h6"),
    move: icon("M3 5h7l2 2h8v5 M3 5v15h10 M14 16h8 m-3-3 3 3-3 3"), details: icon("M12 11v6 M12 7v.5 M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0"),
    delete: icon("M3 6h18 M9 6V3h6v3 M6 6l1 15h10l1-15 M10 10v7 M14 10v7"),
  };
  const labels = { mkdir: "新建文件夹", rename: "重命名", delete: "删除", copy: "复制到这里", move: "移动到这里", retry: "重试上传", discard: "移除暂存", crosscopy: "跨网盘复制" };
  window.FlowpanFilesPanel = {
    navTemplate: `<button class="nav-item" :class="{ active: activeNav === 'files' }" type="button" @click="setActiveNav('files')"><span class="nav-main"><span class="nav-icon files"></span><span class="nav-label">文件浏览</span></span></button>`,
    data() { return {
      filesSource: "cloud", filesSourceRestored: "", filesAccount: "main", filesAccounts: [], filesAccountsLoaded: false, filesCopyTasks: [], filesPollTimer: null, filesCopyTarget: "", filesCopyID: "", filesUploadDestination: null, filesUploadViewAccount: "main", filesResumeTarget: null,
      filesCrumbs: root(), filesItems: [], filesTotal: 0, filesPage: 1, filesLimit: 50,
      filesOrder: "file_name", filesAsc: true, filesSearch: "", filesQuery: "", filesSelected: [],
      filesBusy: false, filesLoaded: false, filesError: "", filesScope: "", filesEpoch: 0,
      filesClipboard: null, filesActiveItem: null, filesItemMenu: null, filesProperties: null, filesMenuPosition: null, filesDialog: null, filesName: "", filesSaving: false, filesDialogError: "",
      filesUploadQueue: [], filesUploading: false, filesStaged: [], filesQueueOpen: false, filesLocalOpen: false, filesLocalTarget: null, filesLocalTaskID: null, filesLocalPath: "", filesLocalInput: "", filesLocalParent: "", filesLocalItems: [], filesLocalSelected: [], filesLocalBusy: false, filesLocalSubmitting: false, filesLocalEpoch: 0, filesLocalError: "", filesLocalDownload: null, filesLocalTasks: [], filesLocalSamples: {}, filesShowCompleted: false, filesTaskBusy: false, filesTaskError: "", filesTransferEpoch: 0, filesTaskConfirm: null, filesUploadSamples: {}, filesUploadDirty: {},
      filesSelecting: false, filesSearchOpen: false, filesAddOpen: false, filesLocations: {}, filesRecent: [],
    }; },
    computed: {
      filesLocalCrumbs() { return localCrumbs(this.filesLocalPath || ""); },
      filesPickerCrumbs() {
        const p=this.dirPicker;
        if (!(p.filesLocalTarget && p.filesAccount === "local")) return (p.filesCrumbs || []).map((c,index,list)=>({...c,name:index ? c.name : "根目录",path:"/"+list.slice(1,index+1).map(x=>x.name).join("/")}));
        return localCrumbs(p.current || "");
      },
      filesLocalDestination() {
        return this.filesLocalTarget || {account:this.filesAccount,scope:this.filesScope,parent:this.filesCID,path:"/"+this.filesCrumbs.slice(1).map(x=>x.name).join("/"),crumbs:this.filesCrumbs.map(x=>({...x}))};
      },
      filesCID() { return this.filesCrumbs[this.filesCrumbs.length - 1].id; },
      filesWaiting() { return this.filesUploadQueue.some(job => job.phase === "等待上传"); },
      filesPages() { return Math.max(1, Math.ceil(this.filesTotal / this.filesLimit)); },
      filesChosen() { return this.filesItems.filter(item => this.filesSelected.includes(item.file_id_text)); },
      filesAllSelected() { return this.filesItems.length > 0 && this.filesItems.every(item => this.filesSelected.includes(item.file_id_text)); },
      filesDialogTitle() { return this.filesDialog ? labels[this.filesDialog.action] : ""; },
      filesTaskCount() { return this.filesUploadQueue.filter(job => job.phase !== "已完成" && !this.filesStaged.some(staged => staged.id === job.id)).length + this.filesStaged.filter(job => job.phase !== "complete").length + this.filesCopyTasks.filter(job => job.phase !== "complete").length + this.filesLocalTasks.filter(job=>job.phase !== "complete").length; },
      filesTasks() {
        const receiving = job => job.file && !job.received && this.filesStaged.some(s => s.id === job.id && s.phase === "receiving_file");
        const staged = this.filesStaged.filter(job => !this.filesUploadQueue.some(local => local.id === job.id && receiving(local))).map(job => ({...job, kind:"upload", label:"上传", progress:this.filesJobProgress(job), status:this.filesPhase(job.phase)}));
        const local = this.filesUploadQueue.filter(job => receiving(job) || !this.filesStaged.some(s => s.id === job.id)).map((job,index) => ({...job, id:job.id || "local-"+this.filesUploadQueue.indexOf(job), kind:"local", label:"上传", status:job.phase, uploaded:job.sent || 0}));
        return [...local, ...staged, ...this.filesCopyTasks.map(job=>({...job, kind:"copy", label:job.action === "move" ? "移动" : "复制", status:this.filesPhase(job.phase)})), ...this.filesLocalTasks.map(job=>({...job,kind:"mapped",label:job.move || job.direction === "local-move" ? "移动" : "复制",progress:this.filesJobProgress(job),status:job.phase === "pending" ? ({"to-local":"下载到本机","local-copy":"本机复制中","local-move":"本机移动中"}[job.direction] || this.filesPhase(job.phase)) : this.filesPhase(job.phase)}))];
      },
      filesCompletedCount() { return this.filesTasks.filter(job=>job.phase === "complete" || job.phase === "已完成").length; },
      filesVisibleTasks() { return this.filesTasks.filter(job=>this.filesShowCompleted || !["complete","已完成"].includes(job.phase)); },
    },
    methods: {
      filesApplyLocalListing() {
        let items=this.filesLocalItems.map(x=>({file_id_text:x.path,parent_id_text:this.filesLocalPath,name:x.name,type:x.is_dir?"dir":"file",size:x.size || 0,modify_time:Date.parse(x.modified_at || "")/1000 || 0,path:x.path,local:true}));
        if (this.filesQuery) items=items.filter(x=>x.name.toLocaleLowerCase().includes(this.filesQuery.toLocaleLowerCase()));
        items.sort((a,b)=>{if(a.type!==b.type)return a.type==="dir"?-1:1;const n=this.filesOrder==="file_size"?a.size-b.size:this.filesOrder==="user_utime"?a.modify_time-b.modify_time:a.name.localeCompare(b.name,"zh-CN");return this.filesAsc?n:-n;});
        this.filesTotal=items.length;this.filesPage=Math.min(this.filesPage,Math.max(1,Math.ceil(items.length/this.filesLimit)));this.filesItems=items.slice((this.filesPage-1)*this.filesLimit,this.filesPage*this.filesLimit);this.filesSelected=[];this.filesLoaded=true;
      },
      async loadFiles(refresh = false) {
        if (this.filesSource === "local") { if (!refresh && this.filesLoaded) this.filesApplyLocalListing(); else await this.filesLoadLocal(this.filesLocalPath); return; }
        if (this.filesBusy) return;
        this.filesBusy = true; this.filesError = "";
        const epoch = ++this.filesEpoch;
        const query = new URLSearchParams({ cid: this.filesCID, offset: String((this.filesPage - 1) * this.filesLimit), limit: String(this.filesLimit), order: this.filesOrder, asc: String(this.filesAsc), q: this.filesQuery, scope: this.filesScope, account: this.filesAccount });
        if (refresh) query.set("refresh", "1");
        try {
          const data = responseOK(await this.requestJSON("/api/files/list?" + query), "读取文件失败");
          if (epoch !== this.filesEpoch) return;
          this.filesScope = data.scope; this.filesItems = data.items || []; this.filesTotal = data.total || 0;
          this.filesSelected = []; this.filesLoaded = true;
        } catch (error) { if (epoch !== this.filesEpoch) return; this.filesError = error.message; if (error.message.includes("账号已变化")) { this.filesScope = ""; this.filesCrumbs = root(); this.filesClipboard = null; this.filesItems = []; this.filesLoaded = false; this.filesSelected = []; this.filesPage = 1; this.filesLocations = {}; this.filesRecent = []; this.filesSelecting = false; } }
        finally { if (epoch === this.filesEpoch) this.filesBusy = false; }
      },
      async filesLoadAccounts() {
        if (this.filesAccountsLoaded) return;
        this.filesAccounts = responseOK(await this.requestJSON("/api/files/accounts"), "读取账号失败") || [];
        this.filesAccountsLoaded = true;
      },
      filesSourceKey() { return "flowpan.files.source.v1:" + (this.auth?.username || "default"); },
      filesSaveSource() {
        try { window.localStorage?.setItem(this.filesSourceKey(), JSON.stringify({source:this.filesSource, account:this.filesAccount, path:this.filesLocalPath})); } catch (_) { /* Browsing remains available when storage is disabled. */ }
      },
      filesRestoreSource() {
        const key=this.filesSourceKey();
        if (this.filesSourceRestored === key) return;
        this.filesSourceRestored=key;
        let saved;
        try { saved=JSON.parse(window.localStorage?.getItem(key) || "null"); } catch (_) { saved=null; }
        this.filesAccount=this.filesAccounts.some(a=>a.id===saved?.account) ? saved.account : "main";
        this.filesSource=saved?.source === "local" ? "local" : "cloud";
        this.filesLocalPath=typeof saved?.path === "string" ? saved.path : "";
        this.filesCrumbs=root(); this.filesCrumbs[0].name=this.filesAccounts.find(a=>a.id===this.filesAccount)?.name || "主号网盘";
        this.filesSaveSource();
      },
      async initFiles() {
        await this.filesLoadAccounts(); this.filesRestoreSource();
        if (this.filesSource === "local") { if (!this.filesLoaded) { const epoch=this.filesLocalEpoch+1; await this.filesLoadLocal(this.filesLocalPath); if (this.filesSource === "local" && epoch === this.filesLocalEpoch) this.filesLoaded=!this.filesLocalError; } }
        else if (!this.filesLoaded) await this.loadFiles();
        this.filesSyncPolling();
      },
      async filesSwitchSource(value) {
        if (this.filesSaving || this.filesLocalSubmitting) return;
        if (value !== "local" && !this.filesAccounts.some(a=>a.id===value)) return;
        this.filesEpoch++; this.filesBusy=false; this.filesLocalEpoch++; this.filesLocalBusy=false;
        this.filesActiveItem=null; this.filesItemMenu=null; this.filesProperties=null; this.filesAddOpen=false; this.filesLocalOpen=false; this.filesLocalDownload=null;
        this.filesSelected=[]; this.filesLocalSelected=[]; this.filesSelecting=false; this.filesClipboard=null; this.filesError=""; this.filesLocalError=""; this.filesItems=[];this.filesLoaded=false;this.filesPage=1;this.filesQuery="";this.filesSearch="";
        if (value === "local") {
          this.filesSource="local"; this.filesSaveSource();
          const epoch=this.filesLocalEpoch+1; await this.filesLoadLocal(this.filesLocalPath);
          if (this.filesSource !== "local" || epoch !== this.filesLocalEpoch) return;
          this.filesLoaded=!this.filesLocalError;
        } else {
          this.filesSource="cloud"; this.filesAccount=value;
          await this.filesSwitchAccount();
        }
        this.filesSyncPolling();
      },
      async filesSwitchAccount() {
        if (this.filesBusy || this.filesSaving) return;
        this.filesActiveItem=null; this.filesEpoch++; this.filesScope = ""; this.filesCrumbs = root(); this.filesCrumbs[0].name = this.filesAccounts.find(a => a.id === this.filesAccount)?.name || "网盘";
        this.filesItems = []; this.filesSelected = []; this.filesClipboard = null; this.filesLocations = {}; this.filesRecent = []; this.filesPage = 1; this.filesQuery = ""; this.filesSearch = ""; this.filesLoaded = false; this.filesSelecting = false;
        this.filesSaveSource(); await this.loadFiles();
      },
      filesStopPolling() { if (this.filesPollTimer) clearTimeout(this.filesPollTimer); this.filesPollTimer = null; },
      filesSyncPolling() {
        this.filesStopPolling();
        if (this.activeNav !== "files" || typeof document === "undefined" || document.hidden || (!this.filesQueueOpen && !this.filesWatchUpload())) return;
        this.filesPollTimer = setTimeout(async () => { try { if (this.filesQueueOpen) await this.filesLoadTransfers(); else await this.filesLoadStaged(); } catch (error) { if(this.filesQueueOpen)this.filesTaskError=error.message;else this.filesError=error.message; } finally { this.filesSyncPolling(); } }, 1500);
      },
      async filesLoadTransfers() {
        if (this.filesTaskBusy) return;
        const epoch=++this.filesTransferEpoch;
        const jobs=responseOK(await this.requestJSON("/api/files/transfers"),"读取传输任务失败") || [];
        if (epoch!==this.filesTransferEpoch || this.filesTaskBusy) return;
        const now=Date.now(), previous=new Map(this.filesStaged.map(j=>[j.id,j]));
        const sample=job=>{const key=job.kind+":"+job.id,old=this.filesUploadSamples[key],bytes=job.uploaded || 0;this.filesUploadSamples[key]={bytes,time:now};return {...job,speed:old && now>old.time && bytes>=old.bytes && job.phase === "pending" ? (bytes-old.bytes)*1000/(now-old.time):null};};
        this.filesStaged=jobs.filter(j=>j.kind==="upload").map(j=>{const old=previous.get(j.id);if(j.phase==="complete" && old && old.phase!=="complete")this.filesUploadDirty[j.account+":"+j.parent]=true;return sample(j);});
        this.filesCopyTasks=jobs.filter(j=>j.kind==="copy");this.filesLocalTasks=jobs.filter(j=>j.kind==="mapped").map(sample);
        await this.filesRefreshUploads();
      },
      filesTaskRemovable(job) { return job.removable === true || (job.kind === "local" && ["已完成","未完成"].includes(job.phase)); },
      filesTaskRetryable(job) { return job.retryable === true || (job.kind === "local" && job.phase === "未完成" && !!job.file); },
      filesAskTaskAction(action,job) {
        if (this.filesTaskBusy) return;
        this.filesTaskConfirm={action,job:job ? {...job}:null};this.filesTaskError="";
      },
      async filesApplyTaskAction() {
        if (!this.filesTaskConfirm || this.filesTaskBusy) return;
        const {action,job}=this.filesTaskConfirm;
        const clearing=new Set(this.filesTasks.filter(x=>x.kind==="upload" && (action==="clear-all" ? x.removable : action==="clear-complete" && x.phase==="complete")).map(x=>x.id));
        this.filesTaskBusy=true;this.filesTaskError="";this.filesTransferEpoch++;
        try {
          let result={removed:0,retried:0,skipped:0};
          if (job?.kind === "local") {
            const original=this.filesUploadQueue.find((x,i)=>(x.id || "local-"+i)===job.id);
            if (!original) throw Error("任务已变化，请刷新后重试");
            if (action === "retry" && original.file) {original.phase="等待上传";original.error="";}
            else if (action === "delete") {
              if (original.id) result=responseOK(await this.requestJSON("/api/files/transfers",{method:"POST",body:JSON.stringify({action:"delete",kind:"upload",id:original.id})}),"任务操作失败");
              this.filesUploadQueue=this.filesUploadQueue.filter(x=>x!==original);
            }
          } else result=responseOK(await this.requestJSON("/api/files/transfers",{method:"POST",body:JSON.stringify({action,...(job?{kind:job.kind,id:job.id}:{})})}),"任务操作失败");
          if (action === "delete" && job) this.filesUploadQueue=this.filesUploadQueue.filter(x=>x.id!==job.id);
          if (action === "clear-all" || action === "clear-complete") this.filesUploadQueue=this.filesUploadQueue.filter(x=>action === "clear-complete" ? x.phase!=="已完成" : !["已完成","未完成"].includes(x.phase));
          if (action === "retry-failed") for (const x of this.filesUploadQueue) if (x.phase==="未完成" && x.file) {x.phase="等待上传";x.error="";}
          this.filesTaskConfirm=null;
          if (this.showNotice) this.showNotice(result.skipped ? "已处理，待核验或执行中的任务保留" : "操作完成","success");
          this.filesTaskBusy=false;await this.filesLoadTransfers();
          if (clearing.size) this.filesUploadQueue=this.filesUploadQueue.filter(x=>!clearing.has(x.id) || this.filesStaged.some(j=>j.id===x.id));
          if ((job?.kind === "local" && action === "retry") || action === "retry-failed") await this.filesRunQueue();
        } catch (error) {this.filesTaskError=error.message;}
        finally {this.filesTaskBusy=false;this.filesSyncPolling();}
      },
      async filesLoadCopies() { this.filesCopyTasks = responseOK(await this.requestJSON("/api/files/copies"), "读取复制任务失败") || []; },
      async initFileUploads() { await this.filesLoadAccounts(); if (this.filesQueueOpen) await this.filesLoadTransfers(); else {await this.filesLoadStaged(); await this.filesLoadCopies(); await this.filesLoadLocalTasks();} this.filesSyncPolling(); },
      filesPhase(phase) { return ({receiving_file:"待续传",staged:"待提交",queued:"等待执行",pending:"上传网盘",complete:"已完成",failed:"失败",sharing:"准备复制",shared:"等待复制",receiving:"云端复制中",cleanup:"复制已完成，清理分享",cleanup_failed:"复制完成，分享待核验",check:"待核验",planning:"准备文件",verifying:"核验目标", "removing-source":"移除来源",})[phase] || phase; },
      filesJobProgress(job) { return job.size ? Math.min(100, Math.floor((job.uploaded || 0) * 100 / job.size)) : (job.phase === "complete" ? 100 : 0); },
      filesShowUploads(folder = false) {
        this.filesResumeTarget = null;
        this.filesUploadDestination = {account:this.filesAccount, scope:this.filesScope, parent:this.filesCID, destination:this.filesCrumbs.map(x=>x.name).join(" / ")};
        this.filesFocusReturn = typeof document !== "undefined" ? document.activeElement : null;
        this.filesAddOpen = false;
        this.$refs?.[folder ? 'filesFolderInput' : 'filesFileInput']?.click();
      },
      filesResumeUpload(job) {
        if (this.filesUploading || this.filesTaskBusy) return;
        this.filesResumeTarget = {...job};
        this.$refs?.filesFileInput?.click();
      },
      filesCloseProperties() { this.filesProperties=null; if (this.$nextTick) this.$nextTick(()=>this.filesMenuTrigger?.focus()); },
      async filesLoadLocalTasks() {
        const jobs=responseOK(await this.requestJSON("/api/files/local-tasks"),"读取本机传输失败") || [], now=Date.now();
        this.filesLocalTasks=jobs.map(job=>{const previous=this.filesLocalSamples[job.id]; const speed=previous && now>previous.time && job.uploaded>=previous.bytes ? (job.uploaded-previous.bytes)*1000/(now-previous.time) : null; this.filesLocalSamples[job.id]={bytes:job.uploaded,time:now};return {...job,speed};});
      },
      async filesOpenLocal(download = false) {
        this.filesLocalTrigger=typeof document !== "undefined" ? document.activeElement : null;
        this.filesLocalDownload=download ? {account:this.filesAccount,scope:this.filesScope,parent:this.filesCID,ids:this.filesChosen.map(x=>x.file_id_text)} : null;
        this.filesLocalTaskID=null; this.filesLocalOpen=true; this.filesAddOpen=false;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-local-close')?.focus();
        await this.filesLoadLocal(this.filesLocalPath);
      },
      filesCloseLocal() { if (this.filesLocalSubmitting) return; this.filesLocalEpoch++; this.filesLocalBusy=false; this.filesLocalOpen=false; this.filesLocalDownload=null; if (this.$nextTick) this.$nextTick(()=>this.filesLocalTrigger?.focus()); },
      async filesLoadLocal(path = "") {
        if (this.filesLocalBusy) return;
        if (path !== this.filesLocalPath) this.filesActiveItem=null;
        this.filesLocalBusy=true;this.filesLocalError="";this.filesError="";if (this.filesSource === "local" && !this.filesLocalOpen) this.filesBusy=true;const epoch=++this.filesLocalEpoch;
        try {const data=responseOK(await this.requestJSON("/api/local/dirs?path="+encodeURIComponent(path)),"读取本机目录失败");if (epoch!==this.filesLocalEpoch) return;this.filesLocalPath=data.current || "";this.filesLocalInput=this.filesLocalPath;this.filesLocalParent=data.parent || "";this.filesLocalItems=data.items || [];this.filesLocalSelected=[];this.filesLocalTaskID=null;if (this.filesSource === "local" && !this.filesLocalOpen) { this.filesApplyLocalListing(); this.filesSaveSource(); if (this.$nextTick) await this.$nextTick(); const nav=this.$refs?.filesLocalBreadcrumb; if (nav) nav.scrollLeft=nav.scrollWidth; }}
        catch(error){if (epoch===this.filesLocalEpoch) {this.filesLocalError=error.message;if (this.filesSource === "local" && !this.filesLocalOpen) this.filesError=error.message;}}
        finally{if (epoch===this.filesLocalEpoch) {this.filesLocalBusy=false;if (this.filesSource === "local" && !this.filesLocalOpen) this.filesBusy=false;}}
      },
      async filesPickLocal() { await this.openDirPicker("filesLocal", "local", "选择本机映射目录", "", this.filesLocalPath); },
      async filesApplyLocal(path) { this.closeDirPicker(); await this.filesLoadLocal(path); },
      async filesPickLocalTarget(action = "copy") {
        if (this.filesLocalBusy || this.filesLocalSubmitting || this.filesBusy || this.filesSaving || this.dirPicker?.actionLoading || !this.filesLocalPath || !this.filesChosen.length) return;
        const target=action === "move" ? {account:"local",scope:"",path:this.filesLocalPath,parent:this.filesLocalPath,crumbs:[]} : this.filesLocalDestination;
        this.filesFocusReturn=typeof document !== "undefined" ? document.activeElement : null;
        this.dirPicker={...this.dirPicker,visible:true,scope:"files",type:"cloud",title:action === "move" ? "移动到" : "复制到",filesTargetAccounts:false,filesOrigin:"local",filesLocalAction:action,filesLocalJobID:taskID(),filesLocalRoot:this.filesLocalPath,filesLocalPaths:this.filesChosen.map(x=>x.name),filesLocalTarget:true,filesAccount:target.account,filesScope:target.scope,current:"",currentId:"",parent:"",parentId:"",items:[],loading:false,actionLoading:false,error:"",requestId:(this.dirPicker?.requestId || 0)+1,filesCrumbs:target.crumbs.map(x=>({...x})),filesOffset:0,filesTotal:0,filesReady:false};
        await this.filesLoadPicker(target.path,{cid:target.parent});
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-target-picker .modal-close')?.focus();
      },
      async filesChangeLocalTargetAccount(account) {
        const p=this.dirPicker;
        if ((!p.filesLocalTarget && !p.filesTargetAccounts) || p.actionLoading || (account !== "local" && !this.filesAccounts.some(a=>a.id===account))) return;
        p.requestId++;p.filesLocalTarget=true; p.filesAccount=account; p.filesScope=""; p.items=[]; p.current=""; p.currentId=""; p.filesReady=false;
        p.filesCrumbs=[{id:"0",name:this.filesAccounts.find(a=>a.id===account)?.name || "本机目录"}];
        await this.filesLoadPicker(account === "local" ? (p.filesLocalRoot || this.filesLocalPath) : "/",{cid:"0"});
      },
      async filesSubmitLocal() {
        if (this.filesLocalBusy || !this.filesLocalPath) return;
        const target=this.filesLocalDestination;
        const from=this.filesLocalDownload || {account:target.account,scope:target.scope,parent:target.parent};
        if (!this.filesLocalDownload && !this.filesLocalSelected.length) return;
        this.filesLocalBusy=true;this.filesLocalSubmitting=true;this.filesLocalError="";
        const id=this.filesLocalTaskID || taskID();this.filesLocalTaskID=id;
        try {
          if (!from.scope && !this.filesLocalDownload) {
            const data=responseOK(await this.requestJSON("/api/files/list?"+new URLSearchParams({account:from.account,cid:from.parent,limit:"1"})),"读取目标目录失败");
            from.scope=data.scope; if (!this.filesLocalTarget) this.filesScope=data.scope;
          }
          responseOK(await this.requestJSON("/api/files/local-tasks",{method:"POST",body:JSON.stringify({...from,id,root:this.filesLocalPath,direction:this.filesLocalDownload?"to-local":"to-cloud",paths:this.filesLocalDownload?[]:this.filesLocalSelected})}),"创建本机传输失败");
          this.filesLocalTaskID=null;this.filesLocalSelected=[];this.filesLocalBusy=false;this.filesLocalSubmitting=false;this.filesCloseLocal();await this.filesOpenQueue(from.account);
        }catch(error){this.filesLocalError=error.message;}finally{this.filesLocalBusy=false;this.filesLocalSubmitting=false;}
      },
      filesUploadTarget(job) {
        if (job.destination) return job.destination;
        const account=this.filesAccounts.find(a=>a.id===(job.account || this.filesUploadViewAccount))?.name || "网盘";
        if (String(job.parent) === "0") return account + " / 根目录";
        if ((job.account || this.filesUploadViewAccount) === this.filesAccount && String(job.parent) === String(this.filesCID)) return this.filesCrumbs.map(x=>x.name).join(" / ");
        return account + " / 目录 ID：" + job.parent;
      },
      filesTaskPercent(job) { return job.phase === "complete" || job.phase === "已完成" ? "100%" : (job.phase === "pending" || job.phase === "传送到服务" ? (job.progress || 0)+"%" : ""); },
      filesTaskSpeed(job) { return ["pending","传送到服务"].includes(job.phase) && Number.isFinite(job.speed) ? this.filesBytes(job.speed)+"/s" : ""; },
      async filesStartCrossCopy() {
        if (!this.filesChosen.length) return;
        await this.filesLoadAccounts(); this.filesCopyTarget = this.filesAccounts.find(a=>a.id!==this.filesAccount && a.copy)?.id || ""; this.filesCopyID = taskID();
        await this.filesOpenDialog("crosscopy");
      },
      async filesSubmitCrossCopy() {
        const d=this.filesDialog, target=this.filesAccounts.find(a=>a.id===this.filesCopyTarget);
        if (!target || target.id===this.filesAccount) throw Error("请选择不同的目标账号");
        responseOK(await this.requestJSON("/api/files/copies",{method:"POST",body:JSON.stringify({id:this.filesCopyID,account:this.filesAccount,scope:d.scope,target:target.id,target_scope:target.scope,parent:"0",ids:d.items.map(x=>x.file_id_text),name:d.items[0].name+(d.items.length>1?" 等 "+d.items.length+" 项":"")})}),"创建复制任务失败");
      },
      async filesOpenLocalCrumb(crumb) {
        if (this.filesSource !== "local" || this.filesBusy || this.filesSaving || this.filesLocalBusy || this.filesLocalSubmitting) return;
        if (!this.filesLocalCrumbs.some(c => c.id === crumb.id && c.path === crumb.path) || crumb.path === this.filesLocalPath) return;
        await this.filesNavigate({path:crumb.path});
      },
      async filesNavigate(item, index) {
        if (this.filesBusy || this.filesSaving) return;
        this.filesActiveItem=null;
        if (this.filesSource === "local") {this.filesPage=1;this.filesQuery="";this.filesSearch="";this.filesSelected=[];this.filesSelecting=false;await this.filesLoadLocal(item?.path ?? this.filesLocalParent);return;}
        this.filesLocations[this.filesCID] = { page: this.filesPage, query: this.filesQuery, search: this.filesSearch, order: this.filesOrder, asc: this.filesAsc, scroll: this.filesScroll() };
        if (Object.keys(this.filesLocations).length > 64) delete this.filesLocations[Object.keys(this.filesLocations)[0]];
        this.filesCrumbs = index == null ? [...this.filesCrumbs, {id: item.file_id_text, name: item.name}] : this.filesCrumbs.slice(0, index + 1);
        const saved = index == null ? null : this.filesLocations[this.filesCID];
        this.filesPage = saved?.page || 1; this.filesQuery = saved?.query || ""; this.filesSearch = saved?.search || "";
        if (saved) { this.filesOrder = saved.order; this.filesAsc = saved.asc; }
        this.filesItems = []; this.filesSelected = []; this.filesSelecting = false;
        await this.loadFiles();
        await this.filesRestoreScroll(saved?.scroll || 0);
      },
      filesScroll(value) {
        if (typeof document === "undefined") return 0;
        const el = this.$refs?.filesList || document.scrollingElement;
        if (value != null && el) el.scrollTop = value;
        return el?.scrollTop || 0;
      },
      async filesRestoreScroll(value) { if (this.$nextTick) await this.$nextTick(); this.filesScroll(value); },
      filesToggleSelection() { this.filesSelecting = !this.filesSelecting; this.filesSelected = []; this.filesAddOpen = false; },
      async filesOpenAdd() {
        this.filesFocusReturn = typeof document !== "undefined" ? document.activeElement : null;
        this.filesAddOpen = true;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-add-menu button')?.focus();
      },
      filesCloseAdd() { this.filesAddOpen = false; if (this.$nextTick) this.$nextTick(() => this.filesFocusReturn?.focus()); },
      async filesRowAction(item, event) {
        if (this.filesBusy || this.filesSaving) return;
        if (this.filesSelecting) {
          const id = item.file_id_text;
          this.filesSelected = this.filesSelected.includes(id) ? this.filesSelected.filter(value => value !== id) : [...this.filesSelected, id];
        } else if (item.type === "dir") await this.filesNavigate(item);
        else await this.filesOpenItemMenu(item, event);
      },
      async filesApplySearch() { if (this.filesBusy) return; this.filesQuery = this.filesSearch.trim(); this.filesPage = 1; await this.loadFiles(); },
      async filesChangeSort() { if (this.filesBusy) return; this.filesPage = 1; await this.loadFiles(); },
      async filesTurnPage(delta) { if (this.filesBusy) return; this.filesPage = Math.min(this.filesPages, Math.max(1, this.filesPage + delta)); await this.loadFiles(); },
      filesToggleAll() { this.filesSelected = this.filesAllSelected ? [] : this.filesItems.map(item => item.file_id_text); },
      filesCopy(action) {
        if (!this.filesChosen.length) return;
        this.filesClipboard = { action, source: this.filesCID, scope: this.filesScope, items: this.filesChosen.map(item => ({ ...item })) };
        this.filesSelected = [];
      },
      async filesChooseTarget(action) {
        if (this.filesSource === "local") return this.filesPickLocalTarget(action);
        if (this.filesBusy || this.filesSaving || this.dirPicker?.actionLoading) return;
        this.filesCopy(action);
        if (!this.filesClipboard) return;
        this.filesSelected = this.filesClipboard.items.map(x => x.file_id_text);
        this.filesFocusReturn = typeof document !== "undefined" ? document.activeElement : null;
        this.dirPicker = { ...this.dirPicker, visible: true, scope: "files", type: "cloud", filesAccount:this.filesAccount,filesLocalTarget:false,filesTargetAccounts:true,filesOrigin:"cloud",filesSourceAccount:this.filesAccount,filesSourceScope:this.filesScope,filesSourceParent:this.filesCID,filesLocalAction:action,filesLocalJobID:taskID(), title: action === "copy" ? "复制到" : "移动到", current: "", currentId: "", items: [], loading: false, error: "", requestId: (this.dirPicker?.requestId || 0) + 1, filesCrumbs: this.filesCrumbs.map(x => ({...x})), filesScope: this.filesScope, filesOffset: 0, filesTotal: 0 };
        const path = "/" + this.filesCrumbs.slice(1).map(x => x.name).join("/");
        if (!this.filesQuery && this.filesPage === 1) this.filesApplyPickerPage(path, this.filesCrumbs, {items: this.filesItems, total: this.filesTotal}, false);
        else await this.filesLoadPicker(path, {cid: this.filesCID});
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-target-picker .modal-close')?.focus();
      },
      async filesOpenPickerCrumb(crumb) {
        const p=this.dirPicker;
        if(p.loading || p.actionLoading || !this.filesPickerCrumbs.some(c=>c.id===crumb.id && c.path===crumb.path)) return;
        await this.filesLoadPicker(crumb.path,{cid:crumb.id});
      },
      filesApplyPickerPage(path, crumbs, data, append) {
        const p = this.dirPicker;
        const items = (data.items || []).filter(x => x.type === "dir").map(x => ({id_text: x.file_id_text, name: x.name, path: (path === "/" ? "" : path) + "/" + x.name, is_dir: true, parent_id_text: x.parent_id_text}));
        p.current = path; p.currentId = crumbs[crumbs.length - 1].id; p.parentId = crumbs.length > 1 ? crumbs[crumbs.length - 2].id : "";
        p.parent = crumbs.length > 1 ? ("/" + crumbs.slice(1, -1).map(x => x.name).join("/")) : "";
        p.filesCrumbs = crumbs; p.items = append ? [...p.items, ...items] : items;
        p.filesOffset = (append ? p.filesOffset : 0) + (data.items || []).length; p.filesTotal = data.total || 0;
        p.filesReady = true;
      },
      async filesLoadPicker(path, options = {}) {
        const p = this.dirPicker, clip = this.filesClipboard;
        if (p.actionLoading) return;
        if (p.filesLocalTarget && p.filesAccount === "local") {
          const request=++p.requestId;p.loading=true;p.filesReady=false;p.error="";
          try {
            const data=responseOK(await this.requestJSON("/api/local/dirs?path="+encodeURIComponent(path || "")),"读取本机目录失败");
            if (!p.visible || request !== p.requestId) return;
            p.current=data.current || "";p.currentId=p.current;p.parent=data.parent || "";p.parentId=p.parent;
            p.filesCrumbs=[];p.items=(data.items || []).filter(x=>x.is_dir).map(x=>({...x,id_text:x.path}));p.filesOffset=p.items.length;p.filesTotal=p.items.length;p.filesReady=true;
          } catch(error) {if(p.visible && request===p.requestId)p.error=error.message;}
          finally {if(request===p.requestId)p.loading=false;}
          return;
        }
        if (!p.filesLocalTarget && (!clip || p.filesScope !== this.filesScope || clip.scope !== this.filesScope)) { p.error = "账号已变化，请重新进入文件浏览"; return; }
        let crumbs = options.crumbs || p.filesCrumbs || root();
        const index = options.cid == null ? -1 : crumbs.findIndex(x => x.id === String(options.cid));
        if (path === "/") crumbs = [{id:"0",name:p.filesLocalTarget ? (this.filesAccounts.find(a=>a.id===p.filesAccount)?.name || "网盘") : this.filesCrumbs[0].name}];
        else if (index >= 0) crumbs = crumbs.slice(0, index + 1);
        else if (options.cid) crumbs = [...crumbs, {id: String(options.cid), name: path.split("/").pop()}];
        const cid = crumbs[crumbs.length - 1].id;
        if ((!p.filesLocalTarget || (p.filesOrigin === "cloud" && p.filesAccount === p.filesSourceAccount)) && clip.items.some(x => x.type === "dir" && crumbs.some(c => c.id === x.file_id_text))) { p.error = "目标目录位于所选目录内"; return; }
        const id = ++p.requestId; p.loading = true; p.error = ""; p.filesReady = false;
        const query = new URLSearchParams({cid, offset: String(options.append ? p.filesOffset : 0), limit: "100", order: "file_name", asc: "true", scope: p.filesLocalTarget ? p.filesScope : clip.scope, account: p.filesLocalTarget ? p.filesAccount : this.filesAccount});
        if (options.force) query.set("refresh", "1");
        try {
          const data = responseOK(await this.requestJSON("/api/files/list?" + query), "读取目录失败");
          if (!p.visible || id !== p.requestId) return;
          if (p.filesLocalTarget) { if (p.filesScope && data.scope !== p.filesScope) throw Error("账号已变化，请重新选择目标目录"); p.filesScope=data.scope; }
          else if (data.scope !== clip.scope) throw Error("账号已变化，请重新进入文件浏览");
          this.filesApplyPickerPage(path, crumbs, data, !!options.append);
        } catch (error) { if (p.visible && id === p.requestId) p.error = error.message; }
        finally { if (id === p.requestId) p.loading = false; }
      },
      filesTargetBlocked(item) {
        if (this.dirPicker.filesLocalTarget) {
          const p=this.dirPicker;
          if (!p.filesReady || p.loading || p.actionLoading || p.error) return true;
          if (p.filesAccount === "local") {
            if (p.filesOrigin === "cloud") return !(item?.path || p.current);
            const normalize=value=>{let text=String(value).replace(/\\/g,"/");if(text.length>1 && !/^[A-Za-z]:\/$/.test(text))text=text.replace(/\/$/,"");return /^[A-Za-z]:/.test(text)?text.toLocaleLowerCase():text;};
            const path=normalize(item?.path || p.current || ""),source=normalize(p.filesLocalRoot);
            return !path || path===source || p.filesLocalPaths.some(name=>path===source+(source.endsWith("/")?"":"/")+normalize(name) || path.startsWith(source+(source.endsWith("/")?"":"/")+normalize(name)+"/"));
          }
          if (p.filesOrigin === "cloud" && p.filesAccount === p.filesSourceAccount) {
            const clip=this.filesClipboard,id=String(item?.id_text || item?.id || p.currentId);
            return !p.filesScope || !clip || id===clip.source || clip.items.some(x=>x.type==="dir" && (x.file_id_text===id || p.filesCrumbs.some(c=>c.id===x.file_id_text)));
          }
          return !p.filesScope;
        }
        const clip = this.filesClipboard;
        if (!clip) return true;
        const id = String(item?.id_text || item?.id || this.dirPicker.currentId);
        return this.dirPicker.filesReady === false || this.dirPicker.loading || this.dirPicker.actionLoading || id === clip.source || clip.items.some(x => x.type === "dir" && x.file_id_text === id);
      },
      async filesOpenRecent(recent) {
        if (this.filesTargetBlocked(recent)) return;
        if (this.filesClipboard.items.some(x => x.type === "dir" && recent.crumbs.some(c => c.id === x.file_id_text))) { this.dirPicker.error = "目标目录位于所选目录内"; return; }
        await this.filesLoadPicker(recent.path, {cid: recent.id_text, crumbs: recent.crumbs.map(x => ({...x}))});
      },
      filesPickerKey(event) {
        if (event.key !== "Escape") this.filesDialogKey(event);
      },
      async filesUseTarget(path, item) {
        const p = this.dirPicker, clip = this.filesClipboard;
        if (p.filesLocalTarget) {
          if (this.filesTargetBlocked(item)) return;
          p.actionLoading=true;p.error="";
          try {
            if (p.filesOrigin === "cloud") {
              const parent=String(item?.id_text || item?.id || p.currentId),move=p.filesLocalAction === "move";
              if (!clip || clip.scope !== p.filesSourceScope || this.filesAccount !== p.filesSourceAccount || this.filesScope !== p.filesSourceScope) throw Error("来源账号已变化，请重新选择");
              if (p.filesAccount === "local") {
                responseOK(await this.requestJSON("/api/files/local-tasks",{method:"POST",body:JSON.stringify({id:p.filesLocalJobID,direction:"to-local",move,root:path,ids:clip.items.map(x=>x.file_id_text),account:p.filesSourceAccount,scope:p.filesSourceScope,parent:p.filesSourceParent})}),"创建本机传输失败");
              } else if (p.filesAccount !== p.filesSourceAccount) {
                responseOK(await this.requestJSON("/api/files/copies",{method:"POST",body:JSON.stringify({id:p.filesLocalJobID,action:p.filesLocalAction,account:p.filesSourceAccount,scope:p.filesSourceScope,target:p.filesAccount,target_scope:p.filesScope,parent,source:p.filesSourceParent,ids:clip.items.map(x=>x.file_id_text),name:clip.items[0].name+(clip.items.length>1?" 等 "+clip.items.length+" 项":"")})}),"创建跨盘任务失败");
              } else {
                responseOK(await this.requestJSON("/api/files/action",{method:"POST",body:JSON.stringify({action:p.filesLocalAction,ids:clip.items.map(x=>x.file_id_text),parent,source:p.filesSourceParent,name:"",scope:p.filesSourceScope,account:p.filesSourceAccount})}),"操作失败");
                if(move){const ids=new Set(clip.items.map(x=>x.file_id_text));this.filesItems=this.filesItems.filter(x=>!ids.has(x.file_id_text));this.filesTotal=Math.max(0,this.filesTotal-ids.size);}
              }
              this.filesClipboard=null;
            } else if (p.filesAccount === "local") {
              responseOK(await this.requestJSON("/api/files/local-action",{method:"POST",body:JSON.stringify({id:p.filesLocalJobID,action:p.filesLocalAction,root:p.filesLocalRoot,paths:p.filesLocalPaths,target:path})}),"创建本机任务失败");
            } else {
              responseOK(await this.requestJSON("/api/files/local-tasks",{method:"POST",body:JSON.stringify({id:p.filesLocalJobID,direction:"to-cloud",move:p.filesLocalAction === "move",root:p.filesLocalRoot,paths:p.filesLocalPaths,account:p.filesAccount,scope:p.filesScope,parent:String(item?.id_text || item?.id || p.currentId)})}),"创建复制任务失败");
            }
            const account=p.filesAccount;p.actionLoading=false;this.filesSelected=[];this.closeDirPicker();await this.filesOpenQueue(p.filesOrigin === "cloud" ? p.filesSourceAccount : (account === "local" ? this.filesAccount : account));
          } catch(error) {p.error=error.message;}
          finally {p.actionLoading=false;}
          return;
        }
        if (!clip || this.filesTargetBlocked(item)) return;
        const parent = String(item?.id_text || item?.id || p.currentId);
        if (clip.scope !== this.filesScope || p.filesScope !== this.filesScope) { p.error = "账号已变化，请重新进入文件浏览"; return; }
        p.actionLoading = true; p.error = "";
        const scroll = this.filesScroll();
        try {
          responseOK(await this.requestJSON("/api/files/action", {method: "POST", body: JSON.stringify({action: clip.action, ids: clip.items.map(x => x.file_id_text), parent, source: clip.source, name: "", scope: clip.scope, account: this.filesAccount})}), "操作失败");
          this.filesRecent = [{id_text: parent, path, name: path === "/" ? "主号网盘" : path.split("/").pop(), crumbs: [...p.filesCrumbs, ...(item && parent !== p.currentId ? [{id: parent, name: item.name}] : [])]}, ...this.filesRecent.filter(x => x.id_text !== parent)].slice(0, 5);
          this.filesClipboard = null; this.filesSelected = []; this.filesSelecting = false;
          p.actionLoading = false; this.closeDirPicker();
          if (clip.action === "move") {
            const ids = new Set(clip.items.map(x => x.file_id_text));
            this.filesItems = this.filesItems.filter(x => !ids.has(x.file_id_text)); this.filesTotal = Math.max(0, this.filesTotal - ids.size);
            if (!this.filesItems.length && this.filesPage > 1) { this.filesPage--; await this.loadFiles(true); }
          }
          if (this.showNotice) this.showNotice(clip.action === "copy" ? "复制完成" : "移动完成", "success");
          await this.filesRestoreScroll(scroll);
        } catch (error) { p.error = error.message; }
        finally { p.actionLoading = false; }
      },
      async filesOpenDialog(action, target) {
        if (this.filesSaving || (this.filesSource === "local" && !this.filesLocalPath && ["mkdir","rename","delete"].includes(action))) return;
        let items = this.filesChosen.map(item => ({...item}));
        if (action === "copy" || action === "move") {
          const clip = this.filesClipboard;
          if (!clip || clip.scope !== this.filesScope) return;
          if (clip.items.some(item => this.filesCrumbs.some(crumb => crumb.id === item.file_id_text))) { this.filesError = "目标目录位于所选目录内"; return; }
          items = clip.items;
        }
        this.filesDialog = { local:this.filesSource === "local",localRoot:this.filesLocalPath,localID:taskID(),action, items, target, parent: this.filesCID, scope: this.filesScope, source: this.filesClipboard?.source || this.filesCID };
        this.filesName = action === "rename" ? (items[0]?.name || "") : "";
        this.filesDialogError = ""; this.filesFocusReturn = typeof document !== "undefined" ? document.activeElement : null;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-dialog input, .files-dialog .files-cancel')?.focus();
      },
      filesCloseDialog() {
        if (this.filesSaving) return;
        this.filesDialog = null;
        if (this.$nextTick) this.$nextTick(() => this.filesFocusReturn?.focus());
      },
      filesDialogKey(event) {
        if (event.key === "Escape") { event.preventDefault(); if (this.filesDialog) this.filesCloseDialog(); else if (this.filesItemMenu) this.filesCloseItemMenu(); else if (this.filesAddOpen) this.filesCloseAdd(); else if (this.filesProperties) this.filesCloseProperties(); else if (this.filesLocalOpen) this.filesCloseLocal(); else if (this.filesQueueOpen) this.filesCloseQueue(); return; }
        if (event.key !== "Tab") return;
        const controls = [...event.currentTarget.querySelectorAll('button:not(:disabled), input:not(:disabled), select:not(:disabled), [tabindex="0"]')].filter(el => el.getClientRects().length);
        const first = controls[0], last = controls[controls.length - 1];
        if (!first) { event.preventDefault(); return; }
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
      },
      async filesOpenItemMenu(item, event) {
        if (this.filesBusy || this.filesSaving || (item.local && !this.filesLocalPath)) return;
        this.filesActiveItem = item.file_id_text;
        this.filesItemMenu = {...item}; 
        const anchor = event?.currentTarget?.getBoundingClientRect?.();
        this.filesMenuPosition = window.matchMedia?.('(min-width: 861px)').matches ? { x: event?.clientX || anchor?.left || Math.max(8, (window.innerWidth-180)/2), y: event?.clientY || anchor?.bottom || 100 } : null;
        this.filesMenuTrigger = typeof document !== "undefined" ? document.activeElement : null;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") {
          const menu = document.querySelector('.files-item-menu');
          if (menu && this.filesMenuPosition) {
            const rect = menu.getBoundingClientRect();
            this.filesMenuPosition = { x: Math.max(8, Math.min(this.filesMenuPosition.x, window.innerWidth - rect.width - 8)), y: Math.max(8, Math.min(this.filesMenuPosition.y, window.innerHeight - rect.height - 8)), fitted: true };
          }
          menu?.querySelector(this.filesMenuPosition ? '.files-item-actions button:not(:disabled)' : '.files-item-menu-title')?.focus();
        }
      },
      filesCloseItemMenu(restoreFocus = true) {
        this.filesItemMenu = null;  this.filesMenuPosition = null;
        if (restoreFocus && this.$nextTick) this.$nextTick(() => this.filesMenuTrigger?.focus());
      },
      async filesItemAction(action) {
        const item = this.filesItemMenu; if (!item || this.filesSaving) return;
        if (action === "crosscopy") { this.filesSelected=[item.file_id_text]; this.filesCloseItemMenu(false); await this.filesStartCrossCopy(); return; }
        if (action === "details") { this.filesCloseItemMenu(false); this.filesProperties={...item}; if (this.$nextTick) this.$nextTick(()=>document.querySelector('.files-properties-close')?.focus()); return; }
        if (action === "localcopy") { this.filesSelected=[item.file_id_text]; this.filesCloseItemMenu(false); await this.filesOpenLocal(true); return; }
        const trigger = this.filesMenuTrigger;
        this.filesCloseItemMenu(false);
        if (action === "download") { this.filesDownload(item); if (this.$nextTick) this.$nextTick(() => trigger?.focus()); return; }
        if (action === "open") { await this.filesNavigate(item); return; }
        this.filesSelected = [item.file_id_text];
        if (action === "copy" || action === "move") { await this.filesChooseTarget(action); this.filesFocusReturn = trigger; return; }
        await this.filesOpenDialog(action); this.filesFocusReturn = trigger;
      },
      async filesConfirm() {
        if (!this.filesDialog || this.filesSaving) return;
        const dialog = this.filesDialog;
        this.filesDialogError = "";
        if (["mkdir", "rename"].includes(dialog.action)) {
          const name = this.filesName.trim();
          if (!name || name.length > 255 || /[\\/]/.test(name)) {
            this.filesDialogError = !name ? "名称不能为空" : name.length > 255 ? "名称不能超过 255 个字符" : "名称不能包含路径分隔符";
            return;
          }
        }
        this.filesSaving = true;
        try {
          if (dialog.local && ["mkdir","rename","delete"].includes(dialog.action)) {
            responseOK(await this.requestJSON("/api/files/local-action",{method:"POST",body:JSON.stringify({id:dialog.localID,action:dialog.action,root:dialog.localRoot,paths:dialog.items.map(x=>x.name),name:this.filesName.trim()})}),"本机操作失败");
          } else if (dialog.action === "crosscopy") {
            await this.filesSubmitCrossCopy();
          } else if (dialog.action === "retry" || dialog.action === "discard") {
            await this.filesCommitUpload(dialog.target.id, dialog.action === "discard" ? "discard" : "commit", dialog.target.account || this.filesUploadViewAccount);
            await this.filesLoadStaged();
          } else {
            const body = { action: dialog.action, ids: dialog.items.map(item => item.file_id_text), parent: dialog.parent, source: (dialog.action === "copy" || dialog.action === "move") ? dialog.source : dialog.parent, name: this.filesName.trim(), scope: dialog.scope, account: this.filesAccount };
            responseOK(await this.requestJSON("/api/files/action", { method: "POST", body: JSON.stringify(body) }), "操作失败");
            if (dialog.action === "copy" || dialog.action === "move") this.filesClipboard = null;
          }
          const scroll = this.filesScroll();
          this.filesSaving = false; this.filesCloseDialog();
          if (dialog.local && ["mkdir","rename","delete"].includes(dialog.action)) { await this.loadFiles(true); } else if (dialog.action === "rename") {
            const id = dialog.items[0].file_id_text; this.filesItems = this.filesItems.map(x => x.file_id_text === id ? {...x, name: this.filesName.trim()} : x);
          } else if (dialog.action === "delete") {
            const ids = new Set(dialog.items.map(x => x.file_id_text)); this.filesItems = this.filesItems.filter(x => !ids.has(x.file_id_text)); this.filesTotal = Math.max(0, this.filesTotal - ids.size);
            if (!this.filesItems.length && this.filesPage > 1) { this.filesPage--; await this.loadFiles(true); }
          } else if (!["crosscopy", "retry", "discard"].includes(dialog.action)) await this.loadFiles(true);
          this.filesSelected = []; this.filesSelecting = false;
          if (this.showNotice) this.showNotice(dialog.action === "crosscopy" ? "后台复制任务已创建" : "操作完成", "success");
          await this.filesRestoreScroll(scroll);
        } catch (error) { this.filesDialogError = error.message; }
        finally { this.filesSaving = false; }
      },
      filesBytes(value) {
        if (!value) return "0 B";
        const units = ["B", "KiB", "MiB", "GiB", "TiB"]; let i = 0;
        while (value >= 1024 && i < units.length - 1) { value /= 1024; i++; }
        return (i ? value.toFixed(1) : value) + " " + units[i];
      },
      filesDate(value) { return value ? new Date(value * 1000).toLocaleString("zh-CN", {hour12:false}) : "—"; },
      filesDownload(item) { if (item.local) {window.open("/api/files/local-action?"+new URLSearchParams({root:this.filesLocalPath,name:item.name}),"_blank","noopener");return;} if (item.pickcode) window.open("/api/files/download?pickcode=" + encodeURIComponent(item.pickcode) + "&scope=" + encodeURIComponent(this.filesScope) + "&account=" + encodeURIComponent(this.filesAccount), "_blank", "noopener"); },
      filesWatchUpload() {
        return this.filesSource !== "local" && this.filesUploadViewAccount === this.filesAccount && (this.filesUploadDirty[this.filesAccount+":"+this.filesCID] || this.filesStaged.some(job=>(job.account || this.filesUploadViewAccount)===this.filesAccount && String(job.parent)===String(this.filesCID) && ["queued","pending"].includes(job.phase)));
      },
      async filesRefreshUploads() {
        const key=this.filesAccount+":"+this.filesCID;
        if (this.filesSource === "local" || !this.filesUploadDirty[key] || this.activeNav !== "files" || this.filesBusy || this.filesSaving || this.filesUploading || this.filesSelecting || this.filesSelected.length || this.dirPicker?.visible) return;
        if (this.filesUploadViewAccount === this.filesAccount && this.filesStaged.some(job=>(job.account || this.filesUploadViewAccount)===this.filesAccount && String(job.parent)===String(this.filesCID) && ["queued","pending"].includes(job.phase))) return;
        const scroll=this.filesScroll();
        await this.loadFiles(true);
        if (!this.filesError) delete this.filesUploadDirty[key];
        await this.filesRestoreScroll(scroll);
      },
      async filesLoadStaged() {
        if(this.filesQueueOpen) {await this.filesLoadTransfers();return;}
        const account = this.filesUploadViewAccount;
        try {
          const data = responseOK(await this.requestJSON("/api/files/uploads?account=" + encodeURIComponent(account)), "读取上传暂存失败");
          if (account !== this.filesUploadViewAccount) return;
          const now = Date.now(), samples = {}, previous=new Map(this.filesStaged.map(job=>[job.id,job]));
          this.filesStaged = (Array.isArray(data) ? data : []).map(job => {
            const before=previous.get(job.id);
            if (job.phase === "complete" && (before ? before.phase !== "complete" : this.filesUploadQueue.some(local=>local.id===job.id && local.account===account))) this.filesUploadDirty[account+":"+job.parent]=true;
            const key = account+":"+job.id, prev = this.filesUploadSamples[key], bytes = job.uploaded || 0;
            samples[key] = {bytes, time:now};
            return {...job, destination: this.filesUploadQueue.find(local=>local.id===job.id && local.account===account)?.destination, speed:job.phase === "pending" && prev && now > prev.time && bytes >= prev.bytes ? (bytes-prev.bytes)*1000/(now-prev.time) : null};
          });
          this.filesUploadSamples = samples;
          await this.filesRefreshUploads();
        }
        catch (error) { this.filesError = error.message; }
      },
      async filesOpenQueue(account) {
        this.filesQueueTrigger = typeof document !== "undefined" ? document.activeElement : null;
        this.filesUploadViewAccount = typeof account === "string" ? account : this.filesAccount; this.filesAddOpen = false;  this.filesQueueOpen = true; this.filesTaskError=""; this.filesTaskConfirm=null;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-transfer-dialog .files-transfer-close')?.focus();
        try { await this.initFileUploads(); } catch (error) { this.filesTaskError=error.message; }
      },
      async filesCloseQueue() { this.filesQueueOpen = false; this.filesSyncPolling(); if (this.$nextTick) this.$nextTick(()=>this.filesQueueTrigger?.focus()); },
      async filesQueueFiles(event) {
        const files = [...(event.target.files || [])];
        const resume = this.filesResumeTarget; this.filesResumeTarget = null;
        let dest = this.filesUploadDestination || {account:this.filesAccount,parent:this.filesCID,scope:this.filesScope};
        if (resume && files.length) {
          try {
            if (files.length !== 1 || files[0].name !== resume.name || files[0].size !== resume.size) throw Error("请选择原文件继续传送");
            const saved = responseOK(await this.requestJSON("/api/files/upload/chunks?" + new URLSearchParams({id:resume.id,account:resume.account || "main"})), "读取续传位置失败");
            dest = {...saved, account:resume.account || "main", upload_id:resume.id};
          } catch (error) { this.filesTaskError = error.message; event.target.value = ""; return; }
        }
        if (!files.length || !dest.scope) return;
        this.filesUploadViewAccount = dest.account; this.filesQueueOpen = true;  this.filesAddOpen = false; this.filesSyncPolling();
        this.filesQueueTrigger = this.filesFocusReturn;
        if (this.$nextTick) await this.$nextTick();
        if (typeof document !== "undefined") document.querySelector('.files-transfer-dialog .files-transfer-close')?.focus();
        const batch = taskID();
        for (const file of files) {
          if (this.filesUploadQueue.length >= 3000) { this.filesError = "上传队列最多 3000 项"; break; }
          this.filesUploadQueue.push({ file, name: file.name, parent: dest.parent, destination:dest.destination, scope: dest.scope, account: dest.account, batch:dest.batch || batch, upload_id:dest.upload_id, relative: resume ? dest.relative || "" : file.webkitRelativePath || "", phase:"等待上传", progress: 0, size: file.size });
        }
        try { await this.filesRunQueue(); } finally { event.target.value = ""; }
      },
      filesStageUpload(job) {
        let sample = {time:Date.now(), bytes:0};
        return window.FlowpanFileUploads.stage({file:job.file, target:{account:job.account, scope:job.scope, parent:job.parent, relative:job.relative || "", batch:job.batch, upload_id:job.upload_id || job.id}, request:(...args)=>this.requestJSON(...args), onReceipt:receipt=>{job.id=receipt.id; sample={time:Date.now(),bytes:receipt.offset};}, onProgress:bytes=>{
          const now=Date.now();job.sent=bytes;job.progress=job.size ? Math.min(100,Math.floor(bytes*100/job.size)) : 100;
          if(now>sample.time && bytes>=sample.bytes) job.speed=(bytes-sample.bytes)*1000/(now-sample.time);
          sample={time:now,bytes};
        }});
      },
      async filesCommitUpload(id, action = "commit", account = this.filesUploadViewAccount) {
        return responseOK(await this.requestJSON("/api/files/upload?account=" + encodeURIComponent(account), { method: "POST", body: JSON.stringify({id, action}) }), "上传失败");
      },
      async filesRunQueue() {
        if (this.filesUploading) return;
        this.filesUploading = true;
        try {
          for (const job of this.filesUploadQueue) {
            if (job.phase !== "等待上传") continue;
            
            try {
              job.phase = "传送到服务"; const staged = await this.filesStageUpload(job); job.id = staged.id; job.received = true;
              job.phase = "提交后台"; await this.filesCommitUpload(job.id, "commit", job.account); job.phase = "后台执行";
            } catch (error) { job.phase = "未完成"; job.error = error.message; break; }
            finally { if(job.received) job.file = null; }
          }
        } finally {
          this.filesUploading = false; await this.filesLoadStaged();
          this.filesSyncPolling();
        }
      },
      filesClearQueue() { if (!this.filesUploading) this.filesUploadQueue = this.filesUploadQueue.filter(job => job.phase === "等待上传" || job.phase === "传送到服务"); },
    },
    sectionTemplate: `
      <section v-if="activeNav === 'files'" class="files-panel" :class="{ 'files-selecting': filesSelecting, 'files-has-selection': filesSelected.length > 0 }">
        <template v-if="activeNav === 'files'">
        <input ref="filesFileInput" class="files-native-input" type="file" multiple @change="filesQueueFiles"><input ref="filesFolderInput" class="files-native-input" type="file" webkitdirectory directory multiple @change="filesQueueFiles">
        <div class="files-toolbar">
          <div class="files-mobile-toolbar"><button class="button ghost" :aria-expanded="filesSearchOpen" @click="filesSearchOpen = !filesSearchOpen">搜索</button><button class="button ghost" :disabled="filesBusy || filesSaving" @click="filesToggleSelection">{{ filesSelecting ? '完成' : '选择' }}</button><button class="button ghost" @click="filesOpenQueue">任务<span v-if="filesTaskCount" class="files-task-count">{{ filesTaskCount }}</span></button><button class="button ghost" :disabled="filesBusy || filesSaving" aria-label="添加文件或文件夹" @click="filesOpenAdd">＋</button><button class="button ghost" :disabled="filesBusy" aria-label="刷新文件列表" @click="loadFiles(true)">刷新</button></div>
          <form novalidate class="files-search" :class="{ 'files-search-open': filesSearchOpen || filesQuery }" @submit.prevent="filesApplySearch"><input class="input" v-model="filesSearch" :disabled="filesBusy" type="search" aria-label="搜索当前目录" placeholder="搜索当前目录" maxlength="200"><button class="button ghost" :disabled="filesBusy" type="submit">搜索</button></form>
          <div class="files-controls files-desktop-controls"><button class="button ghost" :disabled="filesBusy || filesSaving || (filesSource === 'local' && !filesLocalPath)" @click="filesOpenDialog('mkdir')">新建文件夹</button><button class="button ghost" :disabled="filesBusy || filesSaving || !filesScope" v-if="filesSource !== 'local'" @click="filesShowUploads(false)">上传</button><button class="button ghost" :disabled="filesBusy || filesSaving || !filesScope" v-if="filesSource !== 'local'" @click="filesShowUploads(true)">上传文件夹</button><button class="button ghost" @click="filesOpenQueue">传输任务<span v-if="filesTaskCount" class="files-task-count">{{ filesTaskCount }}</span></button><button class="button ghost" :disabled="filesBusy" @click="loadFiles(true)">{{ filesBusy ? '读取中' : '刷新' }}</button></div>
        </div>
        <div class="files-path-row" :class="{ 'files-local-path-row': filesSource === 'local' }"><div class="files-account-bar" title="切换浏览来源"><select class="select" :value="filesSource === 'local' ? 'local' : filesAccount" :disabled="filesSaving || filesLocalSubmitting" aria-label="浏览来源" @change="filesSwitchSource($event.target.value)"><option value="local">本机目录</option><option v-for="account in filesAccounts" :key="account.id" :value="account.id">{{ account.name }}</option></select></div><nav v-if="filesSource === 'local'" ref="filesLocalBreadcrumb" class="files-breadcrumb files-local-breadcrumb" aria-label="本机目录路径"><template v-for="(crumb, index) in filesLocalCrumbs" :key="crumb.id"><span v-if="index" aria-hidden="true">/</span><button type="button" :class="{ 'files-crumb-home': index === 0 }" :disabled="filesBusy || filesSaving || filesLocalSubmitting" :aria-label="crumb.name" :title="crumb.path || crumb.name" :aria-current="index === filesLocalCrumbs.length - 1 ? 'page' : null" @click="filesOpenLocalCrumb(crumb)"><svg v-if="index === 0" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" aria-hidden="true"><path d="m3 10 9-7 9 7v10H3z M9 20v-8h6v8"/></svg><template v-else>{{ crumb.name }}</template></button></template></nav><nav v-else class="files-breadcrumb" aria-label="目录路径"><template v-for="(crumb, index) in filesCrumbs" :key="index"><span v-if="index" aria-hidden="true">/</span><button type="button" :disabled="filesBusy || filesSaving" :aria-current="index === filesCrumbs.length - 1 ? 'page' : null" @click="filesNavigate(null, index)">{{ crumb.name }}</button></template></nav><div class="files-sort"><select class="select" v-model="filesOrder" :disabled="filesBusy || !!filesQuery" aria-label="排序" @change="filesChangeSort"><option value="file_name">名称</option><option value="file_size">大小</option><option value="user_utime">修改时间</option></select><button class="button ghost" :disabled="filesBusy || !!filesQuery" @click="filesAsc = !filesAsc; filesChangeSort()">{{ filesAsc ? '升序' : '降序' }}</button></div></div>
        <div v-if="filesError" class="message error" role="alert">{{ filesError }}</div>
        <div v-if="filesClipboard && !dirPicker.visible" class="files-clipboard"><span>{{ filesClipboard.action === 'copy' ? '待复制' : '待移动' }} {{ filesClipboard.items.length }} 项，进入目标目录后粘贴</span><button class="button ghost" :disabled="filesBusy || filesSaving || filesClipboard.source === filesCID" @click="filesOpenDialog(filesClipboard.action)">粘贴到这里</button><button class="button ghost" @click="filesClipboard = null">取消</button></div>
        <div class="files-selection"><label><input type="checkbox" :checked="filesAllSelected" :disabled="filesBusy || !filesItems.length || (filesSource === 'local' && !filesLocalPath)" @change="filesToggleAll">本页</label><span>已选 {{ filesSelected.length }} 项</span><button class="button ghost" :disabled="filesChosen.length !== 1 || filesBusy" @click="filesOpenDialog('rename')">改名</button><button class="button ghost" :disabled="!filesChosen.length || filesBusy" @click="filesChooseTarget('copy')">复制</button><button class="button ghost" :disabled="!filesChosen.length || filesBusy" @click="filesChooseTarget('move')">移动</button><button class="button ghost danger" :disabled="!filesChosen.length || filesBusy" @click="filesOpenDialog('delete')">删除</button></div>
        <div class="files-list" ref="filesList" :key="JSON.stringify([filesSource, filesAccount, filesCID, filesLocalPath, filesPage, filesQuery, filesOrder, filesAsc])" tabindex="0" role="region" aria-label="文件列表" :aria-busy="filesBusy"><div class="files-list-head"><span>名称</span><span>大小</span><span>修改时间</span><span>操作</span></div>
          <div v-for="item in filesItems" :key="item.file_id_text" class="files-row" :class="{ selected: filesSelected.includes(item.file_id_text), 'is-context-active': filesActiveItem === item.file_id_text }" :aria-current="filesActiveItem === item.file_id_text ? 'true' : null" role="button" :tabindex="filesBusy ? -1 : 0" :aria-label="item.name" @click="filesRowAction(item, $event)" @contextmenu.prevent.stop="filesOpenItemMenu(item, $event)" @keydown.enter.self.prevent="filesRowAction(item, $event)" @keydown.space.self.prevent="filesRowAction(item, $event)"><label class="files-check" @click.stop><input v-model="filesSelected" type="checkbox" :value="item.file_id_text" :disabled="filesBusy || (item.local && !filesLocalPath)" :aria-label="'选择 ' + item.name"></label><span class="files-kind" :class="{ folder: item.type === 'dir' }" aria-hidden="true"></span><div class="files-name"><button v-if="item.type === 'dir'" :disabled="filesBusy" @click.stop="filesRowAction(item, $event)" :title="item.name">{{ item.name }}</button><span v-else :title="item.name">{{ item.name }}</span><small v-if="filesQuery && item.path">{{ item.path }}</small></div><span class="files-size">{{ item.type === 'dir' ? '文件夹' : filesBytes(item.size) }}</span><time class="files-time">{{ filesDate(item.modify_time) }}</time><button class="button ghost files-download files-more" :disabled="filesBusy || filesSaving || (item.local && !filesLocalPath)" :aria-label="'功能：' + item.name" @click.stop="filesOpenItemMenu(item, $event)"><span aria-hidden="true">•••</span></button></div>
          <div v-if="!filesItems.length" class="files-empty">{{ filesBusy ? '正在读取…' : (filesLoaded ? (filesQuery ? '没有搜索结果' : '目录为空') : '待读取') }}</div>
        </div>
        <footer class="files-pagination"><span>共 {{ filesTotal }} 项<span v-if="filesQuery"> · 搜索结果</span></span><div><button class="button ghost" :disabled="filesBusy || filesPage <= 1" @click="filesTurnPage(-1)">上一页</button><span>{{ filesPage }} / {{ filesPages }}</span><button class="button ghost" :disabled="filesBusy || filesPage >= filesPages" @click="filesTurnPage(1)">下一页</button></div></footer>
        </template>
        <div v-if="filesQueueOpen" class="modal-mask files-modal files-transfer-mask" @click.self="filesCloseQueue" @keydown="filesDialogKey"><section class="confirm-dialog files-dialog files-queue files-transfers files-transfer-dialog" role="dialog" aria-modal="true" aria-labelledby="files-transfers-title"><header><h3 id="files-transfers-title">传输任务</h3><button class="button ghost files-transfer-close" aria-label="关闭传输任务" @click="filesCloseQueue">关闭</button></header>
          <div class="files-task-filter"><button v-if="filesWaiting" class="button ghost" :disabled="filesUploading || filesTaskBusy" @click="filesRunQueue">继续传送</button><button class="button ghost" :disabled="filesTaskBusy || !filesTasks.some(j=>['failed','cleanup_failed','未完成'].includes(j.phase) && filesTaskRetryable(j))" @click="filesAskTaskAction('retry-failed')">失败重试</button><button class="button ghost" :disabled="filesTaskBusy || !filesCompletedCount" @click="filesAskTaskAction('clear-complete')">清理已完成</button><button class="button ghost" :disabled="filesTaskBusy || !filesTasks.some(filesTaskRemovable)" @click="filesAskTaskAction('clear-all')">一键清理</button><button v-if="filesCompletedCount" class="button ghost files-completed-toggle" :aria-pressed="filesShowCompleted" @click="filesShowCompleted = !filesShowCompleted">已完成 {{ filesCompletedCount }} {{ filesShowCompleted ? '⌃' : '⌄' }}</button></div>
          <div v-if="filesTaskConfirm" class="files-task-confirm"><span>{{ filesTaskConfirm.action === 'retry' || filesTaskConfirm.action === 'retry-failed' ? '按原目录重试失败任务？结果不确定的任务保留待核验。' : '清理所选任务记录？不删除源文件、目标文件或失败上传暂存。' }}</span><button class="button ghost" :disabled="filesTaskBusy" @click="filesTaskConfirm = null">取消</button><button class="button primary" :disabled="filesTaskBusy" @click="filesApplyTaskAction">{{ filesTaskBusy ? '处理中' : '确认' }}</button></div><div v-if="filesTaskError" class="message error" role="alert">{{ filesTaskError }}</div>
          <small v-if="filesUploading" class="files-upload-hint">本地文件传送时请保持网页开启</small>
          <div class="files-transfer-list"><div v-for="job in filesVisibleTasks" :key="job.kind + ':' + job.id" class="files-job files-transfer-row"><div class="files-task-line"><span class="files-task-kind" :class="{ 'is-copy': job.kind === 'copy' }">{{ job.label }}</span><strong :title="job.relative || job.name">{{ job.relative || job.name }}</strong><span class="files-task-status">{{ job.status }} {{ filesTaskPercent(job) }}</span></div><div v-if="job.phase === 'receiving_file' || job.phase === 'pending' || job.phase === '传送到服务' || (job.kind === 'copy' && ['queued','sharing','shared','receiving','cleanup'].includes(job.phase))" class="files-task-progress"><progress max="100" :value="job.kind === 'copy' ? undefined : job.progress" :aria-label="job.name + ' 进度'"></progress><small v-if="filesTaskSpeed(job)">{{ filesTaskSpeed(job) }}</small></div><small v-if="job.error" class="files-task-error" :title="job.error">{{ job.error }}</small><div v-if="job.resumable || filesTaskRetryable(job) || filesTaskRemovable(job)" class="files-task-actions"><button v-if="job.resumable" class="button ghost" :disabled="filesUploading || filesTaskBusy" @click="filesResumeUpload(job)">续传</button><button v-if="filesTaskRetryable(job)" class="button ghost" :disabled="filesTaskBusy" @click="filesAskTaskAction('retry',job)">重试</button><button v-if="filesTaskRemovable(job)" class="button ghost" :disabled="filesTaskBusy" @click="filesAskTaskAction('delete',job)">删除记录</button></div></div><p v-if="!filesVisibleTasks.length" class="files-task-empty">暂无进行中的任务</p></div>
        </section></div>
        <div v-if="filesAddOpen" class="modal-mask files-modal files-item-mask" @click.self="filesCloseAdd" @keydown="filesDialogKey"><section class="confirm-dialog files-dialog files-item-menu files-add-menu" role="dialog" aria-modal="true" aria-labelledby="files-add-title"><header class="files-item-menu-head"><h3 id="files-add-title">添加</h3><button class="button ghost" aria-label="关闭添加菜单" @click="filesCloseAdd">关闭</button></header><div class="files-item-actions"><button v-if="filesSource !== 'local'" class="button ghost" @click="filesShowUploads(false)">上传</button><button v-if="filesSource !== 'local'" class="button ghost" @click="filesShowUploads(true)">上传文件夹</button><button class="button ghost" @click="filesAddOpen = false; filesOpenDialog('mkdir')">新建文件夹</button></div></section></div>
        <div v-if="filesItemMenu" class="modal-mask files-modal files-item-mask" :class="{ 'files-context-mask': filesMenuPosition }" @click.self="filesCloseItemMenu()" @keydown="filesDialogKey"><section class="confirm-dialog files-dialog files-item-menu" :style="filesMenuPosition ? { left: filesMenuPosition.x + 'px', top: filesMenuPosition.y + 'px', maxHeight: filesMenuPosition.fitted ? 'calc(100dvh - ' + (filesMenuPosition.y + 8) + 'px)' : 'calc(100dvh - 16px)' } : null" role="dialog" aria-modal="true" aria-labelledby="files-item-menu-title"><header class="files-item-menu-head"><h3 id="files-item-menu-title" class="files-item-menu-title" tabindex="0">{{ filesItemMenu.name }}</h3><button class="button ghost files-item-close" aria-label="关闭功能菜单" @click="filesCloseItemMenu()">关闭</button></header><p class="files-item-caption">{{ filesItemMenu.type === 'dir' ? '文件夹' : filesBytes(filesItemMenu.size) }}</p><div class="files-item-actions"><button v-if="filesItemMenu.type === 'dir'" class="button ghost" @click="filesItemAction('open')">${icons.open}<span>打开文件夹</span></button><button v-else class="button ghost" :disabled="!filesItemMenu.pickcode && !filesItemMenu.local" @click="filesItemAction('download')">${icons.download}<span>下载</span></button><button class="button ghost" @click="filesItemAction('rename')">${icons.rename}<span>改名</span></button><button class="button ghost" @click="filesItemAction('copy')">${icons.copy}<span>复制</span></button><button class="button ghost" @click="filesItemAction('move')">${icons.move}<span>移动</span></button><button class="button ghost" @click="filesItemAction('details')">${icons.details}<span>文件详情</span></button><button class="button ghost files-item-delete" @click="filesItemAction('delete')">${icons.delete}<span>删除</span></button></div><plugin-contributions :request-json="requestJSON" point="file-menu" :context="{...filesItemMenu, is_dir:filesItemMenu.type === 'dir', source:filesSource}"></plugin-contributions></section></div>
        <div v-if="filesProperties" class="modal-mask files-modal" @click.self="filesCloseProperties" @keydown="filesDialogKey"><section class="confirm-dialog files-dialog files-properties-dialog" role="dialog" aria-modal="true" aria-labelledby="files-properties-title"><header><h3 id="files-properties-title">文件属性</h3><button class="button ghost files-properties-close" aria-label="关闭文件属性" @click="filesCloseProperties">关闭</button></header><dl class="files-item-details"><dt>名称</dt><dd>{{ filesProperties.name }}</dd><template v-if="!filesProperties.local"><dt>文件 ID</dt><dd>{{ filesProperties.file_id_text }}</dd><dt>父目录 ID</dt><dd>{{ filesProperties.parent_id_text || '0' }}</dd></template><dt>大小</dt><dd>{{ filesBytes(filesProperties.size) }}</dd><dt>修改时间</dt><dd>{{ filesDate(filesProperties.modify_time) }}</dd><template v-if="filesProperties.path"><dt>路径</dt><dd>{{ filesProperties.path }}</dd></template><template v-if="filesProperties.sha1"><dt>SHA1</dt><dd>{{ filesProperties.sha1 }}</dd></template></dl></section></div>

        <div v-if="filesDialog" class="modal-mask files-modal" @click.self="filesCloseDialog" @keydown="filesDialogKey"><form novalidate class="confirm-dialog files-dialog" role="dialog" aria-modal="true" aria-labelledby="files-dialog-title" @submit.prevent="filesConfirm"><h3 id="files-dialog-title">{{ filesDialogTitle }}</h3><template v-if="filesDialog.action === 'mkdir' || filesDialog.action === 'rename'"><label for="files-name-input">名称</label><input class="input" id="files-name-input" v-model="filesName" :disabled="filesSaving" required maxlength="255" autocomplete="off"></template><template v-else-if="filesDialog.action === 'crosscopy'"><label for="files-copy-account">目标账号</label><select id="files-copy-account" class="select" v-model="filesCopyTarget" :disabled="filesSaving"><option v-for="a in filesAccounts.filter(a=>a.id!==filesAccount && a.copy)" :key="a.id" :value="a.id">{{ a.name }}</option></select><p>复制 {{ filesDialog.items.length }} 项到目标账号根目录，后台执行，关闭网页后继续。</p></template><template v-else-if="filesDialog.action === 'retry'"><p>目标：{{ filesUploadTarget(filesDialog.target) }}。重试沿用原目标，不跟随当前目录。确认继续上传“{{ filesDialog.target.name }}”？</p></template><template v-else-if="filesDialog.action === 'discard'"><p>移除“{{ filesDialog.target.name }}”的本地暂存，不删除云盘文件。</p></template><template v-else><p>{{ filesDialog.action === 'delete' ? (filesDialog.local ? '确认删除以下本机项目？文件将移入来源目录的 .flowpan-trash。' : '确认删除以下项目？此操作会修改云盘文件。') : ('将以下项目' + (filesDialog.action === 'copy' ? '复制' : '移动') + '到当前目录？') }}</p><ul class="files-confirm-items"><li v-for="item in filesDialog.items" :key="item.file_id_text">{{ item.name }}</li></ul></template><div v-if="filesDialogError" class="message error" role="alert">{{ filesDialogError }}</div><footer class="confirm-actions"><button class="button ghost files-cancel" type="button" :disabled="filesSaving" @click="filesCloseDialog">取消</button><button class="button primary" type="submit" :disabled="filesSaving || ((filesDialog.action === 'mkdir' || filesDialog.action === 'rename') && !filesName.trim())">{{ filesSaving ? '处理中' : '确认' }}</button></footer></form></div>
      </section>`,
  };
})();
