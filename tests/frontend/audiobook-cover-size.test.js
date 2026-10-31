const { readSource } = require('../helpers/source');
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path');
const root=path.resolve(__dirname,'../..'),css=readSource(path.join(root,'web/assets/features/audiobook/panel.css'),'utf8'),js=readSource(path.join(root,'web/assets/features/audiobook/panel.js'),'utf8');
test('book cover grid stays compact on desktop and fills three equal phone columns',()=>{
 assert.match(css,/\.audiobook-catalog\.is-grid\.is-book-covers \{\s*grid-template-columns: repeat\(auto-fill, minmax\(0, 104px\)\)/);
 assert.match(css,/@media \(max-width: 559px\) \{\s*\.audiobook-catalog\.is-grid\.is-book-covers \{\s*grid-template-columns: repeat\(3, minmax\(0, 1fr\)\)/);
});
test('compact cover scope includes authors, excludes series summaries, preserves player and list sizing',()=>{
 const expression=js.match(/'is-book-covers': ([^,]+), 'is-series-summary'/)[1];
 for(const audiobookModule of ['library','listening','authors','series'])for(const audiobookCollectionFilter of [null,{id:'collection'}])assert.equal(new Function('audiobookModule','audiobookCollectionFilter',`return ${expression}`)(audiobookModule,audiobookCollectionFilter),['library','listening','authors'].includes(audiobookModule)||!!audiobookCollectionFilter);
 const compact=css.slice(css.indexOf('/* Book covers stay compact'),css.indexOf('/* Catalog interaction'));
 assert.doesNotMatch(compact,/is-list|player|detail|font-size|audiobook-item-play/);
 assert.match(css,/\.audiobook-catalog\.is-grid \.audiobook-item-play \{[\s\S]*?min-width: 40px;[\s\S]*?min-height: 40px;/);
});
