// Runs the relay source embedded in the deployer against a local upstream.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import http from 'node:http';
import { gzipSync } from 'node:zlib';

const goSource = readFileSync(new URL('../backend/internal/handlers/deployment/deploy.go', import.meta.url), 'utf8');
const relaySource = goSource.match(/const vercelRelayCode = `([\s\S]*?)`/)[1];
const { default: relay } = await import(`data:text/javascript,${encodeURIComponent(relaySource)}`);

const listen = (handler) => new Promise((resolve) => {
  const server = http.createServer(handler);
  server.listen(0, '127.0.0.1', () => resolve({ server, url: `http://127.0.0.1:${server.address().port}` }));
});

let seen;
const upstream = await listen(async (req, res) => {
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  seen = { headers: req.headers, url: req.url, body: Buffer.concat(chunks) };
  res.end('ok');
});
const front = await listen(relay);
const send = (body, headers = {}) => fetch(front.url, {
  method: 'POST',
  body,
  headers: { 'content-type': 'application/json', 'x-relay-target': upstream.url, 'x-relay-path': '/v1/chat?x=1', ...headers },
});

try {
  const large = Buffer.from(JSON.stringify({ input: 'context '.repeat(1_000_000) }));
  let res = await send(gzipSync(large), { 'x-relay-encoding': 'gzip' });
  assert.equal(res.status, 200);
  assert.equal(res.headers.get('x-relay-gzip'), '1');
  assert.ok(seen.body.equals(large), 'upstream gets the unpacked body');
  assert.equal(seen.headers['content-length'], String(large.length));
  assert.equal(seen.headers['x-relay-encoding'], undefined);
  assert.equal(seen.url, '/v1/chat?x=1');

  res = await send('{"a":1}');
  assert.equal(res.status, 200);
  assert.equal(seen.body.toString(), '{"a":1}');
  assert.equal(res.headers.get('x-relay-gzip'), null);

  seen = undefined;
  res = await send('not gzip', { 'x-relay-encoding': 'gzip' });
  assert.equal(res.status, 400);
  assert.equal(seen, undefined, 'a broken body never reaches the upstream');
  console.log('vercel relay tests passed');
} finally {
  front.server.close();
  upstream.server.close();
}
