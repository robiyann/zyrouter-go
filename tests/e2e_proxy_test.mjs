import http from 'node:http';
import { spawn } from 'node:child_process';
import { rm } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const rootDir = path.resolve(__dirname, '..');
const backendDir = path.join(rootDir, 'backend');
const dbPath = path.join(__dirname, 'e2e_test.sqlite');
const testPort = 21398;
const testHost = '127.0.0.1';
const adminPassword = 'e2e-secret-pass-2026';

console.log('--- Starting Zyrouter E2E Proxy & Governance Integration Test ---');

// 1. Setup Mock Upstream Server
let mockCalls = 0;
const magpieRequests = [];
const magpieModel = 'cx/plugin/gpt-6.2-sol';
const mockServer = http.createServer((req, res) => {
  mockCalls++;
  let body = '';
  req.on('data', (chunk) => { body += chunk; });
  req.on('end', () => {
    let parsedBody = {};
    try { parsedBody = JSON.parse(body); } catch {}

    if (req.url?.startsWith('/magpie/')) {
      if (req.headers.authorization !== 'Bearer mock-magpie-key') {
        res.writeHead(401);
        res.end();
        return;
      }
      if (req.method === 'GET' && req.url === '/magpie/v1/models') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ data: [{ id: magpieModel }] }));
        return;
      }
      if (req.method === 'POST' && req.url === '/magpie/v1/chat/completions') {
        magpieRequests.push(parsedBody);
      }
    }

    if (req.method === 'POST' && (req.url === '/' || req.url?.includes('chat/completions'))) {
      if (parsedBody.stream) {
        res.writeHead(200, {
          'Content-Type': 'text/event-stream',
          'Cache-Control': 'no-cache',
          'Connection': 'keep-alive',
        });
        res.write('data: {"id":"chatcmpl-e2e","choices":[{"delta":{"content":"Zyrouter "}}]}\n\n');
        res.write('data: {"id":"chatcmpl-e2e","choices":[{"delta":{"content":"E2E Stream OK!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}\n\n');
        res.write('data: [DONE]\n\n');
        res.end();
      } else {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          id: 'chatcmpl-e2e-nonstream',
          object: 'chat.completion',
          choices: [{
            index: 0,
            message: { role: 'assistant', content: 'Zyrouter E2E Non-Stream OK!' },
            finish_reason: 'stop',
          }],
          usage: { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15 },
        }));
      }
      return;
    }

    if (req.url?.includes('/v1/models') || req.url?.includes('/models')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({
        data: [{ id: 'mock-raw-gpt' }],
        object: 'list',
      }));
      return;
    }

    res.writeHead(404, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ error: 'not found' }));
  });
});

const mockPort = await new Promise((resolve) => {
  mockServer.listen(0, '127.0.0.1', () => {
    const addr = mockServer.address();
    resolve(typeof addr === 'object' && addr ? addr.port : 21990);
  });
});
console.log(`[✓] Mock Upstream Server running on http://127.0.0.1:${mockPort}`);

// 2. Clean previous test database
for (const suffix of ['', '-wal', '-shm']) {
  if (existsSync(dbPath + suffix)) {
    await rm(dbPath + suffix, { force: true });
  }
}

// 3. Ensure binary is available
const binPath = process.env.ZYROUTER_TEST_BINARY || path.join(backendDir, 'zyrouter.exe');
if (!existsSync(binPath)) {
  console.log('[*] Building backend binary...');
  const build = spawn('go', ['build', '-trimpath', '-o', 'zyrouter.exe', './cmd/zyrouter'], {
    cwd: backendDir,
    stdio: 'inherit',
    shell: true,
  });
  await new Promise((res, rej) => {
    build.on('close', (code) => (code === 0 ? res() : rej(new Error(`go build failed with code ${code}`))));
  });
}

// 4. Spawn Zyrouter process
const proxyProcess = spawn(binPath, [], {
  cwd: backendDir,
  env: {
    ...process.env,
    HOST: testHost,
    PORT: String(testPort),
    DB_PATH: dbPath,
    INITIAL_PASSWORD: adminPassword,
    ENABLED_PROVIDERS: '',
    TELEGRAM_POLLING_ENABLED: 'false',
    FRONTEND_DIR: path.join(rootDir, 'frontend'),
  },
  stdio: ['ignore', 'pipe', 'pipe'],
});

proxyProcess.stderr.on('data', (d) => {
  const msg = d.toString().trim();
  if (msg.includes('error') || msg.includes('FATAL')) {
    console.error(`[zyrouter err] ${msg}`);
  }
});

// Helper: poll until proxy is responsive
const baseUrl = `http://${testHost}:${testPort}`;
async function waitForReady(maxAttempts = 40) {
  for (let i = 0; i < maxAttempts; i++) {
    try {
      const res = await fetch(`${baseUrl}/health`);
      if (res.ok) return;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error('Zyrouter failed to start in time');
}

let cookieHeader = '';
try {
  await waitForReady();
  console.log(`[✓] Zyrouter Server ready at ${baseUrl}`);

  // Scenario 1: Model discovery starts empty (Alias-Only Invariant)
  {
    console.log('[TEST 1] Testing initial /models endpoint...');
    const res = await fetch(`${baseUrl}/models`);
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.deepEqual(body.data, [], 'Initial /models must return empty list before aliases are published');
    console.log('  -> PASS: initial /models returns 0 published models');
  }

  // Scenario 2: Admin Login
  {
    console.log('[TEST 2] Testing admin login & session...');
    const res = await fetch(`${baseUrl}/api/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ password: adminPassword }),
    });
    assert.equal(res.status, 200);
    const setCookie = res.headers.get('set-cookie');
    assert.ok(setCookie, 'Login must set auth_token cookie');
    cookieHeader = setCookie.split(';')[0];
    console.log('  -> PASS: admin login successful');
  }

  {
    const headers = { 'Content-Type': 'application/json', Cookie: cookieHeader };
    const catalog = await fetch(`${baseUrl}/api/providers?summary=1`, { headers });
    assert.equal(catalog.status, 200);
    assert.deepEqual((await catalog.json()).enabledBuiltInProviders, ['antigravity', 'magpie', 'mistral', 'zcode', 'zcode-pass']);

    const topology = await fetch(`${baseUrl}/api/topology/map`, { headers });
    assert.equal(topology.status, 200);
    assert.deepEqual((await topology.json()).providers, [], 'Disabled OpenCode must not appear in an empty topology');

    const disabled = await fetch(`${baseUrl}/api/providers`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ provider: 'openai', authType: 'apikey' }),
    });
    assert.equal(disabled.status, 403);
    console.log('  -> PASS: default built-in provider catalog and disabled connection creation verified');
  }

  // Scenario 3: Create Provider Connection pointing to Mock Upstream
  let connId = '';
  {
    console.log('[TEST 3] Creating mock provider connection...');
    const res = await fetch(`${baseUrl}/api/providers`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        provider: 'mistral',
        name: 'Mock Upstream Node',
        authType: 'apikey',
        data: JSON.stringify({ apiKey: 'sk-mock-key', baseUrl: `http://127.0.0.1:${mockPort}` }),
      }),
    });
    assert.equal(res.status, 201);
    const conn = await res.json();
    connId = conn.id;
    assert.ok(connId, 'Provider connection ID must be generated');
    console.log(`  -> PASS: provider connection created (id: ${connId})`);
  }

  // Scenario 4: Fail-closed prefix & unaliased model rejection
  {
    console.log('[TEST 4] Verifying provider-prefix & unaliased model rejection...');
    // Direct provider prefix request
    const prefixRes = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        model: 'mistral/mock-raw-gpt',
        messages: [{ role: 'user', content: 'test' }],
      }),
    });
    assert.equal(prefixRes.status, 403, 'Provider prefix request must be rejected fail-closed (403)');
    const prefixBody = await prefixRes.text();
    assert.ok(prefixBody.includes('provider_prefix_forbidden'), 'Expected provider_prefix_forbidden error');

    // Unaliased raw upstream model request
    const rawRes = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        model: 'mock-raw-gpt',
        messages: [{ role: 'user', content: 'test' }],
      }),
    });
    assert.equal(rawRes.status, 403, 'Unaliased model request must be rejected (403)');
    const rawBody = await rawRes.text();
    assert.ok(rawBody.includes('model_alias_required'), 'Expected model_alias_required error');
    console.log('  -> PASS: prefix and unaliased requests rejected fail-closed (403 Forbidden)');
  }

  // Scenario 5: Publish Model Alias
  {
    console.log('[TEST 5] Publishing bare model alias...');
    const res = await fetch(`${baseUrl}/api/model-aliases`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        alias: 'fast-llm',
        provider: 'mistral',
        upstreamModel: 'mock-raw-gpt',
        target: 'mistral/mock-raw-gpt',
        isActive: 1,
      }),
    });
    assert.equal(res.status, 200);

    // Verify /models now exposes only the published bare alias
    const mRes = await fetch(`${baseUrl}/models`);
    const mBody = await mRes.json();
    assert.equal(mBody.data.length, 1);
    assert.equal(mBody.data[0].id, 'fast-llm');
    console.log('  -> PASS: published model alias fast-llm exposed at /models');
  }

  // Scenario 6: Combo Orchestration
  {
    console.log('[TEST 6] Creating combo pipeline and published alias...');
    const comboRes = await fetch(`${baseUrl}/api/model-aliases`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        alias: 'smart-combo',
        kind: 'composite',
        comboName: 'fallback-pipeline',
        strategy: 'fallback',
        // A retired member at the head of a stored combo must not block Mistral.
        members: ['openai/mock-legacy', 'mistral/mock-raw-gpt', 'mistral/mock-raw-gpt-2'],
      }),
    });
    assert.equal(comboRes.status, 201);

    const mRes = await fetch(`${baseUrl}/models`);
    const mBody = await mRes.json();
    const ids = mBody.data.map((m) => m.id).sort();
    assert.deepEqual(ids, ['fast-llm', 'smart-combo']);
    console.log('  -> PASS: combo created and exposed via alias smart-combo');
  }

  // Scenario 7: Create Gateway Key with Granular Restrictions
  let gatewayKey = '';
  {
    console.log('[TEST 7] Creating gateway API key with model whitelist...');
    const res = await fetch(`${baseUrl}/api/keys`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        name: 'e2e-restricted-key',
        restrictions: { allowedModels: ['fast-llm', 'smart-combo'] },
      }),
    });
    assert.equal(res.status, 201);
    const keyData = await res.json();
    gatewayKey = keyData.key;
    assert.ok(gatewayKey.startsWith('zy_'), 'API key must start with zy_ prefix');
    console.log('  -> PASS: restricted API key generated');
  }

  // Scenario 8: Streaming Chat Request via Gateway Key
  {
    console.log('[TEST 8] Executing streaming chat completion with gateway key...');
    const res = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${gatewayKey}`,
      },
      body: JSON.stringify({
        model: 'fast-llm',
        messages: [{ role: 'user', content: 'Say hello' }],
        stream: true,
      }),
    });
    assert.equal(res.status, 200);
    assert.equal(res.headers.get('content-type'), 'text/event-stream');
    const text = await res.text();
    assert.ok(text.includes('Zyrouter '), 'Stream chunk 1 missing');
    assert.ok(text.includes('E2E Stream OK!'), 'Stream chunk 2 missing');
    assert.ok(text.includes('[DONE]'), 'Stream end missing');
    console.log('  -> PASS: SSE stream correctly passed through and recorded');
  }

  // Scenario 9: Non-Streaming Chat Request via Combo Route
  {
    console.log('[TEST 9] Executing non-streaming chat completion via combo alias...');
    const res = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${gatewayKey}`,
      },
      body: JSON.stringify({
        model: 'smart-combo',
        messages: [{ role: 'user', content: 'Non-stream combo test' }],
        stream: false,
      }),
    });
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.equal(body.choices[0].message.content, 'Zyrouter E2E Non-Stream OK!');
    console.log('  -> PASS: non-streaming combo request successfully routed');
  }

  // Scenario 10: Model Access Policy Restriction (Denied model)
  {
    console.log('[TEST 10] Testing policy enforcement on disallowed model...');
    // Create another alias that is NOT in the allowed_models list of the key
    await fetch(`${baseUrl}/api/model-aliases`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        alias: 'unauthorized-model',
        target: 'mistral/mock-raw-gpt',
        isActive: 1,
      }),
    });

    const res = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${gatewayKey}`,
      },
      body: JSON.stringify({
        model: 'unauthorized-model',
        messages: [{ role: 'user', content: 'Should fail' }],
      }),
    });
    assert.equal(res.status, 403, 'Disallowed model request must return HTTP 403 Forbidden');
    console.log('  -> PASS: unauthorized model access blocked (HTTP 403)');
  }

  // Scenario 11: Security Summary & Hashed Keys at Rest
  {
    console.log('[TEST 11] Checking security summary & hash at rest...');
    const res = await fetch(`${baseUrl}/api/admin/security/summary`, {
      headers: { Cookie: cookieHeader },
    });
    assert.equal(res.status, 200);
    const summary = await res.json();
    assert.ok(summary.totalKeys >= 1, 'Summary must count total keys');
    assert.ok(summary.hashedKeys >= 1, 'Summary must record hashed keys');
    assert.equal(summary.migrationMarker, 'complete');
    console.log('  -> PASS: security summary verified (hashed at rest)');
  }

  // Scenario 12: Account Type Model Governance & Tier Enforcement
  {
    console.log('[TEST 12] Testing Account Type tier creation & model restriction...');
    // 1. Create custom account type
    const createTypeRes = await fetch(`${baseUrl}/api/admin/account-types`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        id: 'e2e-tier',
        name: 'E2E Tier',
        quotaMode: 'unlimited',
      }),
    });
    assert.equal(createTypeRes.status, 200);

    // 2. Allow only 'fast-llm' for this tier
    const setModelsRes = await fetch(`${baseUrl}/api/admin/account-types/e2e-tier/models`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({ aliases: ['fast-llm'] }),
    });
    assert.equal(setModelsRes.status, 200);

    // 3. Create API key assigned to 'e2e-tier'
    const keyRes = await fetch(`${baseUrl}/api/keys`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({
        name: 'e2e-tier-key',
        accountTypeId: 'e2e-tier',
      }),
    });
    assert.equal(keyRes.status, 201);
    const tierKeyData = await keyRes.json();
    assert.equal(tierKeyData.accountTypeId, 'e2e-tier');

    // 4. Allowed model request must succeed
    const allowedChat = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${tierKeyData.key}`,
      },
      body: JSON.stringify({
        model: 'fast-llm',
        messages: [{ role: 'user', content: 'hello' }],
      }),
    });
    assert.equal(allowedChat.status, 200, 'Model allowed for account type must succeed');

    // 5. Published model not assigned to this tier must be blocked (HTTP 403)
    const blockedChat = await fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${tierKeyData.key}`,
      },
      body: JSON.stringify({
        model: 'smart-combo',
        messages: [{ role: 'user', content: 'hello' }],
      }),
    });
    assert.equal(blockedChat.status, 403, 'Model not in account type models must return 403 Forbidden');
    console.log('  -> PASS: tier-based model restriction strictly enforced (HTTP 403 on unassigned alias)');
  }

  // Scenario 13: Model Alias Test Endpoint
  {
    console.log('[TEST 13] Testing POST /api/model-aliases/{alias}/test...');
    const testRes = await fetch(`${baseUrl}/api/model-aliases/fast-llm/test`, {
      method: 'POST',
      headers: { Cookie: cookieHeader },
    });
    assert.equal(testRes.status, 200);
    const testData = await testRes.json();
    assert.equal(testData.status, 'ok');
    assert.equal(testData.resolved, true);
    console.log('  -> PASS: model alias test endpoint verified');
  }

  // Scenario 14: Dedicated Admin Provider Model Test & Catalog Discovery
  {
    console.log('[TEST 14] Testing POST /api/providers/{id}/test-model & catalog discovery...');
    // Test provider catalog endpoint returns models list
    const modelsRes = await fetch(`${baseUrl}/api/providers/zcode/models?cached=1`, {
      headers: { Cookie: cookieHeader },
    });
    assert.equal(modelsRes.status, 200);
    const modelsData = await modelsRes.json();
    assert.ok(Array.isArray(modelsData.models), 'models must be an array');
    assert.ok(modelsData.models.length > 0, 'models array must not be empty');

    // Test live model ping through provider test-model endpoint to mock upstream
    const provTestRes = await fetch(`${baseUrl}/api/providers/${connId}/test-model`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({ model: 'mock-raw-gpt', prompt: 'ping' }),
    });
    assert.equal(provTestRes.status, 200);
    const provTestData = await provTestRes.json();
    assert.equal(provTestData.status, 'ok');
    assert.ok(typeof provTestData.latencyMs === 'number');
    console.log('  -> PASS: provider test-model and catalog discovery verified');
  }

  // Scenario 15: Authenticated API Key Reveal, Anti-Loopback Guard & Key Rotation
  {
    console.log('[TEST 15] Testing secure API key reveal & rotation boundaries...');
    const createRes = await fetch(`${baseUrl}/api/keys`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Cookie: cookieHeader },
      body: JSON.stringify({ name: 'e2e-reveal-key' }),
    });
    assert.equal(createRes.status, 201);
    const createdKey = await createRes.json();
    assert.equal(createdKey.recoverable, true);

    // 1. Unauthenticated loopback MUST be blocked (401) even on 127.0.0.1
    const unauthReveal = await fetch(`${baseUrl}/api/keys/${createdKey.id}/reveal`, {
      method: 'POST',
    });
    assert.equal(unauthReveal.status, 401, 'Loopback reveal without session must return 401');

    // 2. Gateway API key MUST be blocked (403)
    const keyReveal = await fetch(`${baseUrl}/api/keys/${createdKey.id}/reveal`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${createdKey.key}` },
    });
    assert.equal(keyReveal.status, 403, 'API key reveal attempt must return 403');

    // 3. Authenticated dashboard session succeeds with Cache-Control: no-store
    const authReveal = await fetch(`${baseUrl}/api/keys/${createdKey.id}/reveal`, {
      method: 'POST',
      headers: { Cookie: cookieHeader },
    });
    assert.equal(authReveal.status, 200);
    assert.ok((authReveal.headers.get('cache-control') || '').includes('no-store'));
    const revealed = await authReveal.json();
    assert.equal(revealed.key, createdKey.key);

    // 4. Rotation replaces key and invalidates previous key
    const rotRes = await fetch(`${baseUrl}/api/keys/${createdKey.id}/rotate`, {
      method: 'POST',
      headers: { Cookie: cookieHeader },
    });
    assert.equal(rotRes.status, 200);
    const rotated = await rotRes.json();
    assert.ok(rotated.key.startsWith('zy_') && rotated.key !== createdKey.key);

    const oldAuthChat = await fetch(`${baseUrl}/v1/models`, {
      headers: { Authorization: `Bearer ${createdKey.key}` },
    });
    assert.equal(oldAuthChat.status, 401, 'Old key must be rejected immediately after rotation');
    console.log('  -> PASS: secure reveal, anti-loopback guard, and rotation verified');
  }

  {
    console.log('[TEST 16] Testing Magpie Bridge discovery, alias routing, and reasoning defaults...');
    const headers = { 'Content-Type': 'application/json', Cookie: cookieHeader };
    const createConnection = (data) => fetch(`${baseUrl}/api/providers`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ provider: 'magpie', authType: 'apikey', data: JSON.stringify(data) }),
    });
    assert.equal((await createConnection({ apiKey: 'mock-magpie-key' })).status, 400);
    const created = await createConnection({
      apiKey: 'mock-magpie-key',
      baseUrl: `http://127.0.0.1:${mockPort}/magpie/v1/`,
    });
    assert.equal(created.status, 201);

    const inventory = await fetch(`${baseUrl}/api/providers/magpie/models`, { headers });
    assert.equal(inventory.status, 200);
    assert.ok((await inventory.json()).models.some((model) => model.id === magpieModel && model.source === 'upstream'));

    const publish = await fetch(`${baseUrl}/api/model-aliases`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ alias: 'magpie-sol', provider: 'magpie', upstreamModel: magpieModel }),
    });
    assert.equal(publish.status, 200);

    const chat = (model, options = {}) => fetch(`${baseUrl}/v1/chat/completions`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ model, messages: [{ role: 'user', content: 'hello' }], ...options }),
    });
    assert.equal((await chat(`magpie/${magpieModel}`)).status, 403);
    const normal = await chat('magpie-sol');
    assert.equal(normal.status, 200);
    assert.equal((await normal.json()).choices[0].message.content, 'Zyrouter E2E Non-Stream OK!');
    const stream = await chat('magpie-sol', { stream: true, reasoning_effort: 'high' });
    assert.equal(stream.status, 200);
    assert.match(await stream.text(), /data: \[DONE\]/);
    assert.deepEqual(magpieRequests.map((r) => [r.model, r.reasoning_effort]), [
      [magpieModel, 'low'],
      [magpieModel, 'high'],
    ]);
  }

  console.log('================================================================');
  console.log('🎉 ALL 16 E2E PROXY & GOVERNANCE INTEGRATION SCENARIOS PASSED! 🎉');
  console.log('================================================================');
} finally {
  // Graceful teardown
  console.log('[*] Tearing down test servers and cleaning up artifacts...');
  proxyProcess.kill('SIGTERM');
  mockServer.close();

  // Wait a moment for SQLite locks to release, then delete test sqlite & key files
  await new Promise((r) => setTimeout(r, 800));
  for (const suffix of ['', '-wal', '-shm']) {
    try {
      if (existsSync(dbPath + suffix)) {
        await rm(dbPath + suffix, { force: true });
      }
    } catch {}
  }
  const sealKeyPath = path.join(__dirname, 'api-key-seal.key');
  try {
    if (existsSync(sealKeyPath)) {
      await rm(sealKeyPath, { force: true });
    }
  } catch {}
}
