// 营地页：按营地分组只读展示设施等级、增益与建造钢材，工人数量引导去资源页改。
'use strict';

// mount 与 enter 是两次独立回调，加载函数放模块级对象共享；
// 不依赖回调里的 this 绑定，名字带页面前缀避免与其他页面模块的全局名冲突。
const campsPage = { load: null };

DI7D.page({
  id: 'camps',
  title: '营地',
  type: 'saves',
  group: '杂项',
  icon: '⛨',
  desc: '按营地查看设施等级、增益与建造钢材',
  order: 70,
  hidden: true,

  async mount({ body, actions }) {
    const status = DI7D.el('div', { class: 'status-line', text: '加载中…' });

    const toolbar = DI7D.el('div', { class: 'toolbar' }, [
      status,
      DI7D.el('span', { class: 'spacer' }),
      DI7D.el('span', { class: 'muted', text: '本页只读；可用工人数量在「资源」页修改' }),
    ]);

    // 营地只有几处、每张表都宽：单列铺开比两列并排更易扫读，也不会留半列空白。
    const grid = DI7D.el('div', { class: 'grid' });
    const reload = DI7D.el('button', { class: 'btn', text: '重新读取', onclick: () => load() });
    actions.append(reload);

    body.append(toolbar, grid);

    // 设施数据是快照：刷新成功才替换卡片，失败时保留上一轮并在状态行说明原因，
    // 避免网络抖动一下就把整页清空。
    function render(camps) {
      grid.replaceChildren();
      const total = camps.reduce((n, c) => n + c.items.length, 0);
      status.textContent = `${camps.length} 个营地，共 ${total} 件设施`;
      if (!camps.length) {
        grid.append(DI7D.el('div', { class: 'empty', text: '还没有营地设施记录' }));
        return;
      }
      for (const camp of camps) grid.append(campCard(camp));
    }

    function campCard(camp) {
      // 标题只显示岛屿名：同岛多个营地的编号放进副标题，避免标题都以「营地 1.x」开头。
      const head = DI7D.el('div', { class: 'card-head' }, [
        DI7D.el('h2', { text: camp.islandName || camp.layoutName }),
        DI7D.el('span', { class: 'spacer' }),
        DI7D.el('span', { class: 'card-sub', text: `${camp.layoutName} · ${camp.items.length} 件` }),
      ]);
      // 设施名优先用物品目录中文名；查不到才显示配置名。
      // 悬停不再挂配置名——玩家认的是游戏里那个名字。
      const rows = camp.items.map((it) => `
        <tr>
          <td>${DI7D.esc(it.zh || it.name)}</td>
          <td class="num">${it.level}</td>
          <td class="num">${it.boostLevel}</td>
          <td class="num">${it.metalPaid}</td>
        </tr>`).join('');
      const table = DI7D.h(`
        <div class="table-wrap sticky-head">
          <table class="tbl">
            <thead><tr><th>设施</th><th class="num">等级</th><th class="num">增益</th><th class="num">建造钢铁</th></tr></thead>
            <tbody>${rows}</tbody>
          </table>
        </div>`);
      return DI7D.el('section', { class: 'card' }, [head, table]);
    }

    let loading = false;
    async function load() {
      if (loading) return;
      loading = true;
      reload.disabled = true;
      status.textContent = '加载中…';
      try {
        const d = await DI7D.api('GET', '/api/camps');
        render(d.camps || []);
      } catch (e) {
        status.textContent = '读取失败：' + e.message;
        DI7D.toast(e.message, 'err');
      } finally {
        loading = false;
        reload.disabled = false;
      }
    }

    campsPage.load = load;
  },

  async enter() {
    if (campsPage.load) await campsPage.load();
  },
});
