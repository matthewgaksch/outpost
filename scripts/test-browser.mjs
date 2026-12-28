import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { setTimeout as delay } from 'node:timers/promises';

import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';

// Only run against a new, disposable local instance started by this test.
const root = await mkdtemp(join(tmpdir(), 'outpost-browser-'));
const base = 'http://127.0.0.1:18743';
const panel = spawn(process.argv[2] || './bin/outpost', [], {
  env: { ...process.env, OUTPOST_DATA_DIR: root, OUTPOST_HOST_DATA_DIR: root,
    OUTPOST_LISTEN: '127.0.0.1:18743', OUTPOST_SFTP_ENABLED: 'false',
    OUTPOST_DOCKER_HOST: 'unix://' + join(root, 'offline.sock') },
  stdio: 'ignore',
});
const fixture = randomUUID();
// Start Chrome after the disposable panel finishes initializing storage.
// Give slow hosted runners a fresh profile on one startup retry. Never
// retry failed browser assertions or weaken the browser sandbox.
async function startChrome() {
  for (let attempt = 0; attempt < 2; attempt++) {
    const profile = await mkdtemp(join(tmpdir(), 'outpost-chrome-'));
    const child = spawn(process.env.CHROME_BIN || 'google-chrome', [
      '--headless=new', '--remote-debugging-port=0', '--no-first-run',
      '--disable-background-networking', '--disable-dev-shm-usage',
      '--user-data-dir=' + profile, 'about:blank',
    ], { stdio: ['ignore', 'ignore', 'pipe'] });
    let log = '';
    child.stderr.on('data', data => { log = (log + data).slice(-1800); });
    let launchError;
    child.on('error', error => { launchError = error; });
    const deadline = Date.now() + 30000;
    while (!launchError && child.exitCode === null && child.signalCode === null && Date.now() < deadline) {
      const endpoint = await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '');
      if (/^\d+\n\/devtools\/browser\/.+/.test(endpoint)) return { child, profile, endpoint };
      await delay(100);
    }
    child.kill('SIGTERM');
    await delay(500);
    await rm(profile, { recursive: true, force: true, maxRetries: 4 });
    if (attempt === 1) throw Error('Chrome failed to start: ' + (launchError || log));
  }
}
let chrome;
const sockets = [];
const outcomes = [];

async function until(fn, label, maxMs = 8500) {
  let last;
  for (const deadline = Date.now() + maxMs; Date.now() < deadline;) {
    try { const value = await fn(); if (value) return value; }
    catch (err) { last = err; }
    await delay(55);
  }
  throw Error('Timed out: ' + label, { cause: last });
}

async function api(path, payload, expected, token, method = 'POST') {
  const res = await fetch(base + path, {
    method, headers: {
      ...(payload ? {'content-type':'application/json'} : {}),
      ...(token ? { authorization: 'Bearer ' + token } : {}),
    },
    ...(payload ? { body: JSON.stringify(payload) } : {}),
  });
  assert.equal(res.status, expected, path + ' HTTP status');
  return res.json();
}

function connect(url) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(url);
    sockets.push(ws);
    const pending = new Map();
    const events = [];
    let id = 0;
    ws.addEventListener('error', reject, { once: true });
    ws.addEventListener('message', ({data}) => {
      const msg = JSON.parse(data);
      if (msg.id) {
        const task = pending.get(msg.id);
        pending.delete(msg.id);
        if (msg.error) task.reject(Error(msg.error.message));
        else task.resolve(msg.result);
      } else events.push(msg);
    });
    ws.addEventListener('open', () => resolve({
      events,
      send(method, params = {}) {
        return new Promise((resolve, reject) => {
          const next = ++id;
          pending.set(next, { resolve, reject });
          ws.send(JSON.stringify({ id: next, method, params }));
        });
      },
    }), { once: true });
  });
}

let browser;
try {
  const status = await until(() => api('/api/auth/setup-status', null, 200, null, 'GET'), 'panel startup');
  await delay(200);
  assert(panel.exitCode === null && status.needs_setup, 'Requires a fresh local panel');
  if (status.needs_setup) {
    await api('/api/auth/setup', {username:'auditadmin',email:'admin@example.test',password:fixture}, 201);
  }
  const login = await api('/api/auth/login', { login:'auditadmin', password:fixture }, 200);
  const {token} = login;
  const tag = Date.now().toString().slice(-6);
  const username = 'audituser' + tag;
  const user = await api('/api/users', { username, email:username+'@example.test', password:fixture, role:'user' }, 201, token);
  const server = await api('/api/servers', {name:'Browser Smoke '+tag,game:'terraria',variant:'vanilla',version:'latest',start_now:false}, 201, token);

  chrome = await startChrome();
  const [port, path] = chrome.endpoint.trim().split('\n');
  const devtools = 'http://127.0.0.1:' + port;
  browser = await connect('ws://127.0.0.1:' + port + path);
  const [target] = await (await fetch(devtools + '/json/list')).json();
  const page = await connect(target.webSocketDebuggerUrl);
  await page.send('Page.enable');
  await page.send('Network.enable');
  await page.send('Page.addScriptToEvaluateOnNewDocument', {source: `
    window.auditSockets = [];
    window.WebSocket = class extends window.WebSocket {
      constructor(...args) { super(...args); window.auditSockets.push(this); }
    };
  `});

  async function evalUI(expression) {
    const result = await page.send('Runtime.evaluate', { expression, awaitPromise:true, returnByValue:true });
    if (result.exceptionDetails) throw Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
    return result.result.value;
  }
  async function nav(path) { await page.send('Page.navigate', {url:base + path}); }
  const text = str => evalUI('document.body.innerText.includes(' + JSON.stringify(str) + ')');
  async function signIn(user) {
    await until(() => text('Sign In'), 'sign-in form');
    await evalUI(`(() => {
      const inputs = document.querySelectorAll('form input');
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;
      [${JSON.stringify(user)}, ${JSON.stringify(fixture)}].forEach((val, i) => {
        set.call(inputs[i],val);
        inputs[i].dispatchEvent(new Event('input',{bubbles:true}));
      });
    })()`);
    await evalUI('document.querySelector("form button[type=submit]").click()');
  }
  async function check(label, fn) {
    try { await fn(); outcomes.push('PASS ' + label); }
    catch (err) { outcomes.push('FAIL ' + label + ' (' + err.message + ')'); }
  }
  async function clickCopy() {
    const point = await evalUI(`(() => {
      const button = document.querySelector('button:has(svg.lucide-copy),button:has(svg.lucide-check)');
      button.scrollIntoView({block:'center'});
      const box = button.getBoundingClientRect();
      return {x: box.x + box.width / 2,y: box.y + box.height / 2};
    })()`);
    await page.send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',clickCount:1,...point});
    await page.send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',clickCount:1,...point});
  }
  await check('Browser policy is report-only alongside enforced framing rules', async () => {
    const response = await fetch(base + '/');
    assert.match(response.headers.get('content-security-policy'), /frame-ancestors 'none'/);
    assert.match(response.headers.get('content-security-policy-report-only'), /script-src 'self'/);
    await response.body.cancel();
  });
  await nav('/');
  await check('Browser sign-in with a real backend session cookie', async () => {
    await signIn('auditadmin');
    await until(() => text(server.name), 'authenticated server listing');
    assert((await page.send('Network.getCookies',{urls:[base]})).cookies.some(c => c.httpOnly));
  });
  await check('Dashboard warns when the server has no successful backups', async () => {
    await until(() => text('No successful backups available'), 'backup warning');
  });
  await check('Dashboard resumes with a lightweight listing and a cached catalog', async () => {
    const count = path => page.events.filter(e => e.method === 'Network.requestWillBeSent' &&
      e.params.request.url === base + path).length;
    const before = count('/api/servers?summary=1');
    const catalog = count('/api/games');
    assert(before > 0 && catalog > 0);
    await evalUI("document.dispatchEvent(new Event('visibilitychange'))");
    await until(() => count('/api/servers?summary=1') > before, 'summary refresh');
    assert.equal(count('/api/games'), catalog);
  });
  await nav('/servers/' + server.id);
  await check('Authenticated console reconnect after closing the real WebSocket', async () => {
    await until(() => evalUI('window.auditSockets?.some(ws => ws.readyState === 1)'), 'open console socket');
    await until(() => text('Live'), 'live console badge');
    await evalUI('window.auditSockets.find(ws => ws.readyState === 1).close()');
    await until(() => text('Reconnecting'), 'reconnecting console badge');
    await until(() => evalUI('window.auditSockets.length >= 2 && window.auditSockets.at(-1).readyState === 1'), 'reopened console socket');
    await until(() => text('Live'), 'live console badge after reconnect');
  });
  await check('Memory breakdown renders streamed zero and unavailable counters separately', async () => {
    const stats = {
      cpu_percent: 1, memory_bytes: 1048576, memory_limit: 2147483648,
      memory_anon_bytes: 0, memory_file_bytes: 3145728, memory_charged_bytes: 4194304,
      net_rx_bytes: 0, net_tx_bytes: 0,
    };
    await evalUI(`window.auditSockets.at(-1).dispatchEvent(new MessageEvent('message', {
      data: JSON.stringify({type: 'stats', stats: ${JSON.stringify(stats)}})
    }))`);
    await until(() => text('Memory breakdown'), 'memory disclosure');
    await evalUI(`Array.from(document.querySelectorAll('summary')).find(el => el.textContent === 'Memory breakdown').click()`);
    const rows = await evalUI(`Object.fromEntries(Array.from(document.querySelectorAll('details[open] dt'),
      el => [el.textContent, el.nextElementSibling.textContent]))`);
    assert.equal(rows['Anonymous RAM'], '0 B');
    assert.equal(rows['File cache'], '3.0 MB');
    assert.equal(rows['Charged RAM'], '4.0 MB');
    assert.equal(rows.Swap, 'Unavailable');
    assert.equal(rows['Memory limit'], '2.0 GB');
  });
  await check('Clipboard copy and permission denial', async () => {
    const permission = {name:'clipboard-write',allowWithoutSanitization:true};
    await browser.send('Browser.setPermission',{origin:base,permission,setting:'granted'});
    await browser.send('Browser.setPermission',{origin:base,permission:{name:'clipboard-read',allowWithoutSanitization:true},setting:'granted'});
    await clickCopy();
    await until(() => evalUI('Boolean(document.querySelector("button:has(svg.lucide-check)"))'), 'clipboard success feedback');
    assert.match(await evalUI('navigator.clipboard.readText()'), /:\d+$/);
    for (const allowWithoutSanitization of [false,true]) {
      await browser.send('Browser.setPermission',{origin:base,permission:{name:'clipboard-write',allowWithoutSanitization},setting:'denied'});
    }
    await clickCopy();
    await until(() => text('Could not copy the address.'), 'clipboard denial feedback');
  });
  await check('Administrator can review aggregate security activity', async () => {
    await nav('/settings');
    await until(() => text('Security overview'), 'security section');
    await until(() => text('Sessions seen'), 'activity counts');
    assert(await text('Local socket'));
  });
  await check('Java Players and Minecraft tools load on demand', async () => {
    const java = await api('/api/servers', {name:'Browser Java '+tag,game:'minecraft-java',
      variant:'paper',version:'26.3',accept_eula:true,start_now:false}, 201, token);
    assert.equal(java.auto_start, false);
    await nav('/servers/' + java.id + '/players');
    await until(() => text('Total Joined'), 'Java player roster');
    await nav('/servers/' + java.id + '/tools');
    await until(() => text('Pre-generate Chunks'), 'Chunky controls');
    await until(() => text("Chunky isn't installed"), 'Chunky status');
  });
  await page.send('Network.clearBrowserCookies');
  await nav('/users');
  await check('Non-admin direct /users navigation returns to the dashboard', async () => {
    await signIn(username);
    await until(() => evalUI('location.pathname === "/" && document.querySelector("main h1")?.textContent === "Servers"'), 'redirect to dashboard');
  });
  await check('Real API 401 clears an authenticated browser session', async () => {
    await api('/api/users/' + user.id, { password:fixture+'-replaced' }, 200, token, 'PUT');
    await evalUI("document.dispatchEvent(new Event('visibilitychange'))");
    await until(() => text('Sign In'), 'sign-in form after session invalidation' , 11000);
    assert(page.events.some(event => event.method === 'Network.responseReceived' &&
      event.params.response.status === 401 && event.params.response.url === base + '/api/servers?summary=1'));
  });
} finally {
  for (const outcome of outcomes) console.log(outcome);
  for (const socket of sockets) socket.close();
  chrome?.child.kill('SIGTERM');
  panel.kill('SIGTERM');
  await delay(750);
  if (chrome) await rm(chrome.profile, { recursive: true, force: true, maxRetries: 4 });
  await rm(root, { recursive: true, force: true, maxRetries: 4 });
  if (outcomes.some(outcome => outcome.startsWith('FAIL'))) process.exitCode = 1;
}
