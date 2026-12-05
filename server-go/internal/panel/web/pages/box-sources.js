// 宝箱来源归类页：每个箱子属于哪个来源分类（循环箱 / 商店箱 / 自定义分类…）。
//
// 拆页背景：原 `pages/boxes.js` 一页里混了两类数据——
//   箱子实例（打开/领取/加入栏位）→ 写 saves/boxes.json，是**存档**
//   来源归类（纯展示标签）        → 写 server/box_sources.json，是**死数据/配置表**
// 按 docs/运维/控制面板页面规划.md §2.4.2 拆成两页，本页只留来源归类。
//
// 数据口径完全没变：只调两条接口
//   GET  /api/boxes/sources  （经 DI7D.components.boxSources 缓存层）
//   PUT  /api/boxes/sources  （移动/重置/排序/改名/改色/隐藏/全重置/增删分类）
// **本页不碰 saves/ 下任何接口**，也不调 /api/boxes。
//
// 撤销/重做栈的持久化用独立键 `di7d.boxsources.view`（原来与 boxes 页共用
// `di7d.boxes.view`，两页会把对方字段整体覆盖成默认值，见下面 BOX_SOURCES_VIEW_KEY 的注释）。
'use strict';

(() => {
  const BOX_SOURCES_VIEW_KEY = 'di7d.boxsources.view';

  const boxState = {
    // 来源分类（内置 + 自定义）与看板数据；只影响展示，不改游戏发放。
    sourceCategories: [],
    sourceItems: [],
    classify: null,
    writingSources: false,
    // 归类操作历史（撤销/重做栈，最多 30 条）。
    history: [],
    redo: [],
  };

  const boxUi = {
    status: null,
    classify: null,
    undoClassify: null,
    redoClassify: null,
  };

  const setStatus = (text) => {
    if (boxUi.status) boxUi.status.textContent = text;
  };

  // hoursToOpen 有 0.0014 这种"几秒"档（QuickSilver），按分钟/秒显示，
  // 否则「耗时 0 小时」会让人以为箱子不用等。
  const boxHours = (hours) => {
    const h = Number(hours) || 0;
    if (h <= 0) return '立即';
    if (h < 1) {
      const minutes = h * 60;
      return minutes < 1 ? `${Math.round(h * 3600)} 秒` : `${Math.round(minutes)} 分钟`;
    }
    return `${h} 小时`;
  };

  /* 撤销/重做栈存本地，刷新不重置。
     为什么不与 boxes 页共用 `di7d.boxes.view`：原来的写法是整体覆写整份对象，
     boxes 页只改 showHidden 时会把 history/redo 写成空数组（它没有这两个字段），
     反过来本页保存历史也会把 showHidden 冲掉。拆键后各管各的字段。 */
  const loadView = () => {
    try {
      const v = JSON.parse(window.localStorage.getItem(BOX_SOURCES_VIEW_KEY) || 'null');
      if (!v) return;
      // 撤销/重做栈只收白名单字段，坏数据直接丢弃，避免历史里的分类已被删导致误操作。
      const clean = (list) => (Array.isArray(list) ? list : []).filter((it) => (
        it && typeof it.configId === 'string' && typeof it.from === 'string' && typeof it.to === 'string'
      )).slice(-30);
      boxState.history = clean(v.history);
      boxState.redo = clean(v.redo);
    } catch (e) {
      // 无存储权限时用默认值。
    }
  };

  const saveView = () => {
    try {
      window.localStorage.setItem(BOX_SOURCES_VIEW_KEY, JSON.stringify({
        history: boxState.history.slice(-30),
        redo: boxState.redo.slice(-30),
      }));
    } catch (e) {
      // 忽略：记忆只是便利功能。
    }
  };

  /* ---------- 来源归类（只影响展示） ---------- */

  const loadSources = async () => {
    try {
      await DI7D.components.boxSources.load(true);
      boxState.sourceCategories = DI7D.components.boxSources.categories;
      boxState.sourceItems = DI7D.components.boxSources.list;
      renderSources();
      setStatus(`共 ${boxState.sourceCategories.length} 个分类 · ${boxState.sourceItems.length} 个箱子`);
    } catch (e) {
      setStatus('读取失败：' + e.message);
      DI7D.toast('读取箱子来源失败：' + e.message, 'err');
    }
  };

  const renderSources = () => {
    if (!boxUi.classify) return;
    if (!boxState.classify) {
      boxState.classify = DI7D.components.classifyBoard.create({
        onMove: (id, group) => {
          const item = boxState.sourceItems.find((it) => it.configId === id);
          if (item && item.group !== group) {
            // 记录移动前后的状态：撤销时若原本没有覆盖，用 reset 而不是硬写回分类。
            boxState.history.push({
              configId: id,
              from: item.group,
              to: group,
              overridden: item.group !== item.autoGroup,
            });
            if (boxState.history.length > 30) boxState.history.shift();
            boxState.redo = [];
            saveView();
            renderUndo();
          }
          const cat = boxState.sourceCategories.find((c) => c.key === group);
          writeSources({ items: [{ configId: id, group }] }, `已移到「${cat ? cat.label : group}」`);
        },
        onReset: (id) => writeSources({ reset: [id] }, '已恢复自动分类'),
        onReorder: (keys) => writeSources({ order: keys }, '已调整分类顺序'),
        // 同列内排序：只提交这一个分类的顺序，不动别的分类。
        onSortItems: (catKey, ids) => writeSources(
          { boxOrder: { category: catKey, ids } }, '已调整该分类内的箱子顺序'),
        // 组件内联输入完成改名后直接保存，不再走二级弹窗。
        onRenameCategory: (key, label) => {
          writeSources({ renameCategory: { key, label } }, `已重命名为「${label}」`);
        },
        onPickColor: async (key) => {
          const cat = boxState.sourceCategories.find((c) => c.key === key);
          if (!cat) return;
          const color = await DI7D.components.askColor({
            title: '宝箱分类',
            hint: cat.label,
            def: cat.color,
          });
          if (!color || color === cat.color) return;
          writeSources({ setColor: { key, color } }, '已更新分类颜色');
        },
        // 「默认隐藏」标签：只影响选择栏默认是否列出该分类，不隐藏看板。
        onToggleHidden: (key) => {
          const cat = boxState.sourceCategories.find((c) => c.key === key);
          if (!cat) return;
          writeSources({ setHidden: { key, hidden: !cat.hidden } },
            cat.hidden ? `已取消「${cat.label}」的隐藏标签` : `已将「${cat.label}」设为默认隐藏`);
        },
        onResetAll: async () => {
          const ok = await DI7D.confirm({
            title: '宝箱分类',
            body: '清空所有自定义归类，回到出厂的分类？这只影响本页怎么展示，不影响游戏里发什么箱子。',
            confirmText: '恢复默认',
          });
          if (!ok) return;
          const done = await writeSources({ resetAll: true }, '已恢复默认分类');
          if (done) {
            boxState.history = [];
            boxState.redo = [];
            saveView();
            renderUndo();
          }
        },
        onAddCategory: async () => {
          const label = await DI7D.components.askText({
            title: '宝箱分类',
            hint: '分类名会显示在来源看板与宝箱页下拉里',
            okText: '创建',
          });
          if (!label) return;
          writeSources({ addCategory: label }, `已新增分类「${label}」`);
        },
        onRemoveCategory: async (key) => {
          const cat = boxState.sourceCategories.find((c) => c.key === key);
          const ok = await DI7D.confirm({
            title: '宝箱分类',
            body: `删除分类「${cat ? cat.label : key}」？分类里还有箱子时不能删；内置分类删掉后可用「恢复默认」重建。`,
            confirmText: '删除',
          });
          if (!ok) return;
          writeSources({ removeCategory: key }, '已删除分类');
        },
      });
      boxUi.classify.append(boxState.classify.el);
    }
    boxState.classify.setData({
      categories: boxState.sourceCategories,
      items: boxState.sourceItems.map((it) => ({
        id: it.configId,
        title: it.zh || it.name,
        // 副标题写耗时与栏位属性，不再重复一遍名字（原先这里放的是配置名）。
        subtitle: `${boxHours(it.hoursToOpen)}${it.slot ? '' : ' · 不进栏位'}`,
        group: it.group,
        autoGroup: it.autoGroup,
        // 自动分类的显示名由后端固定给出（basic→基础箱…），不依赖当前分类表。
        autoLabel: it.autoLabel,
      })),
    });
  };

  // 来源归类的写入：保存后重拉快照。
  // 注意这里**不重拉箱子实例**（原实现调 boxLoad()，那是 boxes 页的职责）——
  // 拆页后本页没有实例列表，重拉只会白跑一次 /api/boxes。
  const writeSources = async (body, okText) => {
    if (boxState.writingSources) return false;
    boxState.writingSources = true;
    try {
      await DI7D.api('PUT', '/api/boxes/sources', body);
      if (okText) DI7D.toast(okText, 'ok');
      await loadSources();
      return true;
    } catch (e) {
      DI7D.toast(e.message, 'err');
      await loadSources();
      return false;
    } finally {
      boxState.writingSources = false;
    }
  };

  // 撤销/重做按钮只跟着栈长度走；栈本身在 localStorage 里跨刷新保留。
  const renderUndo = () => {
    if (boxUi.undoClassify) {
      const n = boxState.history.length;
      boxUi.undoClassify.disabled = n === 0;
      boxUi.undoClassify.textContent = n ? `撤销上一步（${n}）` : '撤销上一步';
    }
    if (boxUi.redoClassify) {
      boxUi.redoClassify.disabled = boxState.redo.length === 0;
    }
  };

  const undoClassify = async () => {
    const last = boxState.history.pop();
    if (!last) return;
    renderUndo();
    let done = false;
    if (last.overridden) {
      done = await writeSources({ items: [{ configId: last.configId, group: last.from }] }, '已撤销上一步');
    } else {
      done = await writeSources({ reset: [last.configId] }, '已撤销上一步');
    }
    if (done) {
      boxState.redo.push(last);
      saveView();
    } else {
      boxState.history.push(last);
    }
    renderUndo();
  };

  const redoClassify = async () => {
    const next = boxState.redo.pop();
    if (!next) return;
    renderUndo();
    const done = await writeSources({ items: [{ configId: next.configId, group: next.to }] }, '已重做');
    if (done) {
      boxState.history.push(next);
      saveView();
    } else {
      boxState.redo.push(next);
    }
    renderUndo();
  };

  const SKELETON = `
    <div class="toolbar">
      <span class="status-line" data-role="status">加载中…</span>
      <span class="spacer"></span>
      <button class="btn mini" type="button" data-role="redo-classify" disabled>重做</button>
      <button class="btn mini" type="button" data-role="undo-classify" disabled>撤销上一步</button>
    </div>

    <div class="card">
      <div class="card-head">
        <h2>箱子来源分类</h2>
        <span class="card-sub">网页版全局分类：覆盖全部箱子（含不进手提箱栏位的商店箱）；只影响展示</span>
      </div>
      <div class="card-body">
        <div data-role="classify"></div>
        <p class="hint">分类是展示标签，不影响真实发放。打开方式/渠道不同的箱子会自动分到「需解锁 / 立即打开 / 商店购买 / 无法正常获取」，也可以拖到自定义分类；宝箱页「加入手提箱」下拉按这里的分类分组。拖拽卡片、或先点卡片再点目标列都能移动；卡片右上「↺」恢复自动判定。</p>
      </div>
    </div>
  `;

  DI7D.page({
    id: 'box-sources',
    title: '宝箱分类',
    type: 'config',
    group: '物品',
    icon: '🏷',
    desc: '每个箱子属于哪个来源分类，只影响面板展示，不影响游戏里发什么箱子',
    order: 20,

    async mount({ body, actions }) {
      loadView();
      body.innerHTML = '';
      body.insertAdjacentHTML('beforeend', SKELETON);
      boxUi.status = body.querySelector('[data-role="status"]');
      boxUi.classify = body.querySelector('[data-role="classify"]');
      boxUi.undoClassify = body.querySelector('[data-role="undo-classify"]');
      boxUi.redoClassify = body.querySelector('[data-role="redo-classify"]');

      boxUi.undoClassify.addEventListener('click', undoClassify);
      boxUi.redoClassify.addEventListener('click', redoClassify);

      actions.append(DI7D.el('button', {
        class: 'btn', type: 'button', text: '重新读取',
        onclick: () => loadSources(),
      }));

      renderUndo();
    },

    async enter() {
      await loadSources();
    },
  });
})();
