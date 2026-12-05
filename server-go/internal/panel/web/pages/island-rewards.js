// 岛屿页的「⑤ 尸群奖励」栏位：把原来的独立页并进岛屿配置页。
//
// 为什么并入：方案里 ④宝箱参数 与 ⑤尸群奖励 是同一座岛相邻的两项，而且要求
// 「④⑤联动设计」——关掉的箱子不该在⑤里被抽中、⑤里改的箱子参数要去④看爆率。
// 分成两个页面时，这个联动只能靠跳转，用户要在两页之间来回确认同一座岛。
//
// 与④的分工（两者都在 islands.json，但改的是不同的东西）：
//   ④ 宝箱参数   → box_data.json，箱子「开出什么」（卡数/资源/爆率），按岛分档
//   ⑤ 尸群奖励   → islands.json.rewards，尸群「掉什么」，按任务类型 × 难度档
//
// 概率语义（方案第 16 行）：一个箱子被拖进来 → 必得、不显示概率；
// 多个箱子 → 每个都要配「掉落概率」，合计 ≤100（不足 100 表示有概率不掉箱）。
// 这与④里的「爆率」是两件事，界面用词刻意分开：这里叫「掉落概率」。
'use strict';

(() => {
  const D = window.DI7D;
  if (!D) throw new Error('island-rewards.js 必须在 core.js 之后加载');

  // 四档是「任务难度档」（tier 0~3），不是任务类型。
  // 档位卡只显示档名，不写「哪类尸群掉落」这类说明：四档并排时那行小字
  // 反而让人以为「困难/极难」也有尸群掉落（实际只有掠夺与救人两类尸群取档）。
  // 取档规则统一在下面的提示行里讲一次，不再逐档重复。
  const TIERS = [
    { key: 'easy', name: '简单' },
    { key: 'medium', name: '普通' },
    { key: 'hard', name: '困难' },
    { key: 'boss', name: '极难' },
  ];

  // 只保留会展示的任务类型：OnslaughtMission（限时突袭）已进 HIDDEN_KINDS。
  const GROUP_META = {
    CampMission: { usage: '营地尸群 · 按任务档位取列' },
    LootMission: { usage: '侧任务 · 收集补给' },
    SurvivorMission: { usage: '侧任务 · 营救幸存者' },
    ReactivateMission: { usage: '侧任务 · 重启设施' },
  };

  // 首领击杀奖励表服务端没有结算入口，留在 islands.json 但不展示。
  // 限时突袭（OnslaughtMission）本身也走事件兜底、不是常驻奖励表，按要求一并隐藏。
  const HIDDEN_KINDS = new Set(['BossKill', 'OnslaughtMission']);

  // 死亡岛（Island_1）的营救幸存者奖励表不展示：这一座岛的救人任务奖励
  // 按要求隐去，其它岛照常显示——所以它是「按岛隐藏」而不是进 HIDDEN_KINDS。
  // 用 index 而不是中文名匹配：岛名会随本地化改动，index 是稳定的。
  const HIDDEN_KINDS_BY_ISLAND = {
    1: new Set(['SurvivorMission']),
  };

  let state = null;
  let refs = null;

  function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
  }

  /* ---------- 取数 ---------- */

  async function load(configId) {
    if (!configId) return null;
    const data = await D.api('GET', '/api/islands/' + encodeURIComponent(configId) + '/rewards');
    state.data = data;
    state.tutorial = !!data.tutorial;
    return data;
  }

  function visibleGroups() {
    // 按岛隐藏的那一份：拿当前岛的 index 去查，查不到就是空集合。
    const byIsland = HIDDEN_KINDS_BY_ISLAND[(state.data && state.data.index) || -1] || new Set();
    return ((state.data && state.data.groups) || [])
      .filter((g) => !HIDDEN_KINDS.has(g.kind) && !byIsland.has(g.kind));
  }

  /* ---------- 渲染 ---------- */

  // render 重绘整个⑤。岛屿切换、拖拽写回、概率写回之后都调它。
  function render(host) {
    if (host) refs.host = host;
    if (!refs || !refs.host) return;
    const host2 = refs.host;
    host2.textContent = '';
    // 整块重建后旧引用指向已移除的节点，必须清掉：
    // 留着它，任务卡上的「批量改这类」会去操作一个不在文档里的折叠区，
    // 表现是按钮点了没反应（页面切岛、写回后都会重绘）。
    refs.bulk = null;
    if (!state.data) {
      host2.append(D.components.state('empty', '没有读到奖励表', { compact: true }));
      return;
    }
    if (state.tutorial) {
      host2.append(el('div', 'empty compact', '教程岛奖励走固定奖励表，这里只读。'));
    }

    // 提示：拖拽源在④，不在这一节内置奖励池。
    //
    // 为什么不再放一个 itemPicker：方案要的是「把④的宝箱拖到⑤的档位」，
    // 两个栏位在同一页相邻，再塞一个全局物品池会出现两个拖拽源，
    // 用户不知道该从哪个拖。货币/消耗品这类非箱子奖励仍可从那个池子加，
    // 但入口统一到④的货架之外——这里只给一句说明，不重复铺一个池。
    host2.append(el('p', 'hint',
      '拖拽源在上方「宝箱参数」：把箱子卡片拖到下面任意档位格里，'
      + '就代表这座岛的该任务、该难度会掉这个箱子。'));
    // 档位与尸群类型的对应关系必须写出来，否则四档并排会被读成「同一批掉落的四选一」。
    host2.append(el('p', 'hint',
      '营地尸群按类型固定取档：掠夺尸群用「简单」，救人尸群用「普通」。'
      + '「困难 / 极难」是营地任务链的档位，不是尸群掉落——所以那两格的数值'
      + '不会出现在尸群战利品里（例如救人尸群不带金属）。'));

    // 批量折叠区放在最前，但默认收起、只占一行标题，不抢正文的注意力。
    refs.bulk = bulkCard();
    host2.append(refs.bulk);

    for (const g of visibleGroups()) {
      host2.append(kindCard(g));
    }
  }

  /* ---------- 批量修改 ---------- */

  // 批量卡只提交「规则」，新值由服务端算（见 handleRewardBulk）。
  // 为什么不在前端算好一整批数字再提交：那样预览与实际写入会变成两份逻辑，
  // 迟早出现「预览 250、写进去 240」这种无法对账的偏差。
  const BULK_RULES = [
    { key: 'linear', name: '线性递增', hint: '起始值 + 步长 × 档位序号（简单=0 … 极难=3）' },
    { key: 'geometric', name: '等比递增', hint: '起始值 × 倍率^档位序号' },
    { key: 'constant', name: '固定值', hint: '四档都写成同一个值' },
  ];

  // 批量折叠区的展开状态存本地：用过的人希望保持打开，没用过的不希望它挡路。
  const BULK_OPEN_KEY = 'di7d.rewards.bulkOpen';

  // kindLabel 取分组的官方中文名。优先用后端给的 group.label（唯一权威，
  // 见 quests.go 的 rewardLabels），查不到才回落到 kind 本身，不在前端另存一份表。
  function kindLabel(kind) {
    const g = ((state.data && state.data.groups) || []).find((x) => x.kind === kind);
    return (g && g.label) || kind;
  }

  function bulkCard() {
    // 批量修改是「跨任务类型的全局操作」，不该常驻在页面正脸：
    // 它和下面的任务类型卡是两种粒度，一展开就压过真正的奖励数据，
    // 而且自带一个「任务类型」下拉，与下方按类型分好的卡片语义重叠。
    // 所以收进一个默认折叠的 details：标题只占一行，需要时才展开。
    const wrap = document.createElement('details');
    wrap.className = 'bulk-fold';
    // 记住展开状态：用户用过一次之后希望它保持打开，没用过的希望它一直别挡路。
    try {
      wrap.open = window.localStorage.getItem(BULK_OPEN_KEY) === '1';
    } catch (e) { /* 无存储权限时用默认收起 */ }
    wrap.addEventListener('toggle', () => {
      try {
        window.localStorage.setItem(BULK_OPEN_KEY, wrap.open ? '1' : '0');
      } catch (e) { /* 忽略 */ }
    });

    const summary = document.createElement('summary');
    summary.append(el('b', null, '批量修改'));
    summary.append(el('span', 'card-sub', '按规则一次性生成数值，先预览再应用'));
    wrap.append(summary);

    const card = el('div', 'bulk-body');
    wrap.append(card);

    const bar = el('div', 'bulk-bar');
    // 范围：任务类型 / 档位 / 类别，三者是「与」关系；留空表示不限。
    const kindSel = document.createElement('select');
    kindSel.className = 'styled';
    kindSel.append(opt('', '全部任务类型'));
    for (const k of ['CampMission', 'LootMission', 'SurvivorMission', 'ReactivateMission']) {
      kindSel.append(opt(k, kindLabel(k)));
    }
    const tierSel = document.createElement('select');
    tierSel.className = 'styled';
    tierSel.append(opt('', '全部档位'));
    for (const t of TIERS) tierSel.append(opt(t.key, t.name));
    const catSel = document.createElement('select');
    catSel.className = 'styled';
    catSel.append(opt('', '全部类别'));
    for (const c of ['货币', '箱子', '消耗品', '武器', '陷阱', '英雄', '船部件']) {
      catSel.append(opt(c, c));
    }
    bar.append(field('任务类型', kindSel), field('档位', tierSel), field('类别', catSel));
    card.append(bar);

    const bar2 = el('div', 'bulk-bar');
    const ruleSel = document.createElement('select');
    ruleSel.className = 'styled';
    for (const r of BULK_RULES) ruleSel.append(opt(r.key, r.name));
    const startInput = numInput('0');
    const stepInput = numInput('0');
    const capInput = numInput('1000000');
    stepInput.value = '1';
    bar2.append(field('规则', ruleSel), field('起始值', startInput),
      field('步长/倍率', stepInput), field('上限', capInput));
    card.append(bar2);

    const bar3 = el('div', 'bulk-bar');
    const valBox = checkbox('数量', true);
    const chanceBox = checkbox('掉落概率', false);
    const applyBtn = el('button', 'btn', '应用到已匹配的格子');
    applyBtn.type = 'button';
    applyBtn.disabled = true;
    const hint = el('span', 'card-sub', '');
    bar3.append(valBox.label, chanceBox.label, applyBtn, hint);
    card.append(bar3);

    const ruleHint = el('p', 'hint', '');
    card.append(ruleHint);
    const previewBox = el('div', 'bulk-preview');
    card.append(previewBox);

    let lastPreview = null;

    const ruleText = () => {
      const r = BULK_RULES.find((x) => x.key === ruleSel.value);
      return r ? r.hint : '';
    };
    ruleHint.textContent = ruleText();

    const buildRule = (dryRun) => ({
      kind: kindSel.value,
      tier: tierSel.value,
      category: catSel.value,
      type: ruleSel.value,
      start: Number(startInput.value) || 0,
      step: Number(stepInput.value) || 0,
      cap: Number(capInput.value) || 0,
      targetValue: valBox.input.checked,
      targetChance: chanceBox.input.checked,
      dryRun,
    });

    // 预览：一次 dryRun 请求，把 before/after 摊开给用户看。
    const doPreview = async () => {
      previewBox.textContent = '';
      applyBtn.disabled = true;
      lastPreview = null;
      if (!valBox.input.checked && !chanceBox.input.checked) {
        hint.textContent = '至少勾选「数量」或「掉落概率」';
        return;
      }
      hint.textContent = '计算中…';
      try {
        const res = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
          bulk: buildRule(true),
        });
        const r = (res && res.data) || res || {};
        const changes = r.changes || [];
        lastPreview = r;
        if (!changes.length) {
          hint.textContent = r.skipped || '没有命中的格子';
          return;
        }
        hint.textContent = `命中 ${changes.length} 格` + (r.skipped ? ` · ${r.skipped}` : '');
        previewBox.append(previewTable(changes));
        applyBtn.disabled = false;
      } catch (e) {
        hint.textContent = e.message;
      }
    };

    applyBtn.addEventListener('click', async () => {
      if (!lastPreview || !lastPreview.changes || !lastPreview.changes.length) return;
      const n = lastPreview.changes.length;
      const ok = await D.confirm({
        title: '应用批量修改',
        body: `将修改 ${n} 个格子，保存前会自动备份 islands.json。改完需重启服务端才生效。`,
        okText: '应用',
      });
      if (!ok) return;
      applyBtn.disabled = true;
      try {
        const res = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
          bulk: buildRule(false),
        });
        // 批量接口回的 data 是 {changes,saved}，不是奖励视图，不能当 state.data。
        // 写完必须重新拉一次视图，否则卡片上的数字还是旧的。
        const saved = ((res && res.data) || res || {}).saved || n;
        await load(state.configId);
        render();
        if (refs.onSaved) refs.onSaved();
        D.toast(`已写入 ${saved} 格`, 'ok');
      } catch (e) {
        D.toast(e.message, 'err');
        applyBtn.disabled = false;
      }
    });

    ruleSel.addEventListener('change', () => { ruleHint.textContent = ruleText(); doPreview(); });
    for (const node of [kindSel, tierSel, catSel, startInput, stepInput, capInput]) {
      node.addEventListener('change', doPreview);
    }
    for (const box of [valBox, chanceBox]) {
      box.input.addEventListener('change', doPreview);
    }

    // 点某张任务类型卡时，把批量范围自动带到那个类型：
    // 用户的动作是「我要改这类任务的数值」，还得再去下拉里重选一遍是多余的一步。
    wrap.scopeTo = (kind) => {
      kindSel.value = kind || '';
      doPreview();
    };

    return wrap;
  }

  // previewTable 把改动清单摊成表：任务 / 物品 / 档位 / 改哪个字段 / 前 → 后。
  function previewTable(changes) {
    const wrap = el('div', 'table-wrap');
    const tbl = el('table', 'tbl edit-tbl');
    tbl.innerHTML = '<thead><tr><th>任务</th><th>物品</th><th>档位</th>'
      + '<th class="num">字段</th><th class="num">原值</th><th class="num">新值</th></tr></thead>';
    const tb = document.createElement('tbody');
    // 只显示前 40 行：预览是给人确认规则的，不是用来逐条读几百行的。
    for (const c of changes.slice(0, 40)) {
      const tr = document.createElement('tr');
      tr.append(el('td', null, kindLabel(c.kind)));
      tr.append(el('td', null, c.name || c.guid));
      tr.append(el('td', null, (TIERS.find((t) => t.key === c.tier) || {}).name || c.tier));
      tr.append(el('td', 'num', c.field === 'chance' ? '概率' : '数量'));
      tr.append(el('td', 'num', String(c.before)));
      tr.append(el('td', 'num', String(c.after)));
      tb.append(tr);
    }
    tbl.append(tb);
    wrap.append(tbl);
    if (changes.length > 40) {
      wrap.append(el('p', 'hint', `仅显示前 40 行，共 ${changes.length} 行`));
    }
    return wrap;
  }

  function opt(value, text) {
    const o = document.createElement('option');
    o.value = value;
    o.textContent = text;
    return o;
  }

  function field(label, node) {
    const label2 = el('label', 'bulk-field');
    label2.append(el('span', null, label), node);
    return label2;
  }

  function numInput(value) {
    const input = document.createElement('input');
    input.className = 'cell-input bulk-num';
    input.type = 'number';
    input.min = '0';
    input.step = '1';
    input.value = value;
    return input;
  }

  function checkbox(text, checked) {
    const label = el('label', 'bulk-field');
    const input = document.createElement('input');
    input.type = 'checkbox';
    input.checked = checked;
    label.append(input, document.createTextNode(text));
    return { label, input };
  }

  // boxesInTier 数某档里「有数量的箱子」有几条：方案要求单箱子不显示概率。
  // 与后端 missionRewardsFrom 的判定同一条口径（只看有数量的），否则界面上
  // 显示了概率、后端却不按概率抽。
  // tier 传档位 key（easy/medium/hard/boss），不是档位对象——奖励条目的数值
  // 就存在这些同名字段上，传对象会让 it[tier] 永远是 undefined。
  function boxesInTier(group, tierKey) {
    return (group.items || []).filter((it) => it.isBox && (it[tierKey] || 0) > 0);
  }

  function tierChanceSum(group, tierKey) {
    return boxesInTier(group, tierKey).reduce((n, it) => n + (it.chance || 0), 0);
  }

  function kindCard(group) {
    const card = el('div', 'reward-kind-card');
    const head = el('div', 'reward-kind-head');
    head.append(el('b', null, group.label || group.kind));
    const meta = (GROUP_META[group.kind] || {}).usage || '';
    if (meta) head.append(el('span', 'card-sub', meta));
    head.append(el('span', 'spacer'));
    // 点标题区 = 「我要批量改这一类任务」，把批量区的范围直接带过来。
    // 只绑在标题行而不是整张卡：卡片里全是输入框与拖放格，
    // 整卡可点会让「改一个数字」和「切批量范围」混在一起。
    const bulkBtn = el('button', 'btn mini', '批量改这类');
    bulkBtn.type = 'button';
    bulkBtn.title = `按规则批量修改「${group.label || group.kind}」的数值`;
    bulkBtn.addEventListener('click', () => {
      if (!refs.bulk) return;
      // 展开折叠区并带上类型，用户不必再去下拉里重选一遍。
      refs.bulk.open = true;
      try { window.localStorage.setItem(BULK_OPEN_KEY, '1'); } catch (e) { /* 忽略 */ }
      refs.bulk.scopeTo(group.kind);
      refs.bulk.scrollIntoView({ block: 'nearest' });
    });
    head.append(bulkBtn);
    card.append(head);

    const cols = el('div', 'reward-tier-cols');
    for (const tier of TIERS) {
      cols.append(tierColumn(group, tier));
    }
    card.append(cols);
    return card;
  }

  // tierColumn 是某任务类型某难度档的一格。
  //
  // 这一格是**拖放目标**：从④宝箱参数拖下来的箱子落在这里，
  // 就代表「这个任务类型这一档会掉这个箱子」。方案原话是
  // 「一个箱子被拖到栏位则不显示概率，多个则允许修改获得概率」——
  // 所以概率输入框的单位是「这一格里的每个箱子各自一条」，不是整格一个。
  function tierColumn(group, tier) {
    const tierKey = tier.key;
    const col = el('div', 'reward-tier-col');
    col.dataset.kind = group.kind;
    col.dataset.tier = tierKey;

    const head = el('div', 'reward-tier-head');
    head.append(el('b', null, tier.name));
    col.append(head);

    const boxCount = boxesInTier(group, tierKey).length;
    const sum = tierChanceSum(group, tierKey);
    const list = el('div', 'reward-tier-list');

    const rows = (group.items || []).filter((it) => (it[tierKey] || 0) > 0);
    if (!rows.length) {
      list.append(el('div', 'tier-empty', '把④里的箱子拖到这里'));
    }
    for (const it of rows) {
      list.append(rewardRow(group, tierKey, boxCount, it));
    }
    col.append(list);

    // 概率汇总：只在「多个箱子」时才有意义。
    //
    // 三种状态要分清，否则文案会和后端口径打架：
    //   全为 0   → 后端按等概率必抽一个（老数据没配概率的情形），不是说「不掉」
    //   合计<100 → 掷点可能落在空隙里，有概率不掉箱子
    //   合计>100 → 配置错误，后端会拒绝保存，这里提前标红
    const foot = el('div', 'reward-chance-sum');
    if (boxCount > 1) {
      const bad = sum > 100;
      if (sum === 0) {
        foot.append(el('span', 'card-sub', '未配概率 · 按等概率抽其中一个'));
      } else if (bad) {
        foot.append(el('span', 'risk-text', `掉落概率合计 ${sum}% · 超过 100%`));
      } else if (sum < 100) {
        foot.append(el('span', 'card-sub', `掉落概率合计 ${sum}% · 有 ${100 - sum}% 概率不掉箱子`));
      } else {
        foot.append(el('span', 'card-sub', '掉落概率合计 100% · 必定掉一个箱子'));
      }
    } else if (boxCount === 1) {
      foot.append(el('span', 'card-sub', '只有一个箱子 · 必定掉落'));
    }
    col.append(foot);

    bindDrop(col, group, tierKey);
    return col;
  }

  /* bindDrop 让一个档位格接收拖放。
     拖拽源有两个：④宝箱参数的卡片（本岛启用的箱子），以及奖励池里的其它物品
     （货币/消耗品等——它们不是箱子，永远必得，不参与抽签）。
     两者都用 text/plain 传 guid，所以这里不必区分来源，只按 guid 判断是不是箱子。 */
  function bindDrop(col, group, tierKey) {
    col.addEventListener('dragover', (ev) => {
      if (state.tutorial) return;
      ev.preventDefault();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'copy';
      col.classList.add('dragover');
    });
    col.addEventListener('dragleave', () => col.classList.remove('dragover'));
    col.addEventListener('drop', async (ev) => {
      if (state.tutorial) return;
      ev.preventDefault();
      col.classList.remove('dragover');
      let guid = '';
      if (ev.dataTransfer) {
        guid = ev.dataTransfer.getData('application/x-di7d-item')
          || ev.dataTransfer.getData('application/x-di7d-card')
          || ev.dataTransfer.getData('text/plain')
          || '';
      }
      if (!guid) return;
      await addToTier(group, tierKey, guid);
    });
  }

  // addToTier 把物品加到某档。箱子与其它物品走同一条 op=add，
  // 区别只在后面的「要不要配概率」——箱子可能被抽签，其它永远必得。
  async function addToTier(group, tierKey, guid) {
    const pool = (state.data && state.data.pool) || [];
    const item = pool.find((x) => x.guid === guid);
    const name = (item && item.name) || guid;
    const tierName = (TIERS.find((t) => t.key === tierKey) || {}).name || tierKey;
    const amount = await D.components.askNumber({
      title: `添加到「${group.label || group.kind} · ${tierName}」`,
      hint: `「${name}」的数量`,
      def: 1,
      okText: '添加',
    });
    if (amount === null) return;
    try {
      const data = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
        op: 'add', kind: group.kind, guid, tier: tierKey, amount,
      });
      // 写接口回的是 {changed, backup, restart, data:奖励视图}，
      // 视图在 res.data；取 res 本身会让奖励表在写完后变成 undefined。
      state.data = (data && data.data) || data;
      render();
      if (refs.onSaved) refs.onSaved();
      D.toast(`已把「${name}」加到 ${tierName}`, 'ok');
    } catch (e) {
      D.toast(e.message, 'err');
    }
  }

  // rewardRow 画一条奖励。tierKey 是档位键（easy/medium/hard/boss），
  // boxCount 是这一档里有数量的箱子条数——决定要不要给概率输入框。
  function rewardRow(group, tierKey, boxCount, it) {
    const row = el('div', 'reward-item-row');
    if (it.isBox) {
      const disabled = state.view && state.view.boxEnabled
        && state.view.boxEnabled[it.guid] === false;
      const name = el('span', 'reward-item-name', it.name || it.config || it.guid);
      if (disabled) {
        name.classList.add('reward-item-off');
        name.title = '这个箱子在本岛已停用（在④宝箱参数里重新启用即可），不会参与抽签';
      }
      row.append(name);

      // 数量
      row.append(qtyInput(group, tierKey, it));

      // 概率：只有「该档 ≥2 个箱子」才给。单个箱子必得，显示一个概率框
      // 只会让用户以为可以调（方案明确要求不显示）。
      if (boxCount > 1) {
        const wrap = el('label', 'reward-chance-field');
        const inp = document.createElement('input');
        inp.type = 'number';
        inp.min = '0';
        inp.max = '100';
        inp.step = '1';
        inp.className = 'cell-input reward-chance-input';
        inp.value = String(it.chance || 0);
        inp.title = '这个箱子被抽中的概率（百分比），同一档合计不能超过 100';
        inp.disabled = state.tutorial || disabled;
        inp.addEventListener('change', () => {
          const v = Number(inp.value);
          if (!Number.isInteger(v) || v < 0 || v > 100) {
            D.toast('掉落概率要填 0~100 的整数', 'err');
            inp.value = String(it.chance || 0);
            return;
          }
          saveChances(group, tierKey, it, v);
        });
        wrap.append(el('span', 'muted', '%'), inp);
        row.append(wrap);
      }
      if (disabled) row.append(el('span', 'tag warn', '本岛已停用'));
    } else {
      // 非箱子（金钱/卡牌/幸存者…）永远必得，不参与抽签。
      row.append(el('span', 'reward-item-name', it.name || it.config || it.guid));
      row.append(qtyInput(group, tierKey, it));
    }

    // 移除：从这一档里拿掉整条奖励（四档一起删，与 op=remove 的语义一致）。
    // 放在行尾而不是悬停才显形——这一格里的条目本来就少，隐藏起来只会让
    // 用户以为不能删。
    const del = el('button', 'btn mini reward-item-remove', '×');
    del.type = 'button';
    del.title = '从这一档移除（只影响当前难度档）';
    del.disabled = state.tutorial;
    del.addEventListener('click', () => removeItem(group, tierKey, it));
    row.append(del);
    return row;
  }

  // removeItem 清掉「这一个档位」里这条奖励的数量，其余三档不受影响。
  //
  // 四个难度档是四个独立的抽奖盒：在 Easy 格里点「×」不该把 Hard/Boss 的同名
  // 条目一起删掉（早先就是那样，删除整条）。
  async function removeItem(group, tierKey, it) {
    const name = it.name || it.config || it.guid;
    const tierName = (TIERS.find((t) => t.key === tierKey) || {}).name || tierKey;
    const ok = await D.confirm({
      title: '移除奖励',
      body: `从「${group.label || group.kind} · ${tierName}」里移除「${name}」？`
        + '只影响这一档，其他难度档不变。',
      confirmText: '移除',
    });
    if (!ok) return;
    try {
      const data = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
        op: 'remove', kind: group.kind, guid: it.guid, tier: tierKey,
      });
      // 写接口回的是 {changed, backup, restart, data:奖励视图}，
      // 视图在 res.data；取 res 本身会让奖励表在写完后变成 undefined。
      state.data = (data && data.data) || data;
      render();
      if (refs.onSaved) refs.onSaved();
      D.toast(`已移除「${name}」`, 'ok');
    } catch (e) {
      D.toast(e.message, 'err');
    }
  }

  function qtyInput(group, tierKey, it) {
    const inp = document.createElement('input');
    inp.type = 'number';
    inp.min = '0';
    inp.step = '1';
    inp.className = 'cell-input reward-qty-input';
    inp.value = String(it[tierKey] || 0);
    inp.title = '这一档的发放数量';
    inp.disabled = state.tutorial;
    inp.addEventListener('change', () => {
      const v = Number(inp.value);
      if (!Number.isInteger(v) || v < 0) {
        D.toast('数量要填非负整数', 'err');
        inp.value = String(it[tierKey] || 0);
        return;
      }
      saveQty(group.kind, it.guid, tierKey, v);
    });
    return inp;
  }

  /* ---------- 写操作 ---------- */

  async function saveQty(kind, guid, tier, value) {
    try {
      const data = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
        items: [{ kind, guid, tier, value }],
      });
      // 写接口回的是 {changed, backup, restart, data:奖励视图}，
      // 视图在 res.data；取 res 本身会让奖励表在写完后变成 undefined。
      state.data = (data && data.data) || data;
      render();
      if (refs.onSaved) refs.onSaved();
      D.toast('已保存', 'ok');
    } catch (e) {
      D.toast(e.message, 'err');
      render();
    }
  }

  // saveChances 提交同一档里所有箱子的概率。
  //
  // 为什么整档一起发：校验是「合计 ≤100」，只发一个的话，把 50 改成 60
  // 在合计 110 时就过不了——而用户其实是想「A 60 / B 40」。
  // 整档提交让「此消彼长」的调整能一次成功。
  async function saveChances(group, tierKey, changed, value) {
    const boxes = boxesInTier(group, tierKey);
    const edits = boxes.map((b) => ({
      kind: group.kind,
      guid: b.guid,
      tier: tierKey,
      chance: b.guid === changed.guid ? value : (b.chance || 0),
    }));
    try {
      const data = await D.api('PUT', '/api/islands/' + encodeURIComponent(state.configId) + '/rewards', {
        chances: edits,
      });
      // 写接口回的是 {changed, backup, restart, data:奖励视图}，
      // 视图在 res.data；取 res 本身会让奖励表在写完后变成 undefined。
      state.data = (data && data.data) || data;
      render();
      if (refs.onSaved) refs.onSaved();
      D.toast('掉落概率已保存', 'ok');
    } catch (e) {
      D.toast(e.message, 'err');
      render();
    }
  }

  /* ---------- 对外接口 ---------- */

  // create 造一个⑤的实例并挂到 host 上。
  //   opts.islandConfigId 当前岛
  //   opts.view          岛屿页的 view（读 boxEnabled 判断本岛停用）
  //   opts.onSaved       写回后的回调（岛屿页用它刷新状态行）
  D.components.islandRewards = {
    async mount(host, opts) {
      const o = opts || {};
      state = { data: null, tutorial: false, configId: o.islandConfigId || '', view: o.view || null };
      refs = { host, onSaved: o.onSaved };
      if (!o.islandConfigId) {
        host.textContent = '';
        host.append(D.components.state('empty', '没有选中岛屿', { compact: true }));
        return null;
      }
      try {
        await load(o.islandConfigId);
        render();
        return { el: host };
      } catch (e) {
        host.textContent = '';
        host.append(D.components.state('error', '读取尸群奖励失败：' + e.message, { compact: true }));
        return null;
      }
    },

    // reload 供岛屿页在切岛/启用开关变化后刷新。
    async reload(configId, view) {
      if (!refs) return;
      if (configId) state.configId = configId;
      if (view) state.view = view;
      await load(state.configId);
      render();
    },
  };
})();
