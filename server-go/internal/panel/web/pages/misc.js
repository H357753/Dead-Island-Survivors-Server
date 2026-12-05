// 杂项页：没有专用页签的 11 份存档分卡片展示，只有少数几处放开可改。
//
// 这里所有面向用户的文案都只写「这是什么、改了会怎样」，
// 不写文件名、字段名、配置名——那是开发者的视角；
// 用面板改数的人只需要知道这块数据管什么。文件名留在 file 字段里，界面不显示。
'use strict';

// 字段清单只声明值得给人看的项。读写统一走 /api/saves/<文件名>：
// 那个路由已经做了 JSON 校验、备份与原子写，为这十几个小文件各开一组 Go 接口没有收益。
// 是否可改由字段上的 edit 决定，卡片徽标与筛选都从它派生，不再单独维护一份状态。
const miscFileSpecs = [
  {
    file: 'playername.json',
    title: '玩家名',
    hint: '游戏里显示的名字。留空不会改名，仍沿用原来的名字。',
    fields: [{ key: 'name', label: '名字', kind: 'text', edit: true }],
  },
  {
    file: 'bonus_box.json',
    title: '击杀奖励箱',
    hint: '每累计击杀一定数量的丧尸可以开一次箱子，每天能开的次数有上限。把「今日已开」改成 0 相当于把今天的次数重置。',
    fields: [
      { key: 'kills', label: '累计击杀', kind: 'int', edit: true },
      { key: 'openedToday', label: '今日已开', kind: 'int', edit: true },
      { key: 'openedDay', label: '计数日期', kind: 'text', edit: true },
      { key: 'lastOpened', label: '上次开启', kind: 'ts' },
    ],
  },
  {
    file: 'shop_daily.json',
    title: '每日商店',
    hint: '每天早八点换新，记录当天的免费箱与卡牌限购。把日期改成别的，等于让今天的限购立刻重置。',
    fields: [
      { key: 'day', label: '日期', kind: 'text', edit: true },
      { key: 'freeBoxes', label: '免费箱', kind: 'keys' },
      { key: 'cards', label: '卡牌限购', kind: 'keys' },
    ],
  },
  {
    file: 'shop_purchases.json',
    title: '礼包购买记录',
    hint: '记着每个礼包买过几次。删掉一条，那个礼包就能重新买。只读：礼包能不能上架还要看活动排期，只改这里不一定生效。',
    fields: [{ key: '', label: '已购记录', kind: 'rawMap' }],
  },
  {
    file: 'hero_setup.json',
    title: '出战配置',
    hint: '上次出战选的英雄、武器、消耗品和伙伴。只读：换英雄请在游戏里的准备界面选，这里改容易改成你没拥有的东西。',
    fields: [
      { key: 'heroConfigId', label: '英雄', kind: 'guid' },
      { key: 'weaponConfigId', label: '武器', kind: 'guid' },
      { key: 'consumableConfigIds', label: '消耗品', kind: 'guids' },
      { path: 'heroCompanionConfig.companionConfigId', label: '伙伴', kind: 'guid' },
      { path: 'heroCompanionConfig.playerProfileId', label: '伙伴档案', kind: 'raw' },
    ],
  },
  {
    file: 'islands_finished.json',
    title: '已通关岛屿',
    hint: '哪几座普通岛已经通关，决定「还剩几座岛」和后续解锁。教程岛不在这里。',
    fields: [{ key: 'finished', label: '通关岛', kind: 'islandList' }],
  },
  {
    file: 'island_finished.json',
    title: '教程岛通关',
    hint: '只看教程岛有没有通关，别的岛不读这一项。',
    fields: [{ key: 'finished', label: '是否通关', kind: 'bool' }],
  },
  {
    file: 'friends.json',
    title: '好友',
    hint: '好友名单。目前是固定的两个假好友，删了还会回来。',
    fields: [{ key: 'ids', label: '好友档案', kind: 'rawList' }],
  },
  {
    file: 'island_invites.json',
    title: '岛屿邀请',
    hint: '邀请好友来岛的记录，24 小时后自动失效。',
    fields: [{ key: '', label: '邀请记录', kind: 'rawMap' }],
  },
  {
    file: 'box_state.json',
    title: '新手箱子引导',
    hint: '新手期一步一步教你开箱的记录。全部重置会让引导重来一遍。',
    fields: [{ key: '', label: '引导标记', kind: 'boolMap' }],
  },
  {
    file: 'camp_rewards.json',
    title: '营地进度奖励',
    hint: '已经领过的营地等级奖励。删掉一条，那档奖励就能重新领。',
    fields: [{ key: 'granted', label: '已领取', kind: 'rawList' }],
  },
];

const miscForm = DI7D.form.create('misc');

const miscPage = {
  data: {},
  items: {},
  islands: {},
  filter: 'all',
  statusDot: null,
  statusTextEl: null,
  cardsEl: null,
  chips: [],
  // 切页很快时两次读取会并发，用序号丢弃过期响应，避免旧数据覆盖新数据。
  loadSeq: 0,
};

// 与渲染用的编辑框同源：只要有任一字段声明了 edit 就算可改。
function miscIsEditable(spec) {
  return spec.fields.some((field) => field.edit);
}

function miscFieldKey(field) {
  return field.path || field.key || '';
}

// 脏值按「文件 + 字段」定位：几个文件都有同名键，只按字段名会串档。
function miscDirtyKey(file, fieldKey) {
  return file + '|' + fieldKey;
}

function miscPickPath(obj, path) {
  return String(path).split('.').reduce((cur, key) => (cur == null ? undefined : cur[key]), obj);
}

// 与 miscPickPath 对称：字段可能落在嵌套对象里（如 heroCompanionConfig.*），
// 直接写顶层键会把路径字符串当成新字段塞进存档。
function miscSetPath(obj, path, value) {
  const keys = String(path).split('.');
  const last = keys.pop();
  let cur = obj;
  for (const key of keys) {
    if (cur[key] == null || typeof cur[key] !== 'object') cur[key] = {};
    cur = cur[key];
  }
  cur[last] = value;
}

function miscStamp(value) {
  if (!value) return '-';
  const date = new Date(Number(value));
  if (Number.isNaN(date.getTime())) return '-';
  const pad = (n) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

// 把存档里的原始值翻成中文说明；查不到的名字回退成 GUID，不编造。
function miscValueText(value, kind) {
  const asList = (x) => (Array.isArray(x) ? x : []);
  switch (kind) {
    case 'ts': return miscStamp(value);
    case 'guid': return miscPage.items[value] || (value || '-');
    case 'guids': return asList(value).map((g) => miscPage.items[g] || g).join('、') || '无';
    case 'islandList': return asList(value).map((g) => miscPage.islands[g] || g).join('、') || '无';
    case 'keys': return `${Object.keys(value || {}).length} 项`;
    case 'bool': return value === true ? '是' : value === false ? '否' : '-';
    case 'rawList': return asList(value).join('、') || '空';
    case 'rawMap': {
      // 这类数据只有内部 ID（offerId 之类），铺在界面上没有可读性；
      // 只说「有几条」，明细留给悬停提示。
      const keys = Object.keys(value || {});
      return keys.length ? `${keys.length} 条` : '空';
    }
    case 'boolMap': {
      // 同上：键是内部标记名，只统计「几项已完成」。
      const keys = Object.keys(value || {});
      if (!keys.length) return '空';
      const done = keys.filter((k) => value[k]).length;
      return `共 ${keys.length} 项，已完成 ${done} 项`;
    }
    default: return value == null || value === '' ? '-' : String(value);
  }
}

function miscRender() {
  const box = miscPage.cardsEl;
  if (!box) return;
  box.textContent = '';
  const shown = miscFileSpecs.filter((spec) => {
    if (miscPage.filter === 'edit') return miscIsEditable(spec);
    if (miscPage.filter === 'read') return !miscIsEditable(spec);
    return true;
  });
  if (!shown.length) {
    box.append(DI7D.el('div', { class: 'empty compact', text: '这个筛选下没有存档。' }));
    return;
  }
  for (const spec of shown) box.append(miscCard(spec));
}

// 只读卡片占多数，先标清楚哪些能改，免得逐个点开猜。
function miscCard(spec) {
  const editable = miscIsEditable(spec);
  const card = DI7D.el('div', { class: 'card' });

  const head = DI7D.el('div', { class: 'card-head' });
  head.append(DI7D.el('h2', { text: spec.title }));
  head.append(DI7D.el('span', { class: editable ? 'tag ok' : 'tag', text: editable ? '可改' : '只读' }));
  // 文件名只在悬停提示里给：正脸位置留给玩家看得懂的信息，
  // 排查的人把鼠标放上去照样能看到这份数据存在哪个文件。
  head.title = spec.file;
  card.append(head);

  const data = miscPage.data[spec.file];
  if (!data) {
    card.append(DI7D.el('div', {
      class: 'empty compact',
      text: '还没有这份数据，在游戏里触发对应流程后才会出现。',
    }));
    return card;
  }

  if (spec.hint) card.append(DI7D.el('p', { class: 'hint', text: spec.hint }));

  // 不再单独起一行「字段 N 项」：字段少的时候这行只有装饰作用，
  // 字段多的时候「几项」也不提供信息。直接列出来就是。
  const fields = DI7D.el('div', { class: 'form-grid' });
  for (const field of spec.fields) fields.append(miscField(spec, data, field));
  card.append(fields);
  return card;
}

function miscField(spec, data, field) {
  const fieldKey = miscFieldKey(field);
  const dirtyKey = miscDirtyKey(spec.file, fieldKey);
  const pending = miscForm.get(dirtyKey);
  const stored = field.path ? miscPickPath(data, field.path) : (field.key ? data[field.key] : data);
  const raw = pending !== undefined ? pending : stored;

  const nodes = [DI7D.el('span', { class: 'field-label', text: field.label })];
  let wrap;
  if (field.edit) {
    const input = DI7D.el('input');
    input.type = field.kind === 'int' ? 'number' : 'text';
    if (field.kind === 'int') {
      input.min = '0';
      input.step = '1';
    }
    input.value = raw == null ? '' : String(raw);
    input.dataset.dirty = '1';
    // 切筛选会重建卡片，已改未存的值要从脏值回填，否则输入框会退回旧值。
    if (pending !== undefined) input.classList.add('dirty');
    input.addEventListener('input', () => {
      const value = field.kind === 'int' ? (input.value === '' ? 0 : Number(input.value)) : input.value;
      miscForm.set(dirtyKey, value);
      input.classList.add('dirty');
    });
    nodes.push(input);
    // 用 label 包住字段：点标题也能聚焦输入框。
    wrap = DI7D.el('label', { class: 'field' }, nodes);
  } else {
    nodes.push(DI7D.el('div', { class: 'mono', text: miscValueText(raw, field.kind) }));
    wrap = DI7D.el('div', { class: 'field' }, nodes);
  }

  // 字段键名（name、kills、openedToday…）不再显示在界面上：
  // 玩家看到的中文标签已经说明了这是什么，键名只对开发者有意义。
  // 确需核对时把鼠标放在输入框上有提示。
  wrap.title = fieldKey || '整份数据';
  return wrap;
}

function miscSetFilter(filter) {
  miscPage.filter = filter;
  for (const chip of miscPage.chips) {
    chip.classList.toggle('active', chip.dataset.filter === filter);
  }
  miscRender();
}

async function miscLoad() {
  const seq = ++miscPage.loadSeq;
  miscPage.statusDot.className = 'dot';
  miscPage.statusTextEl.textContent = '加载中…';
  try {
    // 名字映射失败了也要能看数据：查不到就退回 GUID，不影响读取与编辑。
    const [items, islands] = await Promise.all([
      DI7D.api('GET', '/api/items').catch(() => null),
      DI7D.api('GET', '/api/islands').catch(() => null),
    ]);
    if (seq !== miscPage.loadSeq) return;

    const itemNames = {};
    for (const item of (items && items.items) || []) itemNames[item.guid] = item.zh || item.name;
    const islandNames = {};
    for (const island of (islands && islands.islands) || []) islandNames[island.configId] = island.name;
    miscPage.items = itemNames;
    miscPage.islands = islandNames;

    miscPage.data = {};
    miscForm.clear();

    const results = await Promise.all(miscFileSpecs.map((spec) => DI7D.api('GET', '/api/saves/' + spec.file)
      .then((r) => [spec.file, JSON.parse(r.content)])
      .catch(() => [spec.file, null])));
    if (seq !== miscPage.loadSeq) return;
    for (const [file, obj] of results) miscPage.data[file] = obj;

    miscRender();
    const missing = results.filter(([, obj]) => obj === null).length;
    const editable = miscFileSpecs.filter(miscIsEditable).length;
    miscPage.statusDot.className = missing ? 'dot bad' : 'dot on';
    miscPage.statusTextEl.textContent = missing
      ? `${miscFileSpecs.length - missing} 个文件可读（${editable} 个可改），${missing} 个缺失`
      : `${miscFileSpecs.length} 个文件 · ${editable} 个可改`;
  } catch (e) {
    if (seq !== miscPage.loadSeq) return;
    miscPage.statusDot.className = 'dot bad';
    miscPage.statusTextEl.textContent = '读取失败：' + e.message;
  }
}

// 按文件聚合再写：/api/saves 是整份覆盖，逐字段提交会互相覆盖。
async function miscSave() {
  const patchesByFile = new Map();
  for (const spec of miscFileSpecs) {
    const patches = new Map();
    for (const field of spec.fields) {
      if (!field.edit) continue;
      const key = miscFieldKey(field);
      const dirtyKey = miscDirtyKey(spec.file, key);
      if (miscForm.has(dirtyKey)) patches.set(key, miscForm.get(dirtyKey));
    }
    if (patches.size) patchesByFile.set(spec.file, patches);
  }
  if (!patchesByFile.size) return;

  const ok = await DI7D.confirm({
    title: '保存改动',
    body: `将保存 ${patchesByFile.size} 块数据。保存前会自动留一份旧数据，改错了可以找回。`,
    confirmText: '保存',
  });
  if (!ok) return;

  let written = 0;
  for (const [file, patches] of patchesByFile) {
    try {
      // 服务端运行时也在写这些文件（击杀计数、换日重置），
      // 拿页面里的旧对象整份覆盖会把期间的改动一起抹掉，所以写前必须重读再打补丁。
      const latest = JSON.parse((await DI7D.api('GET', '/api/saves/' + file)).content);
      for (const [key, value] of patches) miscSetPath(latest, key, value);
      await DI7D.api('PUT', '/api/saves/' + file, { content: JSON.stringify(latest) });
      written += 1;
    } catch (e) {
      // 提示用中文标题而不是文件名：用户认的是卡片标题，不是存档名。
      DI7D.toast('保存失败：' + e.message, 'err');
      return;
    }
  }
  miscForm.clear();
  await miscLoad();
  DI7D.toast(`已保存 ${written} 项，回到游戏刷新即可看到`, 'ok');
}

DI7D.page({
  id: 'misc',
  title: '其他数据',
  type: 'saves',
  group: '杂项',
  icon: '❖',
  desc: '玩家名、每日商店、通关记录等零散数据，部分可以直接改',
  order: 60,
  hidden: true,

  async mount({ body, actions }) {
    const status = DI7D.el('div', { class: 'status-line' });
    miscPage.statusDot = DI7D.el('span', { class: 'dot' });
    miscPage.statusTextEl = DI7D.el('span', { text: '加载中…' });
    status.append(miscPage.statusDot, miscPage.statusTextEl);

    const toolbar = DI7D.el('div', { class: 'toolbar' });
    toolbar.append(status, DI7D.el('span', { class: 'spacer' }));
    toolbar.append(DI7D.el('span', { class: 'muted', text: '改动保存前会自动留一份旧数据' }));

    const filterBar = DI7D.el('div', { class: 'toolbar' });
    const chips = DI7D.el('div', { class: 'chips' });
    const filters = [
      { id: 'all', label: '全部' },
      { id: 'edit', label: '可改' },
      { id: 'read', label: '只读' },
    ];
    for (const item of filters) {
      const chip = DI7D.el('button', { class: 'chip' + (item.id === 'all' ? ' active' : ''), text: item.label });
      chip.type = 'button';
      chip.dataset.filter = item.id;
      chip.addEventListener('click', () => miscSetFilter(item.id));
      miscPage.chips.push(chip);
      chips.append(chip);
    }
    filterBar.append(chips);

    // 存档卡片长短差很多（4 个字段 vs 1 个字段），等高网格会在矮卡下方留空，
    // 用多栏瀑布流让每列各自堆叠。
    miscPage.cardsEl = DI7D.el('div', { class: 'grid-masonry' });
    body.append(toolbar, filterBar, miscPage.cardsEl);

    const reloadBtn = DI7D.el('button', { class: 'btn', text: '重新读取', onclick: () => miscLoad() });
    const saveBtn = miscForm.button('保存改动', () => miscSave());
    actions.append(reloadBtn, saveBtn);
  },

  async enter() {
    await miscLoad();
  },
});
