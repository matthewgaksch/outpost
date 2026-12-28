import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError, api, setUnauthorizedHandler } from '../api.ts';
import { copyText } from './clipboard.ts';
import { appendUniqueById } from './lists.ts';
import { encodeServerPropertiesMotd } from './motd.ts';
import { evaluateResourceWarnings, clampCpuLimit, clampMemoryMB, memoryRows } from './resources.ts';
import { httpsUrl } from './https.ts';
import { isAllowlistedSoftwareVersion } from './versions.ts';

test('memory clamp snaps off-grid values onto the 256 MB grid', () => {
  assert.equal(clampMemoryMB(1000), 1024);
  assert.equal(clampMemoryMB(512), 512);
  assert.equal(clampMemoryMB(600), 512);
  assert.equal(clampMemoryMB(700), 768);
  assert.equal(clampMemoryMB(100), 512);
  assert.equal(clampMemoryMB(Number.NaN), 512);
});

test('cpu clamp snaps off-grid values onto half-core steps', () => {
  assert.equal(clampCpuLimit(0.7), 0.5);
  assert.equal(clampCpuLimit(1.2), 1);
  assert.equal(clampCpuLimit(1.3), 1.5);
  assert.equal(clampCpuLimit(0.1), 0.5);
});

test('software version must be allowlisted and present in the variant list', () => {
  const choices = ['1.21.4', '1.21.1'];
  assert.equal(isAllowlistedSoftwareVersion('1.21.1', choices), true);
  assert.equal(isAllowlistedSoftwareVersion('1.20.1', choices), false);
  assert.equal(isAllowlistedSoftwareVersion('../evil', choices), false);
  assert.equal(isAllowlistedSoftwareVersion('1.21.1', []), false);
});

test('modrinth urls are dropped unless they are https', () => {
  assert.equal(httpsUrl('https://modrinth.com/mod/foo'), 'https://modrinth.com/mod/foo');
  assert.equal(httpsUrl('http://modrinth.com/mod/foo'), null);
  assert.equal(httpsUrl('javascript:alert(1)'), null);
  assert.equal(httpsUrl('not a url'), null);
  assert.equal(httpsUrl(''), null);
});

test('MOTD presets encode section signs before they are stored', () => {
  const encoded = encodeServerPropertiesMotd('§b§lOutpost', '§aOnline', true);
  assert.equal(encoded.includes('§'), false);
  assert.match(encoded, /\\u00A7b\\u00A7lOutpost\\n\\u00A7aOnline/);
});

test('load-more appends drop duplicate ids', () => {
  const prev = [
    { id: 'a', action: 'one' },
    { id: 'b', action: 'two' },
  ];
  const merged = appendUniqueById(prev, [
    { id: 'b', action: 'two-again' },
    { id: 'c', action: 'three' },
  ]);
  assert.deepEqual(
    merged.map((row) => row.id),
    ['a', 'b', 'c'],
  );
  assert.equal(merged[1].action, 'two');
});

test('copyText fails when the clipboard API is missing', async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: {},
  });
  try {
    await assert.rejects(copyText('2456'), /Clipboard is not available/);
  } finally {
    if (descriptor) Object.defineProperty(globalThis, 'navigator', descriptor);
  }
});

test('a session 401 logs out and a credential 401 does not', async () => {
  const originalFetch = globalThis.fetch;
  const calls: string[] = [];
  setUnauthorizedHandler(() => {
    calls.push('logout');
  });
  globalThis.fetch = async () =>
    new Response(JSON.stringify({ error: 'unauthorized' }), {
      status: 401,
      headers: { 'Content-Type': 'application/json' },
    });
  try {
    await assert.rejects(
      () => api.me(),
      (err: unknown) => err instanceof ApiError && err.status === 401,
    );
    assert.deepEqual(calls, ['logout']);

    calls.length = 0;
    await assert.rejects(
      () => api.login({ login: 'mod', password: 'nope' }),
      (err: unknown) => err instanceof ApiError && err.status === 401,
    );
    assert.deepEqual(calls, []);
  } finally {
    setUnauthorizedHandler(null);
    globalThis.fetch = originalFetch;
  }
});

test('memory breakdown distinguishes absent counters from zero and keeps the actual limit', () => {
  const rows = memoryRows({
    cpu_percent: 0, net_rx_bytes: 0, net_tx_bytes: 0, timestamp: '',
    memory_bytes: 80, memory_anon_bytes: 0, memory_file_bytes: 90,
    memory_charged_bytes: 100, memory_limit: 500,
  });
  assert.deepEqual(rows, [
    ['Anonymous RAM', 0], ['File cache', 90], ['Charged RAM', 100],
    ['Swap', undefined], ['Memory limit', 500],
  ]);
});

test('container limits include overhead and respect the host reserve', () => {
  const input = { memoryMB: 4096, cpuLimit: 2, gameName: 'fixture', hostMemoryMB: 8192,
    hostCPUs: 8, recommended: { memoryMB: 4096, cpuCores: 2, note: '' }, overheadMB: 1024 };
  assert.equal(evaluateResourceWarnings({ ...input, otherAllocatedMemoryMB: 1536 }).length, 0);
  assert.equal(evaluateResourceWarnings({ ...input, otherAllocatedMemoryMB: 2048 })[0].level, 'warn');
  assert.equal(evaluateResourceWarnings({ ...input, otherAllocatedMemoryMB: 3328 })[0].level, 'danger');
});
