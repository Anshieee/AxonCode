const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { test } = require('node:test');
const vm = require('node:vm');

// 直接运行仪表盘的事件处理方法，跳过 DOM 挂载和 SSE 连接。
const context = {
  Vue: { createApp: options => ({ mount: () => options }) },
  marked: { setOptions() {} },
  localStorage: { getItem: () => null },
};
const dashboard = vm.runInNewContext(readFileSync(require.resolve('./static/app.js'), 'utf8'), context);

test('interrupt sends a JSON object like other dashboard writes', async () => {
  let request;
  context.fetch = async (url, options) => { request = { url, ...options }; };
  const app = { ...dashboard.methods, streaming: true };
  await app.interrupt();
  assert.equal(request.url, '/api/interrupt');
  assert.equal(request.method, 'POST');
  assert.equal(request.headers['Content-Type'], 'application/json');
  assert.equal(request.body, '{}');
});

for (const [name, historySize, oldSize, kind, role] of [
  ['empty', 0, 1, 'reasoning_token', 'thinking'],
  ['shorter', 1, 2, 'reasoning_token', 'thinking'],
  ['same length', 1, 1, 'reasoning_token', 'thinking'],
  ['hidden', 1, 1, 'reasoning_token', null],
  ['assistant', 1, 1, 'token', 'assistant'],
]) {
  test('session_loaded: ' + name, () => {
    const app = { ...dashboard.data(), ...dashboard.methods, scrollDown() {} };
    app.applyEvent({ kind: 'show_thinking', text: 'on' });
    if (oldSize === 2) app.applyEvent({ kind: 'user_message', text: 'question' });
    app.applyEvent({ kind, text: 'old' });
    const saved = { role: 'user', content: 'saved' };
    app.applyEvent({ kind: 'session_loaded', messages: historySize ? [{ ...saved }] : [] });
    if (!role) app.applyEvent({ kind: 'show_thinking', text: 'off' });
    app.applyEvent({ kind, text: 'ne' });
    app.applyEvent({ kind, text: 'w' });
    assert.equal(app.messages.length, historySize + (role ? 1 : 0));
    if (historySize) assert.deepEqual(app.messages[0], saved);
    if (role) assert.deepEqual({ ...app.messages.at(-1) }, { role, content: 'new' });
  });
}

for (const reconnect of [false, true]) {
  test('show_thinking: off then on' + (reconnect ? ' with reconnect' : ''), () => {
    const app = { ...dashboard.data(), ...dashboard.methods, scrollDown() {} };
    app.applyEvent({ kind: 'show_thinking', text: 'on' });
    app.applyEvent({ kind: 'reasoning_token', text: 'old' });
    app.applyEvent({ kind: 'show_thinking', text: 'off' });
    if (reconnect) {
      app.applySnapshot({ streaming: true, showThinking: false, messages: app.messages });
    }
    app.applyEvent({ kind: 'reasoning_token', text: 'hidden' });
    app.applyEvent({ kind: 'show_thinking', text: 'on' });
    app.applyEvent({ kind: 'reasoning_token', text: 'new' });
    assert.deepEqual(Array.from(app.messages, message => ({ ...message })), [
      { role: 'thinking', content: 'old' },
      { role: 'thinking', content: 'new' },
    ]);
  });
}
