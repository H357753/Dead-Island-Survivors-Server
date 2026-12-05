// 玩法页：27 个玩法参数按后端分组展示，逐项校验后单条写回配置接口。
'use strict';

const configForm = DI7D.form.create('config');

// 分组、范围、是否接入都由 /api/config 的数据层决定，前端不维护第二份清单。
const configPage = {
  fields: [],
  inputs: new Map(),
  statusDot: null,
  statusTextEl: null,
  groupsEl: null,
  // 切页很快时两次读取会并发，用序号丢弃过期响应，避免旧数据覆盖新数据。
  loadSeq: 0,
};

function configFieldById(id) {
  return configPage.fields.find((field) => field.id === id);
}

// 范围来自 JSON 的 min/max；Go 的 omitempty 会省掉取值 0 的边界，所以缺失按「无该边界」处理。
function configRangeError(field, value) {
  if (!field || field.kind === 'bool') return '';
  if (typeof value !== 'number' || !Number.isFinite(value)) return '不是有效数字';
  if (field.kind === 'int' && !Number.isInteger(value)) return '需要整数';
  if (field.min !== undefined && value < field.min) return `不能小于 ${field.min}`;
  if (field.max !== undefined && value > field.max) return `不能大于 ${field.max}`;
  return '';
}

function configMetaText(field) {
  const parts = [];
  if (field.unit) parts.push(field.unit);
  if (field.kind === 'bool') parts.push('开启 / 关闭');
  if (field.min !== undefined && field.max !== undefined) parts.push(`可填 ${field.min}~${field.max}`);
  else if (field.min !== undefined) parts.push(`不小于 ${field.min}`);
  else if (field.max !== undefined) parts.push(`不大于 ${field.max}`);
  // 「未接入」是内部说法：对玩家来说就是「改了也没用」，直接这么说。
  if (!field.implemented) parts.push('改了不生效');
  return parts.join(' · ');
}

function configClearRow(id) {
  const record = configPage.inputs.get(id);
  if (!record) return;
  if (record.input) record.input.classList.remove('dirty');
  record.metaErr.textContent = '';
  record.metaErr.classList.add('hide');
}

function configRender() {
  const box = configPage.groupsEl;
  if (!box) return;
  box.textContent = '';
  configPage.inputs.clear();
  const groups = new Map();
  for (const field of configPage.fields) {
    if (!groups.has(field.group)) groups.set(field.group, []);
    groups.get(field.group).push(field);
  }
  for (const [group, fields] of groups) box.append(configGroupCard(group, fields));
}

function configGroupCard(group, fields) {
  const card = DI7D.el('div', { class: 'card' });
  const head = DI7D.el('div', { class: 'card-head' });
  head.append(DI7D.el('h2', { text: group }));
  const off = fields.filter((field) => !field.implemented).length;
  head.append(DI7D.el('span', {
    class: 'card-sub',
    // 「几项不生效」比「几项未接入」更好懂：前者说结果，后者说实现状态。
    text: `${fields.length} 项${off ? ` · ${off} 项改了不生效` : ''}`,
  }));
  card.append(head);

  const list = DI7D.el('div', { class: 'grid' });
  for (const field of fields) list.append(configRow(field));
  card.append(list);
  return card;
}

function configRow(field) {
  const row = DI7D.el('div', { class: 'field' });

  // 参数名用 div 而不是 span：.field > span 是弱化说明文字，标题需要正常字重。
  const title = DI7D.el('div', { class: 'field-label', text: field.name });
  if (field.risk === 'high') {
    const flag = DI7D.el('span', { class: 'tag bad', text: '改动影响大' });
    flag.title = '这一项和游戏的显示或存档进度绑得比较紧，改之前先看上面的说明';
    title.append(' ', flag);
  }
  if (!field.implemented) {
    // 不生效的项必须写明原因，否则会让人以为改了就生效。
    const flag = DI7D.el('span', { class: 'tag', text: field.reason || '改了不生效' });
    flag.title = field.note || '这一项由游戏自己决定，改这里没有效果';
    title.append(' ', flag);
  }
  row.append(title);

  if (field.desc) row.append(DI7D.el('span', { text: field.desc }));
  if (field.note) {
    // 强耦合与未接入的说明是风险信息，用警示色包一层，值改错时用户能看见。
    if (field.risk === 'high' || !field.implemented) {
      row.append(DI7D.el('span', {}, [DI7D.el('span', { class: 'risk-text', text: field.note })]));
    } else {
      row.append(DI7D.el('span', { text: field.note }));
    }
  }

  const meta = DI7D.el('em', { class: 'field-hint' });
  meta.append(document.createTextNode(configMetaText(field)));
  const metaErr = DI7D.el('span', { class: 'risk-text hide', text: '' });
  meta.append(metaErr);

  if (field.kind === 'bool') {
    // 勾选框会被 .field input 的输入框样式撑成方块，这里用分段按钮保持行内观感。
    const seg = DI7D.el('div', { class: 'seg' });
    const on = DI7D.el('button', { class: 'seg-btn', text: '开启' });
    const off = DI7D.el('button', { class: 'seg-btn', text: '关闭' });
    on.type = 'button';
    off.type = 'button';
    on.disabled = !field.implemented;
    off.disabled = !field.implemented;
    const paint = (value) => {
      on.classList.toggle('active', value === true);
      off.classList.toggle('active', value === false);
    };
    paint(field.value);
    const pick = (next) => {
      if (!field.implemented) return;
      paint(next);
      if (next === field.value) configForm.delete(field.id);
      else configForm.set(field.id, next);
    };
    on.addEventListener('click', () => pick(true));
    off.addEventListener('click', () => pick(false));
    seg.append(on, off);
    row.append(seg);
    configPage.inputs.set(field.id, { input: null, metaErr });
  } else {
    const input = DI7D.el('input');
    input.type = 'number';
    input.step = field.kind === 'float' ? '0.01' : '1';
    if (field.min !== undefined) input.min = String(field.min);
    if (field.max !== undefined) input.max = String(field.max);
    input.value = field.value == null ? '' : String(field.value);
    input.dataset.dirty = '1';
    input.disabled = !field.implemented;
    input.addEventListener('input', () => {
      const n = Number(input.value);
      // 空串或非法数字是输入途中的中间态，不能拿它覆盖已有脏值。
      if (input.value === '' || Number.isNaN(n)) return;
      const value = field.kind === 'int' ? Math.trunc(n) : n;
      if (value === field.value) {
        // 改回原值就撤销脏值，否则会一直提示未保存，保存时还多写一次。
        configForm.delete(field.id);
        input.classList.remove('dirty');
      } else {
        configForm.set(field.id, value);
        input.classList.add('dirty');
      }
      const err = configRangeError(field, value);
      metaErr.textContent = err ? ` · ${err}` : '';
      metaErr.classList.toggle('hide', !err);
    });
    row.append(input);
    configPage.inputs.set(field.id, { input, metaErr });
  }

  row.append(meta);
  return row;
}

async function configLoad() {
  const seq = ++configPage.loadSeq;
  configPage.statusDot.className = 'dot';
  configPage.statusTextEl.textContent = '加载中…';
  try {
    const data = await DI7D.api('GET', '/api/config');
    if (seq !== configPage.loadSeq) return;
    configPage.fields = data.fields || [];
    configPage.inputs.clear();
    configForm.clear();
    configRender();
    const off = configPage.fields.filter((field) => !field.implemented).length;
    configPage.statusDot.className = 'dot on';
    configPage.statusTextEl.textContent = `共 ${configPage.fields.length} 项，${off} 项改了不生效`;
  } catch (e) {
    if (seq !== configPage.loadSeq) return;
    configPage.statusDot.className = 'dot bad';
    configPage.statusTextEl.textContent = '读取失败：' + e.message;
  }
}

async function configSave() {
  const entries = [];
  configForm.each((id, value) => entries.push([id, value]));
  if (!entries.length) return;

  // 服务端也会校验，但本地先拦一次，省掉确认弹窗和写到一半才失败。
  for (const [id, value] of entries) {
    const field = configFieldById(id);
    const err = configRangeError(field, value);
    if (err) {
      DI7D.toast(`${field ? field.name : id}：${err}`, 'err');
      return;
    }
  }

  const ok = await DI7D.confirm({
    title: '保存玩法设置',
    body: `将保存 ${entries.length} 项设置。保存前会自动留一份旧数据；改动要重启服务端后才生效。`,
    confirmText: '写入',
    danger: true,
  });
  if (!ok) return;

  let written = 0;
  for (const [id, value] of entries) {
    try {
      // 写操作的 data 是 {changed, backup, restart}，改后的字段值在 changed 里。
      const res = await DI7D.api('PUT', '/api/config', { id, value });
      const field = configFieldById(id);
      if (field && res.changed) field.value = res.changed.value;
      // 成功一项就撤销一项：中途失败时剩下的脏值还留在表单里，用户能接着改完再存。
      configForm.delete(id);
      configClearRow(id);
      written += 1;
    } catch (e) {
      DI7D.toast(`第 ${written + 1} 项失败：${e.message}`, 'err');
      return;
    }
  }
  configForm.clear();
  configPage.statusDot.className = 'dot on';
  configPage.statusTextEl.textContent = `已保存 ${written} 项，重启服务端后生效`;
  DI7D.toast(`已保存 ${written} 项，重启服务端后生效`, 'ok');
}

DI7D.page({
  id: 'config',
  title: '玩法',
  type: 'config',
  group: '玩法',
  icon: '⚙',
  desc: '27 项玩法设置，按节奏、尸群、袭击与损失、奖励与事件、手提箱分组',
  order: 40,
  hidden: true,

  async mount({ body, actions }) {
    const status = DI7D.el('div', { class: 'status-line' });
    configPage.statusDot = DI7D.el('span', { class: 'dot' });
    configPage.statusTextEl = DI7D.el('span', { text: '加载中…' });
    status.append(configPage.statusDot, configPage.statusTextEl);

    const toolbar = DI7D.el('div', { class: 'toolbar' });
    toolbar.append(status, DI7D.el('span', { class: 'spacer' }));
    toolbar.append(DI7D.el('span', {
      class: 'muted',
      text: '改完需要重启服务端才生效；标着「改了不生效」的项由游戏自己决定，改这里没有效果。',
    }));
    body.append(toolbar);

    // 参数分组卡片高度差最大（8 项 vs 3 项），等高网格会让短的那组下方空一大片，
    // 改多栏瀑布流。分组本身仍有固定顺序：按列自上而下、从左到右。
    configPage.groupsEl = DI7D.el('div', { class: 'grid-masonry' });
    body.append(configPage.groupsEl);

    const reloadBtn = DI7D.el('button', { class: 'btn', text: '重新读取', onclick: () => configLoad() });
    const saveBtn = configForm.button('保存改动', () => configSave());
    actions.append(reloadBtn, saveBtn);
  },

  async enter() {
    await configLoad();
  },
});
