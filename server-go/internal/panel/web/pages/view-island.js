// 「查看岛」选择态：只切换**看哪座岛**，不改变游戏里的当前岛。
//
// 为什么单独成组件：拆页之后有多个按岛页面（island-progress / island-quests /
// island-config）都需要「我正在看哪座岛」这个浏览态。
// 各页各写一份的话，选择结果互不共享，用户在 A 页选了 3 号岛、到 B 页又要重选一遍。
//
// 与「切换当前岛」的严格区分（文档 §3.3 定的三条）：
//   1. 位置：查看岛在内容区顶部；真切换只在 island-progress 的工具条里。
//   2. 控件与文案：查看岛是中性下拉 + 后缀「（仅切换查看，不改游戏）」；
//      真切换是 warn 色按钮 + 二次确认。
//   3. 状态：查看岛与游戏内所在岛不同时，下拉旁出现 tag「非游戏内所在岛」。
//
// **本组件不调任何写接口**，尤其禁止 PUT /api/islands/current —— 那是 island-progress
// 的专属入口（全站唯一）。这里只做两件事：读 localStorage、读 GET /api/islands 的列表。
'use strict';

(() => {
  const D = window.DI7D;
  if (!D) throw new Error('view-island.js 必须在 core.js 之后加载');

  // 文档 §3.3 指定的键名，六个页面共用同一份偏好。
  const STORE_KEY = 'di7d.view.island';

  function readStore() {
    try {
      return localStorage.getItem(STORE_KEY) || '';
    } catch (e) {
      // 隐私模式/被禁用时 localStorage 会抛异常，退回「跟随服务端当前岛」。
      return '';
    }
  }

  function writeStore(configId) {
    try {
      if (configId) localStorage.setItem(STORE_KEY, configId);
      else localStorage.removeItem(STORE_KEY);
    } catch (e) { /* 写不进去就只在本次生效，不影响功能 */ }
  }

  /* mount(body, opts) 在 body 顶部插一条「查看岛」工具行，返回句柄。
     opts:
       onChange(configId, island)  可选：选择变了通知页面重绘
       islands                     可选：页面已有岛列表就直接传，省一次请求
     返回 { root, value, island, setIslands, reload, onChange }

     声明周期：页面 mount 时建一次，enter 时调 reload() 拉最新列表。
     岛列表来自 GET /api/islands（只读）。 */
  function mountViewIsland(body, opts) {
    const o = opts || {};
    let islands = o.islands || [];
    let current = '';     // 服务端当前岛（只读参考，本组件不改它）
    let value = readStore();

    const root = document.createElement('div');
    root.className = 'toolbar view-island';
    root.dataset.ref = 'viewIsland';
    root.innerHTML = `
      <span class="muted">查看岛</span>
      <select data-ref="viewSelect"></select>
      <span class="hint">（仅切换查看，不改游戏）</span>
      <span class="tag warn hide" data-ref="viewTag">非游戏内所在岛</span>
      <span class="spacer"></span>
      <span class="card-sub" data-ref="viewInfo"></span>
    `;
    const sel = root.querySelector('[data-ref="viewSelect"]');
    const tag = root.querySelector('[data-ref="viewTag"]');
    const info = root.querySelector('[data-ref="viewInfo"]');
    body.append(root);

    function findIsland(configId) {
      return islands.find((is) => is.configId === configId) || null;
    }

    function paint() {
      sel.innerHTML = islands
        .map((is) => `<option value="${D.esc(is.configId)}">${D.esc(is.name)}（序号 ${is.index}）</option>`)
        .join('');
      // 存的岛可能已经不存在（换了存档）：回落到服务端当前岛。
      if (!findIsland(value)) value = current && findIsland(current) ? current : ((islands[0] || {}).configId || '');
      sel.value = value;
      updateTag();
    }

    function updateTag() {
      const island = findIsland(value);
      const differs = island && current && island.configId !== current;
      tag.classList.toggle('hide', !differs);
      info.textContent = island
        ? (island.tutorial ? '教程岛 · 进度由阶段折算' : `序号 ${island.index}`)
        : '';
    }

    sel.addEventListener('change', () => {
      value = sel.value;
      writeStore(value);
      updateTag();
      if (o.onChange) o.onChange(value, findIsland(value));
    });

    return {
      root,
      get value() { return value; },
      get island() { return findIsland(value); },
      get current() { return current; },
      // 页面已有列表时直接灌进来，避免重复请求。
      setIslands(list, currentId) {
        islands = list || [];
        current = currentId || '';
        paint();
      },
      // 从服务端拉最新列表（只读）。页面没给 islands 时用它。
      async reload() {
        try {
          const data = await D.api('GET', '/api/islands');
          islands = data.islands || [];
          current = data.current || '';
          paint();
        } catch (e) {
          sel.innerHTML = '<option value="">读取失败</option>';
          info.textContent = e.message;
        }
        return { value, island: findIsland(value) };
      },
      // 外部（比如页面自己拿了新数据）通知本组件刷新选中态。
      sync(list, currentId) {
        if (list) islands = list;
        if (currentId !== undefined) current = currentId;
        paint();
      },
    };
  }

  D.components = D.components || {};
  D.components.viewIsland = { mount: mountViewIsland, STORE_KEY };
})();
