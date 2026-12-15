import './style.css';
/* 应用内图标与 exe 图标同源,交给 Vite 打包并取到最终 URL */
import iconUrl from '../icon.ico';

/* 直接走 Wails 注入的 window.go / window.runtime,不依赖生成的绑定文件,
   这样改动 Go 侧方法后不需要先跑一次绑定生成。 */
const api = () => window.go.main.App;
const rt = () => window.runtime;

const el = (id) => document.getElementById(id);

el('appIcon').src = iconUrl;

const state = {
  files: [],
  outputDir: '',
  running: false,
  total: 0,
  done: 0,
};

const STATUS_TEXT = {
  pending: '待处理',
  running: '处理中',
  ok: '成功',
  failed: '失败',
  skipped: '已跳过',
};

/* 自绘标题栏的图标(原生标题栏已通过 Frameless 去掉) */
const ICON_MAX = '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">'
  + '<rect x="0.5" y="0.5" width="9" height="9" fill="none" stroke="currentColor"/></svg>';
const ICON_RESTORE = '<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">'
  + '<path d="M2.5 2.5V0.5h7v7h-2" fill="none" stroke="currentColor"/>'
  + '<rect x="0.5" y="2.5" width="7" height="7" fill="none" stroke="currentColor"/></svg>';

/* ---------------- 工具 ---------------- */

function fmtSize(bytes) {
  if (!bytes) return '-';
  const units = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  let v = bytes;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

let toastTimer = null;
function toast(msg, kind = '') {
  const t = el('toast');
  t.textContent = msg;
  t.className = `toast ${kind === 'ok' ? 'toast-ok' : kind === 'bad' ? 'toast-bad' : ''}`;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add('hidden'), 4200);
}

/* ---------------- 渲染 ---------------- */

function renderList() {
  const body = el('fileBody');
  const table = el('fileTable');
  const empty = el('emptyState');

  el('fileCount').textContent = `${state.files.length} 个文件`;

  if (!state.files.length) {
    table.classList.add('hidden');
    empty.classList.remove('hidden');
    body.innerHTML = '';
    return;
  }
  table.classList.remove('hidden');
  empty.classList.add('hidden');

  body.innerHTML = state.files.map((f) => `
    <tr data-id="${escapeAttr(f.id)}">
      <td>
        <div class="fname">${escapeHtml(f.name)}</div>
        <div class="fpath">${escapeHtml(f.path)}</div>
      </td>
      <td class="muted">${fmtSize(f.size)}</td>
      <td><span class="tag tag-${f.status}">${STATUS_TEXT[f.status] || f.status}</span></td>
      <td class="msg ${f.status === 'failed' ? 'msg-bad' : ''}">${escapeHtml(f.message || '')}</td>
      <td><button class="icon-btn" data-remove="${escapeAttr(f.id)}" title="移除">×</button></td>
    </tr>
  `).join('');
}

function updateRow(item) {
  const idx = state.files.findIndex((f) => f.id === item.id);
  if (idx >= 0) state.files[idx] = item;
  else state.files.push(item);
  renderList();
}

function escapeHtml(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => (
    { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]
  ));
}
function escapeAttr(s) { return escapeHtml(s); }

function setEnv(ok, text) {
  const pill = el('envPill');
  pill.className = `pill ${ok ? 'pill-ok' : 'pill-bad'}`;
  el('envText').textContent = text;
}

function setRunning(running) {
  state.running = running;
  el('btnStart').disabled = running;
  el('btnAddFiles').disabled = running;
  el('btnAddFolder').disabled = running;
  el('btnClear').disabled = running;
  el('btnCancel').classList.toggle('hidden', !running);
  el('progressWrap').classList.toggle('hidden', !running);
}

function setProgress(done, total) {
  state.done = done;
  state.total = total;
  const pct = total ? Math.round((done / total) * 100) : 0;
  el('progressBar').style.width = `${pct}%`;
  el('progressText').textContent = `${done} / ${total}`;
}

/* ---------------- 环境 ---------------- */

async function refreshEnv() {
  try {
    const env = await api().Environment();
    if (env.qqMusicRunning) {
      setEnv(true, `已连接 QQ 音乐 · PID ${env.pid}`);
    } else {
      setEnv(false, env.error || '未检测到 QQ 音乐进程');
    }
  } catch (e) {
    setEnv(false, '无法读取环境信息');
  }
}

async function probe() {
  const btn = el('btnProbe');
  btn.disabled = true;
  btn.textContent = '检测中…';
  try {
    const info = await api().Probe();
    if (info.ok) {
      const fnCount = Object.keys(info.functions || {}).length;
      toast(`解密链路可用 · ${info.arch} · 已定位 ${fnCount} 个函数`, 'ok');
    } else {
      toast(info.message || '检测未通过', 'bad');
    }
  } catch (e) {
    toast(`检测失败: ${e}`, 'bad');
  } finally {
    btn.disabled = false;
    btn.textContent = '环境检测';
  }
}

/* ---------------- 文件 ---------------- */

async function addFiles() {
  try {
    const files = await api().PickFiles();
    if (files) { state.files = files; renderList(); }
  } catch (e) { toast(`添加失败: ${e}`, 'bad'); }
}

async function addFolder() {
  try {
    const files = await api().PickFolder(el('chkRecursive').checked);
    if (files) { state.files = files; renderList(); }
  } catch (e) { toast(`${e}`, 'bad'); }
}

async function clearFiles() {
  state.files = await api().ClearFiles();
  renderList();
}

async function removeFile(id) {
  state.files = await api().RemoveFile(id);
  renderList();
}

async function pickOutput() {
  try {
    const dir = await api().PickOutputDir();
    if (dir) el('outputDir').value = dir;
  } catch (e) { toast(`选择目录失败: ${e}`, 'bad'); }
}

/* ---------------- 批次 ---------------- */

async function start() {
  const outputDir = el('outputDir').value.trim();
  if (!outputDir) { toast('请先选择输出目录', 'bad'); return; }

  try {
    setRunning(true);
    setProgress(0, state.files.length);
    await api().Start({
      outputDir: outputDir,
      overwrite: el('chkOverwrite').checked,
    });
  } catch (e) {
    setRunning(false);
    toast(`${e}`, 'bad');
  }
}

async function cancel() {
  await api().Cancel();
  toast('已请求取消');
}

/* ---------------- 自绘标题栏 ---------------- */

async function syncMaximised() {
  try {
    const max = await rt().WindowIsMaximised();
    const btn = el('btnMax');
    btn.innerHTML = max ? ICON_RESTORE : ICON_MAX;
    btn.title = max ? '向下还原' : '最大化';
    btn.setAttribute('aria-label', btn.title);
  } catch (e) { /* 忽略 */ }
}

function bindWindowControls() {
  el('btnMax').innerHTML = ICON_MAX;

  el('btnMin').onclick = () => rt().WindowMinimise();
  el('btnMax').onclick = () => {
    rt().WindowToggleMaximise();
    setTimeout(syncMaximised, 150);
  };
  el('btnClose').onclick = () => api().QuitApp();

  // 双击标题栏切换最大化;落在按钮/胶囊上时不触发
  el('topbar').addEventListener('dblclick', (e) => {
    if (e.target.closest('.win-controls, .btn, .pill')) return;
    rt().WindowToggleMaximise();
    setTimeout(syncMaximised, 150);
  });

  // 最大化状态也可能被系统快捷键或拖拽贴边改变,靠 resize 事件回同步
  let timer = null;
  window.addEventListener('resize', () => {
    clearTimeout(timer);
    timer = setTimeout(syncMaximised, 80);
  });
}

/* ---------------- 事件 ---------------- */

function bindEvents() {
  bindWindowControls();

  el('btnProbe').onclick = probe;
  el('btnAddFiles').onclick = addFiles;
  el('btnAddFolder').onclick = addFolder;
  el('btnClear').onclick = clearFiles;
  el('btnPickOut').onclick = pickOutput;
  el('btnStart').onclick = start;
  el('btnCancel').onclick = cancel;

  el('btnOpenOut').onclick = () => {
    const dir = el('outputDir').value.trim();
    if (dir) api().OpenPath(dir);
  };

  el('fileBody').addEventListener('click', (ev) => {
    const id = ev.target?.dataset?.remove;
    if (id) removeFile(id);
  });

  rt().EventsOn('file:update', (item) => {
    updateRow(item);
    const finished = state.files.filter((f) => ['ok', 'failed', 'skipped'].includes(f.status)).length;
    setProgress(finished, state.total || state.files.length);
  });

  rt().EventsOn('batch:done', (summary) => {
    setRunning(false);
    setProgress(summary.ok + summary.failed + summary.skipped, summary.total || state.files.length);
    toast(summary.message || '批次结束', summary.failed ? 'bad' : 'ok');
    refreshEnv();
  });

  // 拖放文件或文件夹到窗口即可加入列表
  if (rt().OnFileDrop) {
    rt().OnFileDrop((_x, _y, paths) => {
      if (!paths || !paths.length) return;
      api().AddPaths(paths).then((files) => {
        if (files) { state.files = files; renderList(); }
      }).catch((e) => toast(`添加失败: ${e}`, 'bad'));
    });
  }
}

/* ---------------- 启动 ---------------- */

async function init() {
  bindEvents();

  try {
    const def = await api().DefaultOutputDir();
    el('outputDir').value = def;
    api().SetOutputDir(def);
  } catch (e) { /* 忽略 */ }

  // 命令行参数或启动时已加入的文件
  try {
    const existing = await api().Files();
    if (existing && existing.length) state.files = existing;
  } catch (e) { /* 忽略 */ }

  await refreshEnv();
  renderList();
  setRunning(false);
  syncMaximised();
}

/* Wails 注入 window.go 需要一点时间,等它出现再初始化 */
(function waitForBridge(attempt = 0) {
  if (window.go && window.runtime) { init(); return; }
  if (attempt > 100) { toast('无法连接到应用后端', 'bad'); return; }
  setTimeout(() => waitForBridge(attempt + 1), 30);
})();
