const { readSource } = require('../helpers/source');
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../..');
const css=()=>readSource(path.join(root,'web/assets/features/audiobook/appearance.css'),'utf8');
test('audiobook appearance loads after base feature CSS',()=>{
 const html=readSource(path.join(root,'web/index.html'),'utf8');
 assert.ok(html.indexOf('/audiobook/appearance.css?')>html.indexOf('/audiobook/panel.css?'));
 assert.match(html,/appearance\.css\?v=audiobook-ui-/);
});
test('both tab bars are compact left-aligned text navigation, not spread-out button cards',()=>{
 const s=css();assert.match(s,/\.audiobook-module-tabs, \.audiobook-manager-tabs \{\s*justify-content: flex-start;\s*gap: 6px/);
 assert.doesNotMatch(s,/justify-content:\s*space-between/);
 assert.match(s,/border: 0 !important/);assert.match(s,/box-shadow: none !important/);
 assert.match(s,/\.audiobook-manager-tabs \.button\.active::after/);
});
test('edit controls are discoverable and keyboard focus remains visible',()=>{
 const s=css();assert.match(s,/focus-visible/);assert.match(s,/outline: 2px solid/);
 assert.match(s,/visibility: visible;\s*pointer-events: auto/);
});
test('all five editor panes have responsive styling and fixed action footer',()=>{
 const s=css();for(const scope of ['detail-pane','cover-pane','data-pane','tools-pane','footer','form','chapter-row','file-row'])assert.ok(s.includes('.audiobook-manager-'+scope));
 assert.match(s,/content-visibility: visible; contain-intrinsic-size: none/);
 assert.match(s,/grid-template-rows: auto minmax\(0, 1fr\)/);
 assert.match(s,/\.audiobook-manager-field :is\(input, textarea\).*font-size: 16px/);
});
test('player removes layered circles, enlarges skip labels and preserves all controls on phone',()=>{
 const s=css();assert.match(s,/\.audiobook-control-button\.primary\.large::before \{ content: none; \}/);
 assert.match(s,/jump small[^{}]*\{ font-size: 9px/);
 assert.match(s,/\.audiobook-player-controls \.chapter \{ display: grid/);
 assert.match(s,/prefers-reduced-motion: reduce/);
});
test('cover dimensions and playback implementation are not changed by the appearance sheet',()=>{
 assert.doesNotMatch(css(),/is-book-covers|is-grid\s*\{\s*grid-template-columns/);
 const source=readSource(path.join(root,'web/assets/features/audiobook/panel.js'),'utf8');
 assert.match(source,/@click="playAdjacentAudiobookChapter\(-1\)"/);assert.match(source,/@input="seekAudiobookPlayer\(\$event\)"/);
 assert.match(source,/@click="saveAudiobookManager\(true\)"/);
});


test('listening dock bounds desktop whitespace and reflows without hiding transport controls',()=>{
 const s=css();assert.match(s,/max-width: 860px; margin-inline: auto/);
 assert.match(s,/grid-template-rows: 48px 18px/);
 assert.match(s,/"track controls tools" "timeline timeline timeline"/);
 assert.match(s,/audiobook-control-button.chapter \{ display: grid/);
});
test('collection back uses a centered intrinsic SVG and keeps its existing action and label',()=>{
 const s=readSource(path.join(root,'web/assets/features/audiobook/panel.js'),'utf8');
 assert.match(s,/@click="clearAudiobookCollectionFilter\(\)"><svg width="18" height="18"/);
 assert.match(s,/aria-label="返回上一级"/);assert.match(css(),/flex: 0 0 32px; padding: 0; border: 0/);
});
test('both player timelines reflect real progress without extra requests or player handlers',()=>{
 const s=readSource(path.join(root,'web/assets/features/audiobook/panel.js'),'utf8');
 assert.equal((s.match(/'--audiobook-progress': Math.min\(100, Math.max\(0,/g)||[]).length,2);
 assert.equal((s.match(/@input="seekAudiobookPlayer\(\$event\)"/g)||[]).length,2);
 assert.match(css(),/linear-gradient\(to right, var\(--audiobook-accent\) 0 var\(--audiobook-progress, 0%\)/);
});
test('chapter density and short landscape keep a scrollable chapter pane',()=>{
 const s=css();assert.match(s,/contain-intrinsic-size: auto 48px/);
 assert.match(s,/@media \(max-height: 540px\) and \(min-width: 600px\)/);
 assert.match(s,/padding: 16px 20px; overflow-y: auto; align-content: start/);
});

test('listening composition separates book hero, timeline, transport and quiet selectors',()=>{
 const s=css();assert.match(s,/grid-template-columns: 112px minmax\(0, 1fr\)/);
 assert.match(s,/audiobook-player-timeline \{ grid-column: 1 \/ -1; grid-row: 2/);
 assert.match(s,/audiobook-player-controls \{ grid-column: 1 \/ -1; grid-row: 3/);
 assert.match(s,/audiobook-player-selects label > span.*clip-path: inset\(50%\)/);
 assert.match(s,/audiobook-mini-timeline > span \{ display: contents/);
});
