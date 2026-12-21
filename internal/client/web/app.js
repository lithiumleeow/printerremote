'use strict';

const $ = id => document.getElementById(id);
const statuses = new Map(Object.entries({
  queued: '排队中', printing: '处理中', submitted: '已提交', failed: '失败',
  canceled: '已取消', expired: '已过期', unknown: '待核实'
}));

let state, selectedFile, timer, toastTimer, jobSnapshot, destSnapshot;
let busy = false;
let refreshing = null;
let selectedDestination = '';

function node(tag, text, cls) {
  const el = document.createElement(tag);
  if (text) el.textContent = text;
  if (cls) el.className = cls;
  return el;
}

function showError(id, text) {
  $(id).hidden = !text;
  $(id).textContent = text || '';
}

function toast(message) {
  clearTimeout(toastTimer);
  $('toast').textContent = message;
  $('toast').hidden = false;
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 4800);
}

async function api(path, body) {
  const headers = { 'X-PrintBridge': '1' };
  const options = { headers, cache: 'no-store' };
  if (body !== undefined) {
    options.method = 'POST';
    if (body instanceof FormData) options.body = body;
    else if (body !== null) {
      headers['Content-Type'] = 'application/json';
      options.body = JSON.stringify(body);
    }
  }
  let reply;
  try {
    reply = await fetch('/api/' + path, options);
  } catch {
    throw new Error('无法连接本机客户端，请检查印桥是否正在运行。');
  }
  if (!reply.ok) throw new Error((await reply.text()).trim() || '操作失败，请稍后重试。');
  if (body === undefined) return reply.json();
}

function refresh() {
  if (refreshing) return refreshing;
  clearTimeout(timer);
  refreshing = (async () => {
    try {
      const next = await api('state');
      const first = !state;
      state = next;
      $('loading').hidden = true;
      if (first && !state.config.configured) openSettings();
      else if ($('setup').hidden) dashboard();
    } catch (err) {
      if (state) state.online = false;
      $('connection').textContent = '连接失败';
      $('connection').classList.remove('online');
      showError('error', err.message);
      $('print').disabled = true;
    } finally {
      refreshing = null;
      if ($('setup').hidden) timer = setTimeout(refresh, 4000);
    }
  })();
  return refreshing;
}

async function syncAfterChange() {
  if (refreshing) await refreshing;
  await refresh();
}

function dashboard() {
  $('dashboard').hidden = false;
  $('header-actions').hidden = false;
  $('connection').textContent = state.online ? '中转已连接' : '中转离线';
  $('connection').classList.toggle('online', state.online);
  showError('error', state.error);
  $('device').querySelector('span').textContent = state.config.name + ' · 共享 ' + (state.config.printers || []).length + ' 台';
  renderPrinters();
  renderJobs();
}

function deviceLabels() {
  const labels = new Map();
  const counts = new Map();
  for (const { name } of state.devices || []) counts.set(name, (counts.get(name) || 0) + 1);
  for (const { id, name } of state.devices || []) {
    const suffix = counts.get(name) > 1 ? ' · ' + id.slice(0, 8) : '';
    labels.set(id, name + suffix + (id === state.config.id ? '（本机）' : ''));
  }
  return labels;
}

function renderPrinters() {
  const choices = [];
  const labels = deviceLabels();
  for (const device of state.devices || []) {
    for (const printer of device.printers || []) {
      const online = Date.now() / 1000 - device.lastSeen <= 45;
      const label = printer + ' · ' + labels.get(device.id);
      choices.push({ online, value: JSON.stringify([device.id, printer]), label });
    }
  }
  choices.sort((a, b) => Number(b.online) - Number(a.online) || a.label.localeCompare(b.label, 'zh-CN'));
  const snapshot = JSON.stringify(choices);
  const dest = $('dest');
  if (destSnapshot !== snapshot && !busy) {
    const previous = selectedDestination;
    dest.replaceChildren();
    if (!choices.length) dest.add(new Option('暂无共享打印机', ''));
    else {
      const restore = choices.some(choice => choice.value === previous);
      if (!restore && (previous || choices.length > 1)) dest.add(new Option('请选择打印机', ''));
      for (const { online, value, label } of choices) {
        dest.add(new Option(label + (online ? '' : '（离线）'), value));
      }
      if (restore) dest.value = previous;
      if (dest.value) selectedDestination = dest.value;
    }
    dest.dataset.empty = String(!choices.length);
    destSnapshot = snapshot;
  }
  updateControls();
}

function ippSettings(id, printer) {
  const enabled = state?.ipp && id && /^[a-f0-9]{32}$/.test(id) && printer;
  $('ipp').hidden = !enabled;
  if (!enabled) return;
  // Keep the queue name stable and shell-safe, even for non-Latin printer names.
  let hash = 2166136261;
  for (const byte of new TextEncoder().encode(printer)) hash = Math.imul(hash ^ byte, 16777619);
  const queue = 'PrintBridge_' + id.slice(0, 8) + '_' + (hash >>> 0).toString(16);
  const segment = encodeURIComponent(printer).replace(/'/g, '%27');
  const address = 'ipp://localhost:18631/printers/' + id + '/' + segment;
  $('address').value = address;
  $('command').value = "lpstat -p " + queue + " 2>/dev/null || sudo lpadmin -p " + queue + " -E -v '" + address + "' -m everywhere -o printer-is-shared=false";
  $('queue-help').textContent = '添加后，在系统打印窗口选择 ' + queue + '。';
}

function updateControls() {
  const dest = $('dest');
  const copies = $('copies').valueAsNumber;
  const empty = dest.dataset.empty === 'true';
  const [deviceId, printer] = dest.value ? JSON.parse(dest.value) : [];
  const device = (state?.devices || []).find(d => d.id === deviceId);
  const online = state?.online && device && Date.now() / 1000 - device.lastSeen <= 45;
  $('dest-hint').className = online ? 'note online' : 'note warn';
  $('dest-hint').textContent = !state?.online ? '请先连接中转服务。'
    : empty ? '请在连接打印机的电脑上打开印桥，在设置中勾选共享。'
    : !device ? (selectedDestination ? '原打印机已停止共享，请重新选择。' : '请按设备名称选择要使用的打印机。')
    : online ? '设备在线' : '设备离线，任务将在队列中等待，最长 24 小时。';
  ippSettings(device?.id, printer);
  windowsPanel(device?.id, printer);
  $('copies').disabled = $('pick').disabled = $('remove').disabled = $('settings').disabled = $('device').disabled = busy;
  dest.disabled = busy || empty || queueBusy;
  if (queueBusy) $('settings').disabled = $('device').disabled = true;
  $('less').disabled = busy || copies <= 1;
  $('more').disabled = busy || copies >= 99;
  $('print').disabled = busy || !selectedFile || !state?.online || !device || !$('copies').validity.valid;
  $('print').querySelector('span').textContent = busy ? '正在发送…' : device && !online ? '加入打印队列' : '发送打印';
}

function renderJobs() {
  const jobs = state.jobs || [];
  const labels = deviceLabels();
  const snapshot = JSON.stringify([jobs, state.online, [...labels]]);
  if (snapshot === jobSnapshot) return;
  jobSnapshot = snapshot;
  $('empty').hidden = !!jobs.length;
  $('disclaimer').hidden = !jobs.length;
  $('jobs').replaceChildren();
  for (const job of jobs) {
    const item = node('article', '', 'job');
    const doc = node('div');
    const timestamp = new Date(job.createdAt * 1000).toLocaleString('zh-CN', {hour12: false});
    doc.append(node('strong', job.title), node('small', timestamp + ' · 来自 ' + job.sender));
    const dest = node('div', job.printer);
    dest.append(node('small', '接收端 · ' + (labels.get(job.deviceId) || job.deviceId.slice(0, 8))));
    const status = statuses.has(job.status) ? job.status : 'unknown';
    const end = node('div', '', 'end');
    end.append(node('span', statuses.get(status), 'badge ' + status));
    if (status === 'queued') {
      const cancel = node('button', '取消', 'link');
      cancel.disabled = !state.online;
      cancel.onclick = async () => {
        cancel.disabled = true;
        try {
          await api('cancel/' + encodeURIComponent(job.id), null);
          toast('已取消打印任务');
        } catch (err) { toast(err.message); }
        finally { cancel.disabled = false; await syncAfterChange(); }
      };
      end.append(cancel);
    }
    item.append(doc, dest, node('div', job.copies + ' 份'), end);
    if (job.message || status === 'unknown') {
      item.append(node('p', job.message || '请在对端核实打印结果，避免重复打印。', 'detail'));
    }
    $('jobs').append(item);
  }
}

function choose(file) {
  if (busy) return;
  $('file').value = '';
  if (file && (!/\.pdf$/i.test(file.name) || !file.size || file.size > 25 * 1024 * 1024)) {
    toast('请选择 25 MB 以内的非空 PDF 文件。');
    return;
  }
  selectedFile = file;
  $('chosen').hidden = !file;
  $('pick').hidden = !!file;
  $('filename').textContent = file?.name || '';
  $('size').textContent = file ? (file.size < 1048576 ? Math.ceil(file.size / 1024) + ' KB' : (file.size / 1048576).toFixed(2) + ' MB') : '';
  updateControls();
}

$('pick').onclick = () => $('file').click();
$('file').onchange = e => { if (e.target.files.length) choose(e.target.files[0]); };
$('remove').onclick = () => choose(null);
document.ondragover = document.ondrop = e => e.preventDefault();
$('drop').ondragover = () => $('drop').classList.add('over');
$('drop').ondragleave = () => $('drop').classList.remove('over');
$('drop').ondrop = e => {
  $('drop').classList.remove('over');
  const files = e.dataTransfer.files;
  if (files.length !== 1) return toast('一次请选择一个 PDF 文件。');
  choose(files[0]);
};
$('dest').onchange = () => {
  selectedDestination = $('dest').value;
  updateControls();
};
$('copies').oninput = updateControls;
$('more').onclick = () => { $('copies').stepUp(); updateControls(); };
$('less').onclick = () => { $('copies').stepDown(); updateControls(); };
$('composer').onsubmit = async e => {
  e.preventDefault();
  if ($('print').disabled) return;
  const [device, printer] = JSON.parse($('dest').value);
  const data = new FormData();
  data.append('deviceId', device);
  data.append('printer', printer);
  data.append('copies', $('copies').value);
  data.append('file', selectedFile);
  busy = true;
  updateControls();
  try {
    await api('jobs', data);
    busy = false;
    $('copies').value = 1;
    choose(null);
    toast('已加入打印队列');
  } catch (err) { toast(err.message); }
  finally {
    busy = false;
    renderPrinters();
    await syncAfterChange();
  }
};

function checked() {
  return Array.from($('local').querySelectorAll(':checked'), el => el.value);
}

function localPrinters(names, error, selected) {
  names = names || [];
  $('local').replaceChildren();
  if (error) $('local').append(node('p', error, 'note warn'));
  else if (!names.length) $('local').append(node('p', '未检测到本机打印机，可直接使用其他电脑共享的打印机。', 'note'));
  for (const printer of new Set([...names, ...selected])) {
    const label = node('label');
    const input = node('input');
    input.type = 'checkbox';
    input.value = printer;
    input.checked = selected.includes(printer);
    label.append(input, node('span', printer + (names.includes(printer) ? '' : '（当前未检测到）')));
    $('local').append(label);
  }
}

function clearCredentials() {
  for (const btn of document.querySelectorAll('.reveal')) {
    const field = $(btn.getAttribute('aria-controls'));
    field.type = 'password';
    field.value = '';
    btn.setAttribute('aria-pressed', 'false');
  }
}

function openSettings() {
  clearTimeout(timer);
  const config = state.config;
  const first = !config.configured;
  $('setup').hidden = false;
  $('dashboard').hidden = $('header-actions').hidden = true;
  $('close').hidden = first;
  $('setup-title').textContent = first ? '连接两台电脑' : '连接与共享';
  $('save').textContent = first ? '保存并连接' : '保存设置';
  showError('error', '');
  showError('config-error', '');
  $('url').value = config.url || '';
  $('name').value = config.name || '';
  clearCredentials();
  $('token').required = $('secret').required = first;
  if (!first) {
    $('token').placeholder = $('secret').placeholder = '留空保留原值';
    $('key-note').textContent = '更换密钥后请同步修改另一台电脑。旧密钥加密的排队任务将无法解密。';
  }
  localPrinters(state.local, state.printerError, config.printers || []);
  if (first && !state.local?.length && !state.printerError) $('scan').click();
  window.scrollTo(0, 0);
}

$('settings').onclick = $('device').onclick = openSettings;
$('close').onclick = () => {
  clearCredentials();
  $('setup').hidden = true;
  dashboard();
  syncAfterChange();
};
$('scan').onclick = async () => {
  $('scan').disabled = true;
  if (!$('local').querySelector('input')) {
    $('local').replaceChildren(node('p', '正在检测打印机…', 'note'));
  }
  try {
    const data = await api('local');
    localPrinters(data.local, data.printerError, checked());
  } catch (err) {
    localPrinters(state.local, err.message, checked());
  }
  finally { $('scan').disabled = false; }
};
$('url').oninput = () => {
  const changed = $('url').value.trim().replace(/\/+$/, '') !== state.config.url;
  $('token').required = !state.config.configured || changed;
  if (state.config.configured) $('token').placeholder = changed ? '更改服务地址需重新输入令牌' : '留空保留原值';
};
for (const btn of document.querySelectorAll('.reveal')) {
  btn.onclick = () => {
    const field = $(btn.getAttribute('aria-controls'));
    field.type = field.type === 'password' ? 'text' : 'password';
    btn.setAttribute('aria-pressed', String(field.type === 'text'));
  };
}
$('generate').onclick = () => {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  $('secret').value = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
  $('secret').focus();
  toast('已生成新密钥，请先复制并妥善保管。');
};
async function copy(field) {
  if (!field.value) return toast('请先输入或生成文件密钥。');
  try {
    await navigator.clipboard.writeText(field.value);
    toast('已复制到剪贴板');
  } catch {
    field.focus();
    field.select();
    toast('无法自动复制，请手动复制。');
  }
}
$('copy').onclick = () => copy($('secret'));
$('copy-ipp').onclick = () => copy($('address'));
$('copy-command').onclick = () => copy($('command'));
$('config').onsubmit = async e => {
  e.preventDefault();
  if ($('fields').disabled) return;
  showError('config-error', '');
  const settings = {
    name: $('name').value.trim(), url: $('url').value.trim(), printers: checked(),
    token: $('token').value, secret: $('secret').value
  };
  $('fields').disabled = true;
  try {
    await api('config', settings);
    clearCredentials();
    $('setup').hidden = true;
    $('loading').hidden = false;
    toast('设置已保存');
    await syncAfterChange();
  } catch (err) { showError('config-error', err.message); }
  finally { $('fields').disabled = false; }
};
$('refresh').onclick = async () => {
  $('refresh').disabled = true;
  await refresh();
  $('refresh').disabled = false;
  if (state?.online) toast('打印记录已更新');
};

let queueBusy = false;
let queueSnapshot;
function windowsPanel(deviceId, printer) {
  const win = state?.windows;
  $('windows').hidden = !win;
  if (!win) return;
  if ($('destination').parentNode !== $('win-select')) {
    $('dashboard').classList.add('native');
    $('win-select').prepend($('destination'));
    $('pdf-options').hidden = false;
  }
  $('pdf-dest').textContent = deviceId ? '发送至 ' + $('dest').selectedOptions[0].textContent : '请先在上方选择目标打印机。';
  const labels = deviceLabels();
  const snapshot = JSON.stringify([win, deviceId, printer, state.online, queueBusy, [...labels]]);
  if (queueSnapshot === snapshot) return;
  queueSnapshot = snapshot;
  const installed = win.queues.find(q => q.deviceId === deviceId && q.printer === printer);
  const allowed = deviceId && deviceId !== state.config.id && !printer.startsWith('印桥 - ');
  const add = $('add-win');
  add.disabled = !allowed || queueBusy || !state.online || !!win.startupError;
  add.textContent = installed ? '检查并修复' : '添加到 Windows';
  $('win-target').textContent = deviceId && !allowed ? '添加系统打印机需要选择另一台电脑共享的实体打印机。' : '';
  add.onclick = () => queueAction({action:'add', deviceId, printer});
  showError('win-error', [win.startupError, win.printError, win.uploadError].filter(Boolean).join(' · '));
  $('queue-progress').hidden = !queueBusy;
  const list = $('win-list');
  list.replaceChildren();
  for (const q of win.queues) {
    const row = node('div', '', 'pair');
    const info = node('div', q.name);
    info.append(node('p', '接收端 · ' + (labels.get(q.deviceId) || q.deviceId.slice(0,8)), 'note'));
    const remove = node('button', '移除', 'link');
    remove.disabled = queueBusy;
    remove.onclick = () => {
      if (confirm('从本机移除 “' + q.name + '”？已发送的任务不会撤回。')) {
        queueAction({action:'remove', deviceId:q.deviceId, printer:q.printer});
      }
    };
    row.append(info, remove);
    list.append(row);
  }
  for (const id of win.pending) {
    const row = node('div', '', 'pair');
    const sending = id === win.sending;
    row.append(node('span', '本机任务 ' + id.slice(0,8) + (sending ? ' · 正在上传' : ' · 等待上传')));
    const discard = node('button', '停止重试', 'link');
    discard.disabled = sending || queueBusy;
    discard.onclick = () => {
      if (confirm('删除本机待发送副本？如果中转已经接收，请另外检查打印记录。')) queueAction({action:'discard', id});
    };
    row.append(discard);
    list.append(row);
  }
}

async function queueAction(body) {
  if (queueBusy) return;
  queueBusy = true;
  showError('queue-error','');
  updateControls();
  try {
    await api('windows', body);
    toast(body.action === 'add' ? '已配置，可在应用内按 Ctrl+P 打印' : '操作完成');
  } catch (err) { showError('queue-error', err.message); }
  finally {
    queueBusy = false;
    updateControls();
    await syncAfterChange();
  }
}

refresh();
