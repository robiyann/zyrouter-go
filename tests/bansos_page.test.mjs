import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const read = (name) => readFile(new URL(`../backend/internal/handlers/bansos/page/${name}`, import.meta.url), 'utf8');
const js = await read('page.js');
const html = await read('index.html');

const source = js.match(/function samples\([\s\S]*?\n}\n/)[0];
const samples = new Function(`${source}; return samples;`)();
const info = { baseUrl: 'https://api.example.com', key: 'zy_"quoted"-key', models: [{ id: 'vendor/model-1' }, { id: 'model-2' }] };
const list = samples(info);
assert.deepEqual(list.map((s) => s.name), ['OpenCode', 'Claude Code', 'Cursor', 'Python', 'cURL']);
for (const s of list) assert.ok(s.note && s.code.includes('vendor/model-1'), `${s.name} must name a usable model`);

const config = JSON.parse(list[0].code);
assert.equal(config.model, 'bansos/vendor/model-1');
assert.deepEqual(config.provider.bansos.options, { baseURL: 'https://api.example.com/v1', apiKey: info.key });
assert.deepEqual(Object.keys(config.provider.bansos.models), ['vendor/model-1']);
assert.equal(config.provider.bansos.npm, '@ai-sdk/openai-compatible');
assert.ok(samples({ ...info, models: [] })[0].code.includes('nama-model'), 'an empty model list must not break the page');

assert.match(js, /#snipcopy'\)\.onclick = .*sample\.code\)/, 'copying mid-typing must use the full sample');
assert.doesNotMatch(js, /innerHTML|insertAdjacentHTML|document\.write/, 'owner text must never become HTML');
assert.doesNotMatch(html, /\sstyle=|\son\w+=|<script>/, 'the CSP blocks inline script and style');
console.log('bansos page: ok');
