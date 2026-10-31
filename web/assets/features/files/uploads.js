(function () {
  const table = Array.from({length: 256}, (_, n) => {
    for (let i = 0; i < 8; i++) n = (n >>> 1) ^ ((n & 1) ? 0xedb88320 : 0);
    return n >>> 0;
  });
  function crc32(bytes) {
    let crc = 0xffffffff;
    for (const byte of bytes) crc = (crc >>> 8) ^ table[(crc ^ byte) & 255];
    return ((crc ^ 0xffffffff) >>> 0).toString(16).padStart(8, "0");
  }
  async function fingerprint(file) {
    const first = new Uint8Array(await file.slice(0, 65536).arrayBuffer());
    const last = new Uint8Array(await file.slice(Math.max(0, file.size - 65536)).arrayBuffer());
    const edges = new Uint8Array(first.length + last.length);
    edges.set(first); edges.set(last, first.length);
    return crc32(edges);
  }
  const unwrap = value => window.FlowpanPanelUtils.responseOK(value, "文件传送失败");
  function xhrChunk(url, bytes, checksum, progress) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("PUT", url); xhr.timeout = 120000;
      xhr.setRequestHeader("Content-Type", "application/octet-stream");
      xhr.setRequestHeader("X-Upload-CRC32", checksum);
      const csrf = document.cookie.split("; ").find(item => item.startsWith("flowpan_csrf="));
      if (csrf) xhr.setRequestHeader("X-Flowpan-CSRF", decodeURIComponent(csrf.slice(13)));
      xhr.upload.onprogress = event => progress(event.loaded);
      const fail = (message, retryable) => reject(Object.assign(new Error(message), {retryable}));
      xhr.onload = () => {
        try { resolve(unwrap(JSON.parse(xhr.responseText))); }
        catch (error) { fail(error.message, [409, 429, 500, 502, 503, 504].includes(xhr.status)); }
      };
      xhr.onerror = xhr.ontimeout = () => fail("连接中断，已接收部分保留，可重新选择文件续传", true);
      xhr.onabort = () => fail("传送已中断，已接收部分保留", false);
      xhr.send(bytes);
    });
  }
  async function stage({file, target, request, onReceipt = () => {}, onProgress = () => {}, send = xhrChunk, wait = ms => new Promise(resolve => setTimeout(resolve, ms))}) {
    const account = encodeURIComponent(target.account || "main");
    let receipt = unwrap(await request("/api/files/upload?account=" + account, {method:"POST", body:JSON.stringify({action:"init", ...target, name:file.name, size:file.size, modified:file.lastModified || 0, fingerprint:await fingerprint(file)})}));
    const id = receipt.id;
    const accept = next => {
      if (!next || next.id !== id || next.size !== file.size || !Number.isSafeInteger(next.offset) || next.offset < 0 || next.offset > file.size || !Number.isSafeInteger(next.chunk_size) || next.chunk_size < 1 || next.chunk_size > 8 * 1024 * 1024) throw Error("上传接收状态异常，请刷新后重试");
      receipt = next; onReceipt(next); onProgress(next.offset);
    };
    accept(receipt);
    const statusURL = "/api/files/upload/chunks?" + new URLSearchParams({id, account:target.account || "main", scope:target.scope});
    while (receipt.phase === "receiving_file" && receipt.offset < file.size) {
      const offset = receipt.offset;
      const bytes = new Uint8Array(await file.slice(offset, Math.min(file.size, offset + receipt.chunk_size)).arrayBuffer());
      const checksum = crc32(bytes);
      let delivered = false;
      for (let attempt = 0; attempt < 3; attempt++) {
        try {
          const next = await send(statusURL + "&offset=" + offset, bytes, checksum, loaded => onProgress(offset + Math.min(bytes.length, loaded)));
          if (next.offset !== offset + bytes.length) throw Error("上传接收位置异常");
          accept(next); delivered = true; break;
        } catch (error) {
          if (!error.retryable) throw error;
          // A response can disappear after the server has saved this chunk.
          // Query its receipt before sending the bytes again.
          try {
            const next = unwrap(await request(statusURL));
            if (next.offset !== offset && next.offset !== offset + bytes.length) throw Object.assign(Error("上传位置已变化，请重新选择文件续传"), {receiptInvalid:true});
            accept(next);
            if (receipt.offset === offset + bytes.length) { delivered = true; break; }
          } catch (statusError) { if (statusError.receiptInvalid) throw statusError; }
          if (attempt === 2) throw error;
          await wait(300 * (attempt + 1));
        }
      }
      if (!delivered) throw Error("传送未完成，可重新选择文件续传");
    }
    if (receipt.offset !== file.size) throw Error("文件尚未接收完整，可重新选择文件续传");
    return receipt;
  }
  window.FlowpanFileUploads = {crc32, fingerprint, stage};
})();
