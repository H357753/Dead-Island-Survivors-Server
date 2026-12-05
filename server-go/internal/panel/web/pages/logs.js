// 日志页：SSE 实时日志流，带级别筛选、关键字搜索、暂停、清屏与跟随最新。
'use strict';

// 框架不保证 mount/enter 回调里的 this 指向 spec，跨回调共用的入口放模块级对象；
// 名字带页面前缀，避免和别的页面模块抢全局名。
const logsPage = { enter: null };

DI7D.page({
  id: 'logs',
  title: '日志',
  type: 'system',
  group: '运行',
  icon: '≡',
  desc: '实时看服务端正在做什么，出问题时先来这里找线索',
  order: 20,

  async mount({ body }) {
    // 浏览器里最多留这么多行：再多只会拖慢滚动，服务端回填量另算。
    const LOG_LIMIT = 2000;
    const FILTERS = [
      { lv: 'ALL', label: '全部' },
      { lv: 'REQ', label: 'REQ' },
      { lv: 'RES', label: 'RES' },
      { lv: 'SAVE', label: 'SAVE' },
      { lv: 'EVT', label: 'EVT' },
      { lv: 'ERR', label: '异常' },
    ];

    const state = { entries: [], filter: 'ALL', q: '', paused: false };
    const filterBtns = [];
    let listBox = null;
    let statusEl = null;
    let followBox = null;
    let pauseBtn = null;
    let searchTimer = 0;
    let source = null;

    const chips = DI7D.el('div', { class: 'chips' });
    for (const filter of FILTERS) {
      const btn = DI7D.el('button', {
        class: 'chip' + (filter.lv === state.filter ? ' active' : ''),
        text: filter.label,
      });
      btn.type = 'button';
      btn.dataset.lv = filter.lv;
      btn.addEventListener('click', () => {
        state.filter = filter.lv;
        for (const b of filterBtns) b.classList.toggle('active', b === btn);
        redraw();
      });
      filterBtns.push(btn);
      chips.append(btn);
    }

    const search = DI7D.el('input', {
      class: 'input',
      type: 'system',
      placeholder: '按关键字过滤，如 survivors、attackHorde',
    });
    search.addEventListener('input', () => {
      clearTimeout(searchTimer);
      // 180ms 防抖：服务端每 300ms 就推一批，逐键全量重渲染会把滚动卡住。
      searchTimer = setTimeout(() => {
        state.q = search.value.trim();
        redraw();
      }, 180);
    });

    followBox = DI7D.el('input');
    followBox.type = 'checkbox';
    followBox.checked = true;
    const followLabel = DI7D.el('label', { class: 'check' }, [followBox, '跟随最新']);

    pauseBtn = DI7D.el('button', { class: 'btn', text: '暂停' });
    pauseBtn.type = 'button';
    pauseBtn.addEventListener('click', () => {
      state.paused = !state.paused;
      pauseBtn.textContent = state.paused ? '继续' : '暂停';
      pauseBtn.classList.toggle('primary', state.paused);
      // 暂停期间只积累数据不渲染；点继续时整体重建一次，把积压的行补上。
      if (!state.paused) redraw();
    });

    const clearBtn = DI7D.el('button', { class: 'btn', text: '清屏' });
    clearBtn.type = 'button';
    clearBtn.addEventListener('click', () => {
      state.entries = [];
      redraw();
    });

    // 状态行常驻工具栏右侧：SSE 断开时浏览器会自己重连，没有提示会被当成「日志不动了」。
    statusEl = DI7D.el('span', { class: 'status-line', text: '连接中…' });

    const toolbar = DI7D.el('div', { class: 'toolbar' }, [
      chips,
      search,
      followLabel,
      pauseBtn,
      clearBtn,
      DI7D.el('span', { class: 'spacer' }),
      statusEl,
    ]);

    listBox = DI7D.el('div', { class: 'loglist' });
    listBox.append(DI7D.el('div', { class: 'empty', text: '等待日志…' }));
    body.append(toolbar, listBox);

    logsPage.enter = scrollTail;
    connectStream();

    function matchRow(entry) {
      if (state.filter !== 'ALL' && entry.lv !== state.filter) return false;
      if (!state.q) return true;
      const q = state.q.toLowerCase();
      return (entry.msg || '').toLowerCase().includes(q) || (entry.t || '').includes(q);
    }

    // 行内容一律用 textContent：日志正文里带尖括号时，拼 HTML 会被当成标签。
    function logRow(entry) {
      return DI7D.el('div', { class: 'log lv-' + (entry.lv || 'SYS') }, [
        DI7D.el('span', { class: 't', text: entry.t || '--:--:--.---' }),
        DI7D.el('span', { class: 'lv', text: entry.lv || 'SYS' }),
        DI7D.el('span', { class: 'msg', text: entry.msg || '' }),
      ]);
    }

    function scrollTail() {
      if (listBox && followBox.checked) listBox.scrollTop = listBox.scrollHeight;
    }

    function redraw() {
      listBox.textContent = '';
      const frag = document.createDocumentFragment();
      for (const entry of state.entries) {
        if (matchRow(entry)) frag.append(logRow(entry));
      }
      if (!frag.childNodes.length) {
        listBox.append(DI7D.el('div', { class: 'empty', text: '没有匹配的日志' }));
        return;
      }
      listBox.append(frag);
      scrollTail();
    }

    // 增量追加而不是每批全量重建：每 300ms 一批，重建会让滚动条反复跳回顶部。
    function appendChunk(list) {
      if (!list || !list.length) return;
      state.entries.push(...list);
      if (state.entries.length > LOG_LIMIT) {
        state.entries.splice(0, state.entries.length - LOG_LIMIT);
      }
      if (state.paused) return;

      if (listBox.querySelector('.empty')) listBox.textContent = '';
      const frag = document.createDocumentFragment();
      for (const entry of list) {
        if (matchRow(entry)) frag.append(logRow(entry));
      }
      listBox.append(frag);
      // DOM 与内存同步裁剪；暂停期间积压的行在点「继续」时由 redraw 整体重建。
      while (listBox.children.length > LOG_LIMIT) listBox.removeChild(listBox.firstChild);
      scrollTail();
    }

    function parseRows(raw) {
      try {
        return JSON.parse(raw);
      } catch (e) {
        // 传输被截断时宁可少一批，也不要让一条坏数据打断整个页面。
        return [];
      }
    }

    function setStatus(text, danger) {
      statusEl.textContent = text;
      statusEl.className = 'status-line' + (danger ? ' risk-text' : '');
    }

    // 服务端每次连接先推 init 回填 200 行、之后推 lines 增量。
    // init 是整份快照：重连时必须按它重建，不能往旧行后面追加，否则两次连接的日志会叠在一起。
    function connectStream() {
      if (source) source.close();
      const es = new EventSource('/api/logs/stream');
      es.addEventListener('init', (ev) => {
        state.entries = parseRows(ev.data);
        setStatus('已连接', false);
        // 暂停期间只更新快照，不碰 DOM；点「继续」时 redraw 会按最新快照整体重画。
        if (state.paused) return;
        redraw();
      });
      es.addEventListener('lines', (ev) => appendChunk(parseRows(ev.data)));
      es.addEventListener('open', () => setStatus('已连接', false));
      es.addEventListener('error', () => setStatus('连接断开，浏览器正在自动重连…', true));
      source = es;
    }
  },

  async enter() {
    // 切走期间只是隐藏，回来时补一次跟随滚动，否则看到的还是上次停下的位置。
    if (logsPage.enter) logsPage.enter();
  },
});
