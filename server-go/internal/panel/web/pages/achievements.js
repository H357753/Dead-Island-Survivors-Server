// 成就页：编辑各成就的原始进度；「已达成」按当前进度与阈值现算，不读服务端 fulfilled。
'use strict';

// mount 与 enter 是两次独立回调，加载函数放模块级对象共享；
// 不依赖回调里的 this 绑定，名字带页面前缀避免与其他页面模块的全局名冲突。
const achievementsPage = { load: null };

DI7D.page({
  id: 'achievements',
  title: '成就',
  type: 'saves',
  group: '物品',
  icon: '★',
  desc: '调 14 条成就的进度，改到什么程度就解锁哪一档',
  order: 40,

  async mount({ body, actions }) {
    const form = DI7D.form.create('achievements');
    const state = { items: [] };

    const status = DI7D.el('div', { class: 'status-line', text: '加载中…' });
    const toolbar = DI7D.el('div', { class: 'toolbar' }, [
      status,
      DI7D.el('span', { class: 'spacer' }),
      DI7D.el('span', { class: 'muted', text: '进度是原始值，保存前自动备份' }),
    ]);

    // 表头与表格结构一次建好，tbody 每轮渲染只换行，绑定在输入框上的监听随行重建。
    // 「下一档 / 已达成 / 已领取」三列是配置与派生计算（阈值来自 achievements_data.json），
    // 只有「进度」可写——列头点明这件事，免得有人以为能在这里改门槛。
    const wrap = DI7D.h(`
      <div class="table-wrap sticky-head">
        <table class="tbl edit-tbl">
          <thead><tr>
            <th>成就</th><th class="num">进度</th><th class="num">下一档</th>
            <th class="num">已达成</th><th class="num">已领取</th>
          </tr></thead>
          <tbody></tbody>
        </table>
      </div>`);
    wrap.querySelectorAll('th')[2].title = '档位门槛在配置表（achievements_data.json），本页只改进度';
    wrap.querySelectorAll('th')[3].title = '按你填的进度与门槛现算，不是服务端的 fulfilled';
    const tbody = wrap.querySelector('tbody');

    const hint = DI7D.el('p', {
      class: 'hint',
      text: '档位门槛在配置表，本页只改进度；「已达成」按输入进度与阈值现算，不由服务端 fulfilled 决定。填满最高档后客户端刷新即可领取。',
    });

    const reload = DI7D.el('button', { class: 'btn', text: '重新读取', onclick: () => load() });
    const save = form.button('保存改动', saveAchievements);
    actions.append(reload, save);

    body.append(toolbar, wrap, hint);

    // 已达成档位只由「进度 vs 阈值」决定：服务端 fulfilled 要等下次请求才推进，
    // 面板自己算才能让用户改完立刻看到结果。
    function reachedLabel(a, tracker) {
      const thresholds = a.thresholds || [];
      const reached = thresholds.filter((t) => tracker >= t).length;
      return `${reached}/${thresholds.length}`;
    }

    function render() {
      tbody.replaceChildren();
      const done = state.items.filter((a) => a.done).length;
      status.textContent = `${done}/${state.items.length} 已满档`;
      if (!state.items.length) {
        // 直接建 tr/td 而不是拼 HTML：单独一行 tr 在模板里解析行为依赖实现，
        // 空态不值得为此冒险。
        const td = DI7D.el('td', { class: 'empty compact', text: '没有读到成就数据' });
        td.colSpan = 5;
        tbody.append(DI7D.el('tr', {}, [td]));
        return;
      }
      for (const a of state.items) tbody.append(row(a));
    }

    function row(a) {
      const tr = document.createElement('tr');

      // 配置名（英文）只作悬停提示：界面给玩的人看，配置名留给排查时对照。
      const name = DI7D.el('td', { text: a.title });
      name.title = a.name;
      tr.append(name);

      const input = document.createElement('input');
      input.type = 'number';
      input.min = '0';
      input.step = '1';
      input.value = String(a.tracker);
      input.className = 'cell-input';

      const reached = DI7D.el('td', { class: 'num', text: reachedLabel(a, a.tracker) });
      input.addEventListener('input', () => {
        if (input.value === '') return;
        const n = Number(input.value);
        if (!Number.isInteger(n) || n < 0) return;
        // 改回原值要撤销脏标记，否则顶栏会一直提示有一项没保存。
        if (n === a.tracker) {
          form.delete(a.configId);
          input.classList.remove('dirty');
        } else {
          form.set(a.configId, n);
          input.classList.add('dirty');
        }
        reached.textContent = reachedLabel(a, n);
      });

      tr.append(
        DI7D.el('td', { class: 'num' }, [input]),
        // 显式转字符串：0 作为数字传给 textContent 在部分 DOM 实现里会被吞掉。
        DI7D.el('td', { class: 'num', text: String(a.nextThreshold || '已满') }),
        reached,
        DI7D.el('td', { class: 'num', text: String(a.collected) }),
      );
      return tr;
    }

    let loading = false;

    async function load() {
      if (loading) return;
      loading = true;
      reload.disabled = true;
      status.textContent = '加载中…';
      try {
        const d = await DI7D.api('GET', '/api/achievements');
        state.items = d.items || [];
        form.clear();
        render();
      } catch (e) {
        status.textContent = '读取失败：' + e.message;
        DI7D.toast(e.message, 'err');
      } finally {
        loading = false;
        reload.disabled = false;
      }
    }

    // 服务端一次只收一条 {configId, tracker}，这里按脏值逐条提交；
    // 中途失败就停，未提交的脏值留在 form 里，用户改完错误再存即可。
    async function saveAchievements() {
      if (!form.count()) return;
      const ok = await DI7D.confirm({
        title: '写入成就进度',
        body: `将保存 ${form.count()} 条成就进度。保存前会自动留一份旧数据。继续？`,
        confirmText: '写入',
      });
      if (!ok) return;
      const pending = [];
      form.each((key, value) => pending.push([key, value]));
      for (const [configId, tracker] of pending) {
        let r;
        try {
          r = await DI7D.api('PUT', '/api/achievements', { configId, tracker });
        } catch (e) {
          DI7D.toast('写入失败：' + e.message, 'err');
          return;
        }
        // 写响应 {changed, backup, data:{items}}：新快照在内层 data 里。
        const snap = r && r.data ? r.data : r;
        state.items = (snap && snap.items) || state.items;
        form.delete(configId);
      }
      render();
      DI7D.toast('已写入，客户端下次刷新即生效', 'ok');
    }

    achievementsPage.load = load;
  },

  async enter() {
    if (achievementsPage.load) await achievementsPage.load();
  },
});
