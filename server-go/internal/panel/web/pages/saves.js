// 存档页：没有专用页签的存档列表，表单/原始 JSON 双视图编辑、语法校验与保存。
'use strict';

// 框架不保证 mount/enter 回调里的 this 指向 spec，跨回调共用的加载入口放模块级对象；
// 名字带页面前缀，避免和别的页面模块抢全局名。
const savesPage = { load: null };

DI7D.page({
  id: 'saves',
  title: '存档',
  type: 'saves',
  group: '系统',
  icon: '⌸',
  desc: '逐项修改数据，也可以直接编辑整段文本',
  order: 90,
  hidden: true,

  async mount({ body, actions }) {
    const form = DI7D.form.create('saves');
    // 删项与加字段没有具体字段路径，用一个固定 key 参与未保存计数与切页提醒。
    const STRUCT_KEY = '__struct__';
    // 原始视图改的是整段文本，切回表单前归不到具体字段，同样只记整份脏。
    const RAW_KEY = '__raw__';

    const state = {
      list: [],
      filter: 'uncovered',
      current: null,
      doc: null,
      // 打开存档时的原树：判断输入是否改回原值，表单重建后也靠它重标高亮。
      baselineDoc: null,
      view: 'form',
    };

    const filterBtns = [];
    const viewBtns = [];

    const filterBox = DI7D.el('div', { class: 'chips save-filter' });
    for (const item of [{ value: 'uncovered', label: '没有专用页面' }, { value: 'all', label: '全部' }]) {
      const btn = DI7D.el('button', {
        class: 'chip' + (item.value === state.filter ? ' active' : ''),
        text: item.label,
      });
      btn.type = 'button';
      btn.dataset.filter = item.value;
      btn.addEventListener('click', () => {
        state.filter = item.value;
        for (const b of filterBtns) b.classList.toggle('active', b === btn);
        drawList();
      });
      filterBtns.push(btn);
      filterBox.append(btn);
    }

    const listBox = DI7D.el('div', { class: 'save-items' });
    listBox.append(DI7D.el('div', { class: 'empty', text: '加载中…' }));
    listBox.addEventListener('click', (ev) => {
      const node = ev.target.closest('.list-item');
      if (node && listBox.contains(node)) openDoc(node.dataset.name);
    });
    const aside = DI7D.el('aside', { class: 'list' }, [filterBox, listBox]);

    const nameEl = DI7D.el('span', { class: 'mono', text: '还没有选中' });
    const viewBox = DI7D.el('div', { class: 'seg' });
    for (const item of [{ value: 'form', label: '逐项编辑' }, { value: 'raw', label: '整段文本' }]) {
      const btn = DI7D.el('button', {
        class: 'seg-btn' + (item.value === state.view ? ' active' : ''),
        text: item.label,
      });
      btn.type = 'button';
      btn.dataset.view = item.value;
      btn.addEventListener('click', () => switchView(item.value));
      viewBtns.push(btn);
      viewBox.append(btn);
    }

    const addBtn = DI7D.el('button', { class: 'btn', text: '添加字段' });
    addBtn.type = 'button';
    addBtn.addEventListener('click', addField);

    const reloadBtn = DI7D.el('button', { class: 'btn', text: '重新读取' });
    reloadBtn.type = 'button';
    reloadBtn.addEventListener('click', reloadCurrent);

    const toolbar = DI7D.el('div', { class: 'toolbar' }, [
      nameEl,
      viewBox,
      DI7D.el('span', { class: 'spacer' }),
      addBtn,
      reloadBtn,
    ]);

    const formBox = DI7D.el('div', { class: 'jsonform' });
    const textArea = DI7D.el('textarea');
    // pages.css 按 #save-text 定义原始视图的尺寸与字体，换成类名会掉样式。
    textArea.id = 'save-text';
    textArea.spellcheck = false;
    textArea.placeholder = '从左侧选择存档';
    textArea.hidden = true;
    textArea.addEventListener('input', () => {
      form.set(RAW_KEY, true);
    });
    const editorBody = DI7D.el('div', { class: 'editor-body' }, [formBox, textArea]);

    const hintEl = DI7D.el('p', {
      class: 'hint',
      text: '保存前会自动留一份旧数据。改动立即生效，回到游戏刷新即可看到。',
    });

    const editor = DI7D.el('div', { class: 'editor' }, [toolbar, editorBody, hintEl]);
    body.append(DI7D.el('div', { class: 'split' }, [aside, editor]));

    // 保存按钮必须由 form.button 创建：禁用态、保存中文案与未保存计数都归框架维护。
    actions.append(form.button('保存', saveCurrent));

    // 路径 JSON 化：字段名里带点或斜杠时不会与别的路径串味。
    function pathKey(path) {
      return JSON.stringify(path);
    }

    function valueAt(root, path) {
      let cur = root;
      for (const seg of path) {
        if (cur === null || typeof cur !== 'object') return undefined;
        cur = cur[seg];
      }
      return cur;
    }

    // 深比较走 JSON 文本：存档里只有 JSON 值，没有需要区分的对象身份。
    function sameJson(a, b) {
      return JSON.stringify(a) === JSON.stringify(b);
    }

    function applyView(view) {
      state.view = view;
      textArea.hidden = view !== 'raw';
      formBox.hidden = view === 'raw';
      for (const btn of viewBtns) btn.classList.toggle('active', btn.dataset.view === view);
      syncButtons();
    }

    // 编辑器里的普通按钮归页面管；保存按钮的禁用与「保存中…」由 form.button 维护。
    function syncButtons() {
      const rootObject = state.doc !== null && typeof state.doc === 'object' && !Array.isArray(state.doc);
      addBtn.disabled = !state.current || state.view !== 'form' || !rootObject;
      reloadBtn.disabled = !state.current;
    }

    // 已有专用页签的文件标注归属页签，比字节数更能说明为什么还在这里列出它。
    function drawFilter() {
      const uncovered = state.list.filter((s) => !s.covered).length;
      filterBtns[0].textContent = '没有专用页面 ' + uncovered;
      filterBtns[1].textContent = '全部 ' + state.list.length;
    }

    function drawList() {
      listBox.textContent = '';
      const rows = state.filter === 'all' ? state.list : state.list.filter((s) => !s.covered);
      if (!rows.length) {
        listBox.append(DI7D.el('div', { class: 'empty', text: '没有需要手工编辑的存档' }));
        return;
      }
      for (const item of rows) {
        const node = DI7D.el('div', { class: 'list-item' + (item.name === state.current ? ' active' : '') }, [
          DI7D.el('span', { class: 'name', text: item.name, title: item.name }),
          DI7D.el('span', { class: 'size', text: item.covered ? item.covered : DI7D.fmt.size(item.size) }),
        ]);
        node.dataset.name = item.name;
        listBox.append(node);
      }
    }

    function drawForm() {
      formBox.textContent = '';
      if (!state.current) {
        formBox.append(DI7D.el('div', { class: 'empty', text: '从左侧选择一个存档开始编辑' }));
        return;
      }
      if (state.doc === null || typeof state.doc !== 'object') {
        formBox.append(DI7D.el('div', {
          class: 'empty',
          text: '这份数据不是列表也不是分组，请切到「整段文本」编辑',
        }));
        return;
      }
      formBox.append(buildNode(state.doc, [], true));
    }

    // 容器行只画标题与「数组 N / 对象 N」，子节点递归展开，标量行才出输入框。
    function buildNode(value, path, root) {
      const wrap = DI7D.el('div', { class: root ? 'jnode root' : 'jnode' });
      if (Array.isArray(value)) {
        value.forEach((item, index) => {
          wrap.append(buildEntry('[' + index + ']', item, value, index, true, path.concat(index)));
        });
        const add = DI7D.el('button', { class: 'btn jmore', text: '添加一项' });
        add.type = 'button';
        add.addEventListener('click', () => {
          // 新项按首项的形状生成空模板：数组里混进不同类型会让服务端解析失败。
          value.push(emptyLike(value[0]));
          markStructDirty();
          drawForm();
        });
        wrap.append(add);
      } else {
        for (const key of Object.keys(value)) {
          wrap.append(buildEntry(key, value[key], value, key, false, path.concat(key)));
        }
      }
      return wrap;
    }

    function buildEntry(label, value, parent, key, isArrayItem, path) {
      const row = DI7D.el('div', { class: 'jrow' });
      if (isArrayItem) {
        row.append(DI7D.el('span', { class: 'jidx', text: String(key) }));
      } else {
        row.append(DI7D.el('span', { class: 'jkey', text: label, title: label }));
      }

      const slot = DI7D.el('span', { class: 'jval' });
      const container = value !== null && typeof value === 'object';
      if (container) {
        slot.append(DI7D.el('span', {
          class: 'jtag',
          text: Array.isArray(value) ? '数组 ' + value.length : '对象 ' + Object.keys(value).length,
        }));
      } else {
        slot.append(buildScalar(value, path, (next) => {
          parent[key] = next;
        }));
      }
      row.append(slot);

      const del = DI7D.el('button', { class: 'jdel', text: '×' });
      del.type = 'button';
      del.title = '删除 ' + label;
      del.addEventListener('click', async () => {
        const ok = await DI7D.confirm({
          title: '删除字段',
          body: '删除 ' + label + ' ？保存后生效。',
          confirmText: '删除',
          danger: true,
        });
        if (!ok) return;
        if (Array.isArray(parent)) parent.splice(key, 1);
        else delete parent[key];
        forgetPath(path);
        markStructDirty();
        drawForm();
      });
      row.append(del);

      const box = DI7D.el('div', null, [row]);
      if (container) box.append(buildNode(value, path, false));
      return box;
    }

    function buildScalar(value, path, apply) {
      if (typeof value === 'boolean') {
        const box = DI7D.el('input');
        box.type = 'checkbox';
        box.checked = value;
        markIfDirty(box, path, value);
        box.addEventListener('change', () => {
          apply(box.checked);
          syncDirty(path, box.checked, box);
        });
        return box;
      }

      const input = DI7D.el('input');
      input.type = typeof value === 'number' ? 'number' : 'text';
      if (input.type === 'number') input.step = 'any';
      input.value = value === null ? '' : String(value);
      markIfDirty(input, path, value);
      input.addEventListener('input', () => {
        if (input.type === 'number') {
          // 空值与非法输入不写回：写回 NaN 会把 JSON 变成 null，用户还在打字时就丢值。
          if (input.value === '') return;
          const next = Number(input.value);
          if (Number.isNaN(next)) return;
          apply(next);
          syncDirty(path, next, input);
          return;
        }
        apply(input.value);
        syncDirty(path, input.value, input);
      });
      return input;
    }

    function markIfDirty(node, path, value) {
      if (!sameJson(value, valueAt(state.baselineDoc, path))) node.classList.add('dirty');
    }

    // 改回原值要撤销脏标记：否则只是点了几下，顶栏也会一直挂着未保存计数。
    function syncDirty(path, value, node) {
      const key = pathKey(path);
      if (sameJson(value, valueAt(state.baselineDoc, path))) {
        form.delete(key);
        node.classList.remove('dirty');
      } else {
        form.set(key, true);
        node.classList.add('dirty');
      }
    }

    // 删掉的节点如果之前脏过，它的路径 key 要一起撤销，否则未保存计数会一直偏高。
    function forgetPath(path) {
      const exact = pathKey(path);
      const prefix = exact.slice(0, -1) + ',';
      const stale = [];
      form.each((key) => {
        if (key === exact || key.startsWith(prefix)) stale.push(key);
      });
      for (const key of stale) form.delete(key);
    }

    function markStructDirty() {
      form.set(STRUCT_KEY, true);
    }

    function emptyLike(sample) {
      if (sample === null || typeof sample !== 'object') {
        if (typeof sample === 'number') return 0;
        if (typeof sample === 'boolean') return false;
        return '';
      }
      if (Array.isArray(sample)) return [];
      const out = {};
      for (const key of Object.keys(sample)) out[key] = emptyLike(sample[key]);
      return out;
    }

    async function loadList() {
      try {
        // 存档列表现在是 {items, accounts}，不再是裸数组。
        const data = await DI7D.api('GET', '/api/saves');
        state.list = (data && data.items) || [];
        state.accounts = (data && data.accounts) || '';
        drawFilter();
        drawList();
      } catch (e) {
        DI7D.toast(e.message, 'err');
      }
    }

    function addField() {
      if (!state.doc || typeof state.doc !== 'object' || Array.isArray(state.doc)) return;
      // 框架没有输入型弹窗，字段名只能用浏览器 prompt：服务端按名字读字段，拼错不报错只会取空。
      const key = window.prompt('新字段名（服务端按这个名字读，拼错不会报错只会取空）');
      if (!key) return;
      if (Object.prototype.hasOwnProperty.call(state.doc, key)) {
        DI7D.toast('字段 ' + key + ' 已存在', 'err');
        return;
      }
      state.doc[key] = '';
      markStructDirty();
      drawForm();
    }

    async function openDoc(name) {
      if (form.count() > 0) {
        const ok = await DI7D.confirm({
          title: '放弃未保存的改动',
          body: '当前存档有未保存的改动，切换会丢弃。继续？',
          confirmText: '继续切换',
          danger: true,
        });
        if (!ok) return;
      }

      let data;
      try {
        data = await DI7D.api('GET', '/api/saves/' + encodeURIComponent(name));
      } catch (e) {
        DI7D.toast(e.message, 'err');
        return;
      }

      // 存档可能被外部写成非法 JSON：解析失败只提示，不把编辑器留在半换掉的状态。
      let doc;
      try {
        doc = JSON.parse(data.content);
      } catch (e) {
        DI7D.toast('存档不是合法 JSON：' + e.message, 'err');
        return;
      }

      state.current = name;
      state.doc = doc;
      state.baselineDoc = JSON.parse(data.content);
      nameEl.textContent = name + ' · ' + data.size + ' B';
      hintEl.textContent = '已选中：' + name + '。可以改值、增删条目，保存前会自动留一份旧数据。';
      form.clear();
      // 打开新存档直接落回表单视图：切换视图会去解析 textarea 里上一份存档的旧文本。
      applyView('form');
      drawForm();
      for (const node of listBox.children) {
        node.classList.toggle('active', node.dataset.name === name);
      }
    }

    function switchView(view) {
      if (view === state.view) return;
      if (view === 'raw') {
        textArea.value = state.doc ? JSON.stringify(state.doc, null, 2) : '';
        applyView('raw');
        return;
      }
      // 从原始视图切回表单要先解析：语法错误时停在原始视图，否则等于静默丢弃刚敲的文本。
      try {
        state.doc = JSON.parse(textArea.value);
      } catch (e) {
        DI7D.toast('格式有误，改正后才能切回逐项编辑：' + e.message, 'err');
        return;
      }
      applyView('form');
      drawForm();
    }

    function reloadCurrent() {
      if (!state.current) return;
      // 重新读取就是放弃草稿：脏值一起清掉，否则顶栏会继续挂着已经不存在的改动。
      form.clear();
      openDoc(state.current);
    }

    async function saveCurrent() {
      if (!state.current) return;
      const name = state.current;
      const content = state.view === 'raw' ? textArea.value : JSON.stringify(state.doc, null, 2);
      try {
        JSON.parse(content);
      } catch (e) {
        // 服务端的 json.Valid 也会拒，先在本地说清错在哪，省一次白跑的请求。
        DI7D.toast('JSON 语法错误：' + e.message, 'err');
        return;
      }

      // 保存前重新读一次：服务端运行时也在写存档，磁盘内容变了要让人知道这次是整份覆盖。
      try {
        const latest = await DI7D.api('GET', '/api/saves/' + encodeURIComponent(name));
        let fresh = null;
        try {
          fresh = JSON.parse(latest.content);
        } catch (e) {
          fresh = null;
        }
        if (fresh !== null && !sameJson(fresh, state.baselineDoc)) {
          const goOn = await DI7D.confirm({
            title: '文件已被外部修改',
            body: name + ' 在编辑期间被改过，继续保存会覆盖这些改动。继续？',
            confirmText: '仍然保存',
            danger: true,
          });
          if (!goOn) return;
        }
      } catch (e) {
        // 读不到最新内容（文件被删等）不在这里拦，交给 PUT 的报错。
      }

      const ok = await DI7D.confirm({
        title: '覆盖存档',
        body: '保存对「' + name + '」的改动？保存前会自动留一份旧数据。',
        confirmText: '覆盖',
        danger: true,
      });
      if (!ok) return;

      let result;
      try {
        result = await DI7D.api('PUT', '/api/saves/' + encodeURIComponent(name), { content });
      } catch (e) {
        DI7D.toast(e.message, 'err');
        return;
      }

      // 基准换成刚写的内容：输入框的脏高亮要按新基准重算，否则保存后还亮着。
      state.doc = JSON.parse(content);
      state.baselineDoc = JSON.parse(content);
      form.clear();
      hintEl.textContent = '已写入 ' + name + '。备份：' + (result.backup || '（原文件不存在）');
      DI7D.toast('已保存 ' + name, 'ok');
      if (state.view === 'form') drawForm();
      syncButtons();
      // 列表按修改时间排序，保存后要重新拉一次才能把刚写的文件挪到正确位置。
      loadList();
    }

    // 未选择存档时的空态由 drawForm 统一处理；列表留给 enter 拉取，避免挂载时多发一次请求。
    drawForm();
    syncButtons();
    savesPage.load = loadList;
  },

  async enter() {
    if (savesPage.load) await savesPage.load();
  },
});
