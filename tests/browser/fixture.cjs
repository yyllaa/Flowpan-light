const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');

// Synthetic API contracts only. This server cannot forward to a cloud provider.
async function startFixture(source) {
  const requests = [];
  let pool = { accounts: [], rules: [] }, rejectDelete = false;
  const tracks = [{ id: 'track-fixture', index: 0, chapter_index: 0, title: '测试章节', duration: 30, stream_url: '/fixture-audio.wav' }];
  const book = { id: 'book-fixture', title: '回归测试书籍', authors: ['测试作者'], track_count: 1, duration: 30, tracks };
  const wav = Buffer.alloc(44 + 8000 * 2 * 30);
  wav.write('RIFF', 0); wav.writeUInt32LE(wav.length - 8, 4); wav.write('WAVEfmt ', 8);
  wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(8000, 24); wav.writeUInt32LE(16000, 28); wav.writeUInt16LE(2, 32); wav.writeUInt16LE(16, 34);
  wav.write('data', 36); wav.writeUInt32LE(wav.length - 44, 40);
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://127.0.0.1');
    const p = url.pathname;
    const body = await new Promise(resolve => { let value = ''; req.on('data', chunk => value += chunk); req.on('end', () => resolve(value)); });
    requests.push({ method: req.method, path: p, query: Object.fromEntries(url.searchParams), body: body ? JSON.parse(body) : null });
    res.setHeader('Cache-Control', 'no-store');
    const json = (data, code = 200, msg = '') => { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ code, data, msg })); };
    if (p === '/__fixture/reject-delete') { rejectDelete = true; return json({}); }
    if (p === '/__fixture/requests') { res.setHeader('Content-Type','application/json'); return res.end(JSON.stringify(requests)); }
    if (p === '/fixture-audio.wav') {
      const match = /bytes=(\d+)-(\d*)/.exec(req.headers.range || '');
      const start = match ? Number(match[1]) : 0;
      const end = match && match[2] ? Math.min(Number(match[2]), wav.length - 1) : wav.length - 1;
      res.statusCode = match ? 206 : 200;
      res.setHeader('Content-Type','audio/wav'); res.setHeader('Accept-Ranges','bytes');
      if (match) res.setHeader('Content-Range', `bytes ${start}-${end}/${wav.length}`);
      res.setHeader('Content-Length', end-start+1);
      return res.end(wav.subarray(start, end+1));
    }
    if (p === '/service-worker.js') { res.setHeader('Content-Type','text/javascript'); return res.end('self.addEventListener("install",()=>self.skipWaiting());'); }
    if (p === '/api/auth/status') return json({ configured: true, authenticated: true, username: 'fixture-user', csrf_token:'fixture-csrf' });
    if (p === '/api/config/core') return json({ basic: {}, main_account_configured: false });
    if (p === '/api/ai/providers') return json([]);
    if (p === '/api/sub115/pool') {
      if (req.method === 'POST') {
        if (rejectDelete) { rejectDelete = false; return json(null, 500, 'fixture save failed'); }
        pool = JSON.parse(body);
      }
      return json(pool);
    }
    if (p.endsWith('/login_qrcode')) return json({ uid:'fixture-uid',time:1,sign:'fixture-sign',qrcode:'https://fixture.invalid/qr' });
    if (p.endsWith('/check_qrcode')) return json({ status:0 });
    if (p.endsWith('/login_info')) return json({ configured:false });
    if (p === '/api/files/accounts') return json([{id:'main',name:'主号网盘'}, {id:'pool:fixture',name:'测试小号'}]);
    if (['/api/files/transfers','/api/files/copies','/api/files/local-tasks','/api/files/uploads','/api/emby/users'].includes(p) && req.method === 'GET') return json([]);
    if (p === '/api/files/list') return json({ scope:'fixture', total:1, items:[{ name:'测试目录', type:'dir',is_dir:true, file_id_text:'101',id_text:'101',path:'/测试目录' }] });
    if (p === '/api/local/dirs' || p === '/api/dir-picker') {
      const current = url.searchParams.get('path') || '';
      return json({ current, parent:current ? '' : null, current_id_text:'101', items: current ? [] : [{name:'测试本机',path:'/测试本机',is_dir:true}] });
    }
    if (p === '/api/audiobooks/books') return json({items:[book],books:[book],total:1,page:1,page_size:24});
    if (p === '/api/audiobooks/books/book-fixture') return json({book, chapters:tracks, tracks});
    if (p === '/api/audiobooks/status') return json({running:false});
    if (p.startsWith('/api/plugins/v1/tasks')) return json({items:[],total:0});
    if (p === '/api/plugins/v1') return json({api_version:'1',items:[],plugins:[]});
    if (p.startsWith('/api/plugins/v1/')) return json({config:{},definition:{fields:[],actions:[]},manifest:{id:p.split('/').pop(),name:'测试插件'},items:[]});
    if (p.startsWith('/api/')) return json({});
    let file = path.resolve(source, 'web', '.' + p);
    const web = path.resolve(source, 'web') + path.sep;
    if (!file.startsWith(web)) { res.statusCode = 403; return res.end(); }
    if (!path.extname(p)) file = path.join(source, 'web/index.html');
    if (!fs.existsSync(file) || !fs.statSync(file).isFile()) { res.statusCode = 404; return res.end(); }
    res.setHeader('Content-Type', ({'.html':'text/html; charset=utf-8','.js':'text/javascript; charset=utf-8','.css':'text/css; charset=utf-8','.svg':'image/svg+xml','.png':'image/png'})[path.extname(file)] || 'application/octet-stream');
    res.end(fs.readFileSync(file));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  return { server, requests, url:'http://127.0.0.1:' + server.address().port, close:() => new Promise(resolve => server.close(resolve)) };
}
module.exports = { startFixture };
if (require.main === module) startFixture(process.argv[2] || path.resolve(__dirname, '../..')).then(f => console.log(f.url));
